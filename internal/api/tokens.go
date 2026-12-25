package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
	"time"
)

// API tokens let agents/scripts call the REST API and the MCP endpoint
// without the browser session. Plaintext is shown exactly once at
// creation; only its SHA-256 hash is stored.

const tokenPrefix = "leo_"

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request) {
	tokens, err := s.st.ListAPITokens()
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tokens)
}

type createTokenRequest struct {
	Name      string `json:"name"`
	Scope     string `json:"scope"`     // "read" | "write" | "notify"（仅发通知）
	ExpiresIn int    `json:"expiresIn"` // days; 0 = never expires
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	var req createTokenRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "Token 名称不能为空")
		return
	}
	if len([]rune(name)) > 50 {
		writeError(w, http.StatusBadRequest, "Token 名称最多 50 字")
		return
	}
	scope := strings.TrimSpace(req.Scope)
	if scope == "" {
		scope = "read"
	}
	if scope != "read" && scope != "write" && scope != "notify" {
		writeError(w, http.StatusBadRequest, "scope 只能是 read、write 或 notify")
		return
	}
	if req.ExpiresIn < 0 || req.ExpiresIn > 3650 {
		writeError(w, http.StatusBadRequest, "expiresIn 无效（天数，0 表示永不过期）")
		return
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	plain := tokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(plain))
	var expiresAt time.Time
	if req.ExpiresIn > 0 {
		expiresAt = time.Now().UTC().Add(time.Duration(req.ExpiresIn) * 24 * time.Hour)
	}
	created, err := s.st.CreateAPIToken(name, plain[:12], hex.EncodeToString(sum[:]), scope, expiresAt)
	if err != nil {
		storeError(w, err)
		return
	}
	// The plaintext token is returned only here, never again.
	writeJSON(w, http.StatusOK, map[string]any{
		"id":        created.ID,
		"name":      created.Name,
		"prefix":    created.Prefix,
		"scope":     created.Scope,
		"createdAt": created.CreatedAt,
		"expiresAt": created.ExpiresAt,
		"token":     plain,
	})
}

func (s *Server) handleDeleteToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteAPIToken(id); err != nil {
		storeError(w, err)
		return
	}
	writeOK(w)
}
