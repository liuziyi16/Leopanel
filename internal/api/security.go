package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Cross-cutting HTTP security: CSRF origin checks for cookie-authenticated
// writes, baseline security headers, credential origin binding helpers,
// and error sanitizing so upstream URLs (which may carry API keys in the
// query string) never reach clients.

// originOf returns the normalized origin ("scheme://host", lower-cased,
// default port stripped) of a URL, or "" when it has no usable origin.
// Path/query changes keep the same origin; scheme, host or port changes
// do not. Stored credentials are bound to this value: moving a service
// to a different origin without supplying fresh credentials clears the
// stored ones instead of leaking them to the new host.
func originOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") { // IPv6 literal
		host = "[" + host + "]"
	}
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host
}

// sameOrigin reports whether two URLs share an origin. An unparseable
// or empty side is never "the same" as a real origin, so credentials
// retained across such a change are cleared rather than sent.
func sameOrigin(a, b string) bool {
	oa, ob := originOf(a), originOf(b)
	return oa != "" && oa == ob
}

// isHTTPSRequest reports whether the request arrived over HTTPS, either
// directly or via a TLS-terminating reverse proxy. It only gates the
// cookie Secure flag, so a spoofed X-Forwarded-Proto can at worst make
// the caller's own cookie unusable over plain HTTP.
func isHTTPSRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	proto := r.Header.Get("X-Forwarded-Proto")
	if i := strings.IndexByte(proto, ','); i >= 0 {
		proto = proto[:i]
	}
	return strings.EqualFold(strings.TrimSpace(proto), "https")
}

// securityHeaders sets baseline hardening headers on every response
// (SPA, API, images). Handlers that need a stricter CSP (SVG serving:
// default-src 'none'; sandbox) overwrite Content-Security-Policy.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "frame-ancestors 'none'")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// csrfProtect guards cookie-authenticated state-changing requests:
// browsers always send Origin on POST/PUT/DELETE fetch and form
// submissions, so when Origin (or, failing that, Referer) is present
// its host must equal the request Host. Requests with neither header
// are non-browser clients (curl, scripts) and are allowed — they do
// not carry ambient cookie authority the way a browser does, and
// SameSite=Lax plus the JSON Content-Type requirement in decodeJSON
// cover the browser paths. Bearer-token requests are exempt: the
// token is not ambient authority and cross-site pages cannot set it.
func csrfProtect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if _, present := bearerToken(r); present {
			next.ServeHTTP(w, r)
			return
		}
		for _, header := range []string{"Origin", "Referer"} {
			value := strings.TrimSpace(r.Header.Get(header))
			if value == "" {
				continue
			}
			u, err := url.Parse(value)
			if err != nil || u.Host == "" || !strings.EqualFold(u.Host, r.Host) {
				writeError(w, http.StatusForbidden, "csrf_origin_mismatch")
				return
			}
			break // Origin checked OK; no need to also check Referer.
		}
		next.ServeHTTP(w, r)
	})
}

// stripURLError removes the request URL from a transport error. The
// URL can carry secrets (Gaode's key= query parameter, signed
// wallpaper URLs), and these errors are echoed to clients. The inner
// error (dial/TLS/timeout detail, host:port at most) is safe to show.
func stripURLError(err error) error {
	if err == nil {
		return nil
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("连接失败: %v", ue.Err)
	}
	return err
}
