package api

import (
	"net/http"
	"strings"
)

// Build identity (version + git commit), injected into main via
// -ldflags -X and handed over once at startup with SetBuildInfo.
// Local/dev builds report version "dev" and an empty commit; CI
// images report version "sha-<short>" (matching the image tag) and
// the full commit SHA. The same values back GET /api/version, the
// MCP get_version tool and the MCP initialize serverInfo, so every
// surface agrees on what is running.

// SetBuildInfo records the build identity. Called by main before
// serving; empty version normalizes to "dev".
func (s *Server) SetBuildInfo(version, commit string) {
	version = strings.TrimSpace(version)
	if version == "" {
		version = "dev"
	}
	s.buildVersion = version
	s.buildCommit = strings.TrimSpace(commit)
}

// versionInfo is the {version, commit} payload shared by the REST
// endpoint and the MCP tool. Commit is "" on dev builds.
func (s *Server) versionInfo() map[string]any {
	version := s.buildVersion
	if version == "" {
		version = "dev"
	}
	return map[string]any{
		"version": version,
		"commit":  s.buildCommit,
	}
}

// handleVersion: GET /api/version — public (no login), version info
// only. It lets the login page, health checks and update scripts see
// what is deployed without a session; nothing else is exposed.
func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.versionInfo())
}
