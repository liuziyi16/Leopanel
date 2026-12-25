package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/liuziyi16/leopanel/internal/certs"
	"github.com/liuziyi16/leopanel/internal/dockerports"
	"github.com/liuziyi16/leopanel/internal/githubmon"
	"github.com/liuziyi16/leopanel/internal/store"
	"github.com/liuziyi16/leopanel/internal/widgets"
)

// --- certs ---

func (s *Server) handleListCerts(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListCerts()
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateCert(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Domain string `json:"domain"`
		Label  string `json:"label"`
		Port   int    `json:"port"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	domain, embeddedPort := certs.NormalizeDomainPort(req.Domain)
	if domain == "" {
		writeError(w, http.StatusBadRequest, "域名格式不正确")
		return
	}
	port := req.Port
	if port == 0 {
		port = embeddedPort // host:port pasted in the domain field
	}
	if port == 0 {
		port = 443
	}
	if port < 1 || port > 65535 {
		writeError(w, http.StatusBadRequest, "端口无效")
		return
	}
	label := strings.TrimSpace(req.Label)
	if len([]rune(label)) > 30 {
		writeError(w, http.StatusBadRequest, "标签最多 30 字")
		return
	}
	created, err := s.st.CreateCert(domain, label, port)
	if err != nil {
		storeError(w, err)
		return
	}
	// Immediate first check so the UI shows real data right away.
	s.st.SaveCertSnapshot(certs.Check(r.Context(), created))
	updated, err := s.st.GetCert(created.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteCert(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteCert(id); err != nil {
		storeError(w, err)
		return
	}
	writeOK(w)
}

func (s *Server) handleCheckCert(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cert, err := s.st.GetCert(id)
	if err != nil {
		storeError(w, err)
		return
	}
	s.st.SaveCertSnapshot(certs.Check(r.Context(), cert))
	updated, err := s.st.GetCert(id)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// --- github ---

// enrichGithubRepos fills CurrentVersion/CurrentSource/LagCount for
// repos with a manual override or a container binding. Docker being
// unavailable (or the container gone) leaves the version unknown
// rather than failing the list.
func (s *Server) enrichGithubRepos(ctx context.Context, repos []store.GithubRepo) []store.GithubRepo {
	needDocker := false
	for _, r := range repos {
		if r.VersionOverride == "" && r.ContainerName != "" {
			needDocker = true
			break
		}
	}
	byName := map[string]widgets.Container{}
	if needDocker {
		if containers, err := widgets.ListContainers(ctx, s.dockerSocket); err == nil {
			for _, c := range containers {
				byName[strings.ToLower(c.Name)] = c
			}
		}
	}
	labelsByImage := map[string]map[string]string{}
	for i := range repos {
		r := &repos[i]
		imageRef := ""
		var labels map[string]string
		if r.VersionOverride == "" && r.ContainerName != "" {
			if c, ok := byName[strings.ToLower(r.ContainerName)]; ok {
				imageRef = c.Image
				if cached, seen := labelsByImage[imageRef]; seen {
					labels = cached
				} else {
					labels, _ = widgets.ImageLabels(ctx, s.dockerSocket, imageRef)
					labelsByImage[imageRef] = labels
				}
			}
		}
		r.CurrentVersion, r.CurrentSource = githubmon.ResolveCurrentVersion(
			r.VersionOverride, imageRef, labels)
		if count, known, capped := githubmon.Lag(r.Releases, r.CurrentVersion); known {
			r.LagCount = &count
			r.LagCapped = capped
		}
	}
	return repos
}

func (s *Server) handleListGithubRepos(w http.ResponseWriter, r *http.Request) {
	repos, err := s.st.ListGithubRepos()
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.enrichGithubRepos(r.Context(), repos))
}

func (s *Server) handleCreateGithubRepo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		FullName        string `json:"fullName"`
		ContainerName   string `json:"containerName"`
		VersionOverride string `json:"versionOverride"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	fullName := strings.TrimSpace(req.FullName)
	fullName = strings.TrimPrefix(fullName, "https://github.com/")
	fullName = strings.TrimSuffix(fullName, "/")
	if !githubmon.ValidFullName(fullName) {
		writeError(w, http.StatusBadRequest, "仓库格式应为 owner/repo")
		return
	}
	created, err := s.st.CreateGithubRepo(fullName)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			writeError(w, http.StatusConflict, "该仓库已在监控清单中")
			return
		}
		storeError(w, err)
		return
	}
	if cn, vo := strings.TrimSpace(req.ContainerName), strings.TrimSpace(req.VersionOverride); cn != "" || vo != "" {
		if _, err := s.st.UpdateGithubRepoBinding(created.ID, &cn, &vo); err != nil {
			storeError(w, err)
			return
		}
	}
	s.github.RefreshRepo(r.Context(), created)
	updated, err := s.st.GetGithubRepo(created.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.enrichGithubRepos(r.Context(), []store.GithubRepo{updated})[0])
}

func (s *Server) handleDeleteGithubRepo(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteGithubRepo(id); err != nil {
		storeError(w, err)
		return
	}
	writeOK(w)
}

func (s *Server) handleUpdateGithubRepo(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		Enabled         *bool   `json:"enabled"`
		ContainerName   *string `json:"containerName"`
		VersionOverride *string `json:"versionOverride"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Enabled != nil {
		if _, err := s.st.SetGithubRepoEnabled(id, *req.Enabled); err != nil {
			storeError(w, err)
			return
		}
	}
	if req.ContainerName != nil {
		*req.ContainerName = strings.TrimSpace(*req.ContainerName)
	}
	if req.VersionOverride != nil {
		*req.VersionOverride = strings.TrimSpace(*req.VersionOverride)
	}
	updated, err := s.st.UpdateGithubRepoBinding(id, req.ContainerName, req.VersionOverride)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.enrichGithubRepos(r.Context(), []store.GithubRepo{updated})[0])
}

func (s *Server) handleReorderGithubRepos(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.st.ReorderGithubRepos(req.IDs); err != nil {
		storeError(w, err)
		return
	}
	writeOK(w)
}

func (s *Server) handleGithubRefresh(w http.ResponseWriter, r *http.Request) {
	refreshed := s.github.RefreshAll(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "refreshed": refreshed})
}

func (s *Server) handleGithubSeen(w http.ResponseWriter, r *http.Request) {
	if err := s.st.SetMeta("github_seen_at", time.Now().UTC().Format(time.RFC3339)); err != nil {
		storeError(w, err)
		return
	}
	writeOK(w)
}

// handleGithubTrending: GET /api/github/trending?period=week|month
// &language=<lang>&refresh=1 → {items,updatedAt,period,language,error?}.
// Always HTTP 200; upstream failures surface in the error field with
// stale items when available.
func (s *Server) handleGithubTrending(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	refresh := q.Get("refresh") == "1" || q.Get("refresh") == "true"
	writeJSON(w, http.StatusOK,
		s.github.TrendingQuery(r.Context(), q.Get("period"), q.Get("language"), refresh))
}

// handleGithubRepoDetail: GET /api/github/repo?fullName=owner/repo →
// repo metadata + latest release + monitored flag, for the trending
// detail popup. Upstream failure is HTTP 200 with error set (stale
// cache when available), matching the trending contract.
func (s *Server) handleGithubRepoDetail(w http.ResponseWriter, r *http.Request) {
	fullName := strings.TrimSpace(r.URL.Query().Get("fullName"))
	fullName = strings.TrimSuffix(strings.TrimPrefix(fullName, "https://github.com/"), "/")
	if !githubmon.ValidFullName(fullName) {
		writeError(w, http.StatusBadRequest, "仓库格式应为 owner/repo")
		return
	}
	detail := s.github.RepoDetail(r.Context(), fullName)
	if repos, err := s.st.ListGithubRepos(); err == nil {
		for _, repo := range repos {
			if strings.EqualFold(repo.FullName, fullName) {
				detail.Monitored = true
				break
			}
		}
	}
	writeJSON(w, http.StatusOK, detail)
}

// --- ports ---

func (s *Server) handlePorts(w http.ResponseWriter, r *http.Request) {
	manual, err := s.st.ListManualPorts()
	if err != nil {
		storeError(w, err)
		return
	}
	blocked, err := s.st.ListBlockedContainers()
	if err != nil {
		storeError(w, err)
		return
	}
	names := make([]string, 0, len(blocked))
	for _, b := range blocked {
		names = append(names, b.Name)
	}
	includeBlocked := r.URL.Query().Get("includeBlocked") == "1"
	writeJSON(w, http.StatusOK,
		dockerports.List(r.Context(), s.dockerSocket, manual, names, includeBlocked))
}

// containerNamePattern mirrors Docker's container name charset.
var containerNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

func validContainerName(name string) bool {
	return len(name) <= 128 && containerNamePattern.MatchString(name)
}

func (s *Server) handleBlockPortContainer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if !validContainerName(name) {
		writeError(w, http.StatusBadRequest, "容器名无效")
		return
	}
	if err := s.st.BlockContainer(name); err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "blocked": name})
}

func (s *Server) handleUnblockPortContainer(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validContainerName(name) {
		writeError(w, http.StatusBadRequest, "容器名无效")
		return
	}
	if err := s.st.UnblockContainer(name); err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "unblocked": name})
}

// Batch block/unblock for the ports console multi-select. Invalid
// names fail the whole request so the UI never half-applies silently.
func parseContainerNames(w http.ResponseWriter, r *http.Request) ([]string, bool) {
	var req struct {
		Names []string `json:"names"`
	}
	if !decodeJSON(w, r, &req) {
		return nil, false
	}
	if len(req.Names) == 0 || len(req.Names) > 500 {
		writeError(w, http.StatusBadRequest, "names 需为 1–500 个容器名")
		return nil, false
	}
	seen := map[string]bool{}
	names := []string{}
	for _, raw := range req.Names {
		name := strings.TrimSpace(raw)
		if !validContainerName(name) {
			writeError(w, http.StatusBadRequest, "容器名无效："+raw)
			return nil, false
		}
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return names, true
}

func (s *Server) handleBlockPortContainers(w http.ResponseWriter, r *http.Request) {
	names, ok := parseContainerNames(w, r)
	if !ok {
		return
	}
	n, err := s.st.BlockContainers(names)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "blocked": names, "count": n})
}

func (s *Server) handleUnblockPortContainers(w http.ResponseWriter, r *http.Request) {
	names, ok := parseContainerNames(w, r)
	if !ok {
		return
	}
	n, err := s.st.UnblockContainers(names)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "unblocked": names, "count": n})
}

type manualPortRequest struct {
	Name  string `json:"name"`
	Port  int    `json:"port"`
	Proto string `json:"proto"`
	Note  string `json:"note"`
}

// validateManualPort is shared by the REST handlers and MCP tools.
func validateManualPort(req manualPortRequest) (store.ManualPort, error) {
	m := store.ManualPort{
		Name:  strings.TrimSpace(req.Name),
		Port:  req.Port,
		Proto: strings.ToLower(strings.TrimSpace(req.Proto)),
		Note:  strings.TrimSpace(req.Note),
	}
	if m.Proto == "" {
		m.Proto = "tcp"
	}
	if m.Name == "" {
		return m, errors.New("名称不能为空")
	}
	if m.Port < 1 || m.Port > 65535 {
		return m, errors.New("端口无效")
	}
	if m.Proto != "tcp" && m.Proto != "udp" {
		return m, errors.New("proto 只能是 tcp 或 udp")
	}
	return m, nil
}

func (s *Server) handleCreateManualPort(w http.ResponseWriter, r *http.Request) {
	var req manualPortRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	m, err := validateManualPort(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := s.st.CreateManualPort(m)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, created)
}

func (s *Server) handleUpdateManualPort(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req manualPortRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	m, err := validateManualPort(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	m.ID = id
	updated, err := s.st.UpdateManualPort(m)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteManualPort(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteManualPort(id); err != nil {
		storeError(w, err)
		return
	}
	writeOK(w)
}

// --- alerts ---

type certAlert struct {
	Domain   string `json:"domain"`
	Label    string `json:"label"`
	DaysLeft int    `json:"daysLeft"`
	NotAfter string `json:"notAfter"`
}

type githubAlert struct {
	FullName  string `json:"fullName"`
	LatestTag string `json:"latestTag"`
	LatestURL string `json:"latestUrl"`
}

type alertsView struct {
	CertExpiring []certAlert   `json:"certExpiring"`
	GithubNew    []githubAlert `json:"githubNew"`
	// ImportantDates holds full important-date items whose next
	// occurrence is today or within their remindDaysBefore window
	// (0 <= daysRemaining <= remindDaysBefore), soonest first.
	ImportantDates []store.ImportantDate `json:"importantDates"`
}

// alertsOf builds the homepage alert summary (shared by REST + MCP).
func (s *Server) alertsOf() (alertsView, error) {
	certList, err := s.st.ListCerts()
	if err != nil {
		return alertsView{}, err
	}
	certExpiring := []certAlert{}
	for _, c := range certList {
		if c.DaysLeft != nil && *c.DaysLeft <= 15 {
			certExpiring = append(certExpiring, certAlert{
				Domain: c.Domain, Label: c.Label, DaysLeft: *c.DaysLeft,
				NotAfter: c.NotAfter,
			})
		}
	}
	sort.Slice(certExpiring, func(i, j int) bool {
		return certExpiring[i].DaysLeft < certExpiring[j].DaysLeft
	})

	repos, err := s.st.ListGithubRepos()
	if err != nil {
		return alertsView{}, err
	}
	githubNew := []githubAlert{}
	for _, repo := range repos {
		if repo.Enabled && repo.IsNew {
			githubNew = append(githubNew, githubAlert{
				FullName: repo.FullName, LatestTag: repo.LatestTag,
				LatestURL: repo.LatestURL,
			})
		}
	}
	dates, err := s.st.ListImportantDates(s.now())
	if err != nil {
		return alertsView{}, err
	}
	importantDates := []store.ImportantDate{}
	for _, d := range dates {
		if d.DaysRemaining != nil && *d.DaysRemaining >= 0 &&
			(*d.DaysRemaining <= d.RemindDaysBefore || d.IsToday) {
			importantDates = append(importantDates, d)
		}
	}
	return alertsView{
		CertExpiring: certExpiring, GithubNew: githubNew,
		ImportantDates: importantDates,
	}, nil
}

func (s *Server) handleAlerts(w http.ResponseWriter, r *http.Request) {
	alerts, err := s.alertsOf()
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, alerts)
}
