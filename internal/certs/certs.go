// Package certs probes TLS endpoints and snapshots certificate info.
package certs

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/liuziyi16/leopanel/internal/outbound"
	"github.com/liuziyi16/leopanel/internal/store"
)

var hostnameRe = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?)*$`)

// NormalizeDomainPort accepts a bare domain, host:port, or a pasted
// URL and returns the hostname plus the explicit port (0 when none
// was given, so callers can apply their own default / explicit port
// field). Single-label intranet names (nas, ds923plus) are valid —
// monitoring a LAN service's cert is a primary use case. Returns
// ("", 0) when the input does not look like a hostname.
func NormalizeDomainPort(input string) (string, int) {
	d := strings.TrimSpace(strings.ToLower(input))
	d = strings.TrimPrefix(d, "https://")
	d = strings.TrimPrefix(d, "http://")
	if i := strings.IndexAny(d, "/?#"); i >= 0 {
		d = d[:i]
	}
	if at := strings.LastIndex(d, "@"); at >= 0 {
		d = d[at+1:] // strip any userinfo from a pasted URL
	}
	port := 0
	if host, portText, err := net.SplitHostPort(d); err == nil {
		p, err := strconv.Atoi(portText)
		if err != nil || p < 1 || p > 65535 {
			return "", 0
		}
		d, port = host, p
	}
	d = strings.TrimSuffix(d, ".")
	d = strings.Trim(d, "[]") // IPv6 literal brackets
	if ip := net.ParseIP(d); ip != nil {
		return d, port
	}
	if !hostnameRe.MatchString(d) {
		return "", 0
	}
	return d, port
}

// NormalizeDomain is NormalizeDomainPort keeping an explicit port as
// "host:port" instead of silently dropping it.
func NormalizeDomain(input string) string {
	host, port := NormalizeDomainPort(input)
	if host == "" {
		return ""
	}
	if port != 0 {
		return net.JoinHostPort(host, strconv.Itoa(port))
	}
	return host
}

// Check dials domain:port and returns a snapshot ready for
// store.SaveCertSnapshot. Verification is attempted first; if it fails
// (expired / self-signed / name mismatch) we retry without verification
// purely to read the certificate, and report the verify failure in
// LastError. Total failure returns a snapshot with only LastError set,
// which preserves the previous stored snapshot.
func Check(ctx context.Context, c store.Cert) store.Cert {
	out := store.Cert{ID: c.ID, Domain: c.Domain, Label: c.Label, Port: c.Port, SAN: []string{}}
	addr := net.JoinHostPort(c.Domain, strconv.Itoa(c.Port))

	leaf, verifyErr := dial(ctx, addr, c.Domain, false)
	if verifyErr != nil {
		var certErr *tls.CertificateVerificationError
		var hostErr x509.HostnameError
		var invErr x509.CertificateInvalidError
		var authErr x509.UnknownAuthorityError
		if errors.As(verifyErr, &certErr) || errors.As(verifyErr, &hostErr) ||
			errors.As(verifyErr, &invErr) || errors.As(verifyErr, &authErr) {
			// Certificate problem, not connectivity: read it anyway.
			if leaf2, err2 := dial(ctx, addr, c.Domain, true); err2 == nil && leaf2 != nil {
				leaf = leaf2
				out.LastError = "证书校验失败: " + verifyErr.Error()
			}
		}
	}
	if leaf == nil {
		if out.LastError == "" {
			out.LastError = verifyErr.Error()
		}
		return out
	}
	out.NotAfter = leaf.NotAfter.UTC().Format(time.RFC3339)
	out.Issuer = issuerName(leaf)
	out.Subject = subjectName(leaf)
	out.SAN = append(out.SAN, leaf.DNSNames...)
	if len(out.SAN) > 20 {
		out.SAN = out.SAN[:20]
	}
	return out
}

// ProxyFor resolves proxy routing (outbound category "certs");
// set by the api layer. When routed, the TLS dial goes through a
// CONNECT/SOCKS5 tunnel.
var ProxyFor func(category string) *url.URL

func dial(ctx context.Context, addr, serverName string, insecure bool) (*x509.Certificate, error) {
	if ProxyFor != nil {
		if proxy := ProxyFor(outbound.Certs); proxy != nil {
			return dialViaProxy(ctx, proxy, addr, serverName, insecure)
		}
	}
	d := &tls.Dialer{
		NetDialer: &net.Dialer{Timeout: 5 * time.Second},
		Config: &tls.Config{
			ServerName:         serverName,
			InsecureSkipVerify: insecure, //nolint:gosec // retry path only reads cert info, see Check
			MinVersion:         tls.VersionTLS12,
		},
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	tlsConn, ok := conn.(*tls.Conn)
	if !ok {
		return nil, fmt.Errorf("not a TLS connection")
	}
	peers := tlsConn.ConnectionState().PeerCertificates
	if len(peers) == 0 {
		return nil, fmt.Errorf("server presented no certificate")
	}
	return peers[0], nil
}

func issuerName(c *x509.Certificate) string {
	if len(c.Issuer.Organization) > 0 && c.Issuer.CommonName != "" {
		return c.Issuer.Organization[0] + " / " + c.Issuer.CommonName
	}
	if c.Issuer.CommonName != "" {
		return c.Issuer.CommonName
	}
	if len(c.Issuer.Organization) > 0 {
		return strings.Join(c.Issuer.Organization, ", ")
	}
	return c.Issuer.String()
}

func subjectName(c *x509.Certificate) string {
	if c.Subject.CommonName != "" {
		return c.Subject.CommonName
	}
	if len(c.DNSNames) > 0 {
		return c.DNSNames[0]
	}
	return c.Subject.String()
}

// CheckAll refreshes every cert with bounded concurrency.
func CheckAll(ctx context.Context, st *store.Store) {
	list, err := st.ListCerts()
	if err != nil {
		return
	}
	sem := make(chan struct{}, 4)
	done := make(chan struct{}, len(list))
	for _, c := range list {
		go func(c store.Cert) {
			sem <- struct{}{}
			defer func() { <-sem; done <- struct{}{} }()
			st.SaveCertSnapshot(Check(ctx, c))
		}(c)
	}
	for range list {
		<-done
	}
}

func dialViaProxy(ctx context.Context, proxy *url.URL, addr, serverName string, insecure bool) (*x509.Certificate, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	raw, err := outbound.DialViaProxy(ctx, proxy, addr)
	if err != nil {
		return nil, err
	}
	conn := tls.Client(raw, &tls.Config{
		ServerName:         serverName,
		InsecureSkipVerify: insecure, //nolint:gosec // retry path only reads cert info, see Check
		MinVersion:         tls.VersionTLS12,
	})
	defer conn.Close()
	if err := conn.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	peers := conn.ConnectionState().PeerCertificates
	if len(peers) == 0 {
		return nil, fmt.Errorf("server presented no certificate")
	}
	return peers[0], nil
}
