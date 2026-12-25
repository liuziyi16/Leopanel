package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"github.com/liuziyi16/leopanel/internal/netmode"
	"github.com/liuziyi16/leopanel/internal/store"
	"golang.org/x/crypto/bcrypt"
)

const (
	sessionCookie = "leopanel_session"
	sessionTTL    = 7 * 24 * time.Hour
	passwordMeta  = "password_hash"
)

func (s *Server) initialized() bool {
	hash, err := s.st.Meta(passwordMeta)
	return err == nil && hash != ""
}

func (s *Server) loggedIn(r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	return s.st.SessionValid(cookie.Value)
}

// principal is the authenticated identity of a request: either the
// browser session (full access) or an API token (read/write scope).
type principal struct {
	viaToken bool
	token    store.APIToken
}

type principalCtxKey struct{}

func principalOf(r *http.Request) (principal, bool) {
	p, ok := r.Context().Value(principalCtxKey{}).(principal)
	return p, ok
}

// bearerToken extracts an Authorization: Bearer credential, if any.
func bearerToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if len(h) < 8 || !strings.EqualFold(h[:7], "Bearer ") {
		return "", false
	}
	tok := strings.TrimSpace(h[7:])
	return tok, tok != ""
}

// authenticateToken resolves a plaintext API token, applying the same
// per-IP failure rate limit as password login. ok=false means reject
// with 401 (or 429 when rateLimited).
func (s *Server) authenticateToken(r *http.Request, plain string) (tok store.APIToken, rateLimited, ok bool) {
	ip := clientIPString(r)
	if s.loginRateLimited(ip) {
		return tok, true, false
	}
	sum := sha256.Sum256([]byte(plain))
	tok, err := s.st.APITokenByHash(hex.EncodeToString(sum[:]))
	if err != nil {
		s.recordLoginFailure(ip)
		return tok, false, false
	}
	s.st.TouchAPIToken(tok)
	return tok, false, true
}

// requireAuth accepts the session cookie or an API token. Token
// requests are scope-checked: non-GET methods need the write scope.
func (s *Server) requireAuth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if plain, present := bearerToken(r); present {
			tok, rateLimited, ok := s.authenticateToken(r, plain)
			if rateLimited {
				writeError(w, http.StatusTooManyRequests, "认证尝试过于频繁，请 1 分钟后再试")
				return
			}
			if !ok {
				writeError(w, http.StatusUnauthorized, "invalid_token")
				return
			}
			// notify scope is least-privilege for LAN services: it may
			// only push notifications, nothing else (not even reads).
			if tok.Scope == "notify" {
				if r.Method != http.MethodPost || r.URL.Path != "/api/notifications" {
					writeError(w, http.StatusForbidden, "通知 Token 只能发送通知")
					return
				}
			} else if r.Method != http.MethodGet && r.Method != http.MethodHead && tok.Scope != "write" {
				writeError(w, http.StatusForbidden, "只读 Token 不能执行写操作")
				return
			}
			ctx := context.WithValue(r.Context(), principalCtxKey{}, principal{viaToken: true, token: tok})
			next(w, r.WithContext(ctx))
			return
		}
		if !s.loggedIn(r) {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		ctx := context.WithValue(r.Context(), principalCtxKey{}, principal{})
		next(w, r.WithContext(ctx))
	})
}

// requireSession is for account-level operations (password change,
// API token management): a token must never mint or revoke tokens or
// change the password, so only the browser session qualifies.
func (s *Server) requireSession(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.loggedIn(r) {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next(w, r)
	})
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request) error {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	if err := s.st.CreateSession(token, sessionTTL); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		// Secure only when the panel is actually reached over HTTPS
		// (directly or via proxy): forcing it would break the common
		// plain-HTTP LAN deployment.
		Secure:   isHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	return nil
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	// Branding rides along so the login page / tab title can show the
	// custom site title + logo before login (neither is secret).
	logo, logoStyle := s.siteLogo()
	writeJSON(w, http.StatusOK, map[string]any{
		"initialized":   s.initialized(),
		"loggedIn":      s.loggedIn(r),
		"siteTitle":     s.siteTitle(),
		"siteLogo":      logo,
		"siteLogoStyle": logoStyle,
	})
}

type passwordRequest struct {
	Password string `json:"password"`
}

// validPassword gates NEW passwords (setup / change) only; login never
// calls it, so existing shorter passwords keep working until changed.
func validPassword(w http.ResponseWriter, pw string) bool {
	if len([]rune(pw)) < 10 {
		writeError(w, http.StatusBadRequest, "密码至少 10 位")
		return false
	}
	if len(pw) > 72 { // bcrypt input limit
		writeError(w, http.StatusBadRequest, "密码过长（bcrypt 上限 72 字节）")
		return false
	}
	return true
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	if s.initialized() {
		writeError(w, http.StatusConflict, "already_initialized")
		return
	}
	var req passwordRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if !validPassword(w, req.Password) {
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	// Atomic claim: a concurrent setup that won the race between the
	// initialized() check above and here gets a 409, not an overwrite.
	won, err := s.st.SetMetaIfAbsent(passwordMeta, string(hash))
	if err != nil {
		storeError(w, err)
		return
	}
	if !won {
		writeError(w, http.StatusConflict, "already_initialized")
		return
	}
	if err := s.startSession(w, r); err != nil {
		storeError(w, err)
		return
	}
	writeOK(w)
}

// loginRateLimited reports whether ip has >=5 failures in the last minute.
func (s *Server) loginRateLimited(ip string) bool {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	return len(s.recentFailuresLocked(ip)) >= 5
}

// maxLoginFailureIPs bounds the failure map: source IPs are attacker-
// controlled (spoofed X-Forwarded-For is not trusted, but a botnet or
// IPv6 rotation still yields many real ones), so the map must not grow
// without limit.
const maxLoginFailureIPs = 8192

func (s *Server) recordLoginFailure(ip string) {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if len(s.loginFailures) > 1024 {
		s.sweepLoginFailuresLocked()
	}
	if _, known := s.loginFailures[ip]; !known {
		for len(s.loginFailures) >= maxLoginFailureIPs {
			s.evictOldestLoginFailureLocked()
		}
	}
	s.loginFailures[ip] = append(s.recentFailuresLocked(ip), time.Now())
}

// sweepLoginFailuresLocked drops every IP whose failures all aged out.
// Caller holds loginMu.
func (s *Server) sweepLoginFailuresLocked() {
	cutoff := time.Now().Add(-time.Minute)
	for ip, failures := range s.loginFailures {
		kept := failures[:0]
		for _, t := range failures {
			if t.After(cutoff) {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(s.loginFailures, ip)
		} else {
			s.loginFailures[ip] = kept
		}
	}
}

// evictOldestLoginFailureLocked removes the IP whose most recent
// failure is oldest, making room for a new entry at the cap.
// Caller holds loginMu.
func (s *Server) evictOldestLoginFailureLocked() {
	oldestIP := ""
	var oldest time.Time
	for ip, failures := range s.loginFailures {
		if len(failures) == 0 {
			delete(s.loginFailures, ip)
			continue
		}
		if last := failures[len(failures)-1]; oldestIP == "" || last.Before(oldest) {
			oldestIP, oldest = ip, last
		}
	}
	if oldestIP != "" {
		delete(s.loginFailures, oldestIP)
	}
}

func (s *Server) clearLoginFailures(ip string) {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	delete(s.loginFailures, ip)
}

// recentFailuresLocked prunes failures older than a minute. Caller holds loginMu.
func (s *Server) recentFailuresLocked(ip string) []time.Time {
	cutoff := time.Now().Add(-time.Minute)
	kept := s.loginFailures[ip][:0]
	for _, t := range s.loginFailures[ip] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(s.loginFailures, ip)
		return nil
	}
	s.loginFailures[ip] = kept
	return kept
}

func clientIPString(r *http.Request) string {
	if ip, ok := netmode.ClientIP(r.RemoteAddr); ok {
		return ip.String()
	}
	return r.RemoteAddr
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.initialized() {
		writeError(w, http.StatusConflict, "not_initialized")
		return
	}
	ip := clientIPString(r)
	if s.loginRateLimited(ip) {
		writeError(w, http.StatusTooManyRequests, "登录尝试过于频繁，请 1 分钟后再试")
		return
	}
	var req passwordRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	hash, err := s.st.Meta(passwordMeta)
	if err != nil {
		storeError(w, err)
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil {
		s.recordLoginFailure(ip)
		writeError(w, http.StatusUnauthorized, "密码错误")
		return
	}
	s.clearLoginFailures(ip)
	if err := s.startSession(w, r); err != nil {
		storeError(w, err)
		return
	}
	writeOK(w)
}

// handleLogout requires a valid session (an unauthenticated caller has
// nothing to log out, and accepting it would let a cross-site POST
// force-logout the panel). The cookie is cleared either way so a stale
// cookie does not linger.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	authed := s.loggedIn(r)
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		s.st.DeleteSession(cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: "", Path: "/",
		HttpOnly: true, Secure: isHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode, MaxAge: -1,
	})
	if !authed {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	writeOK(w)
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OldPassword string `json:"oldPassword"`
		NewPassword string `json:"newPassword"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	hash, err := s.st.Meta(passwordMeta)
	if err != nil {
		storeError(w, err)
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.OldPassword)) != nil {
		writeError(w, http.StatusUnauthorized, "旧密码错误")
		return
	}
	if !validPassword(w, req.NewPassword) {
		return
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	if err := s.st.SetMeta(passwordMeta, string(newHash)); err != nil {
		storeError(w, err)
		return
	}
	// Invalidate other sessions, keep the current one.
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		s.st.DeleteOtherSessions(cookie.Value)
	}
	writeOK(w)
}

func (s *Server) handleNetwork(w http.ResponseWriter, r *http.Request) {
	ip, ok := netmode.ClientIP(r.RemoteAddr)
	clientIP := ""
	detected := netmode.WAN
	if ok {
		clientIP = ip.String()
		lanCidrs, _ := s.st.Setting("lanCidrs")
		custom, _ := netmode.ParseCIDRs(lanCidrs) // validated on save; ignore error
		detected = netmode.Detect(ip, custom)
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"detected": detected,
		"clientIp": strings.TrimSpace(clientIP),
	})
}
