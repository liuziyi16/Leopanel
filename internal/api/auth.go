package api

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"strings"
	"time"

	"github.com/liuziyi16/leopanel/internal/netmode"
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

func (s *Server) requireAuth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.loggedIn(r) {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next(w, r)
	})
}

func (s *Server) startSession(w http.ResponseWriter) error {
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
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	return nil
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{
		"initialized": s.initialized(),
		"loggedIn":    s.loggedIn(r),
	})
}

type passwordRequest struct {
	Password string `json:"password"`
}

func validPassword(w http.ResponseWriter, pw string) bool {
	if len([]rune(pw)) < 6 {
		writeError(w, http.StatusBadRequest, "密码至少 6 位")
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
	if err := s.st.SetMeta(passwordMeta, string(hash)); err != nil {
		storeError(w, err)
		return
	}
	if err := s.startSession(w); err != nil {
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

func (s *Server) recordLoginFailure(ip string) {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	s.loginFailures[ip] = append(s.recentFailuresLocked(ip), time.Now())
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
	if err := s.startSession(w); err != nil {
		storeError(w, err)
		return
	}
	writeOK(w)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		s.st.DeleteSession(cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: "", Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1,
	})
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
