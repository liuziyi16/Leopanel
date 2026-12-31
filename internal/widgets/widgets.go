// Package widgets is the pluggable homepage widget system: each widget is
// a backend data function registered at compile time plus a Vue card on
// the frontend. The Engine adds per-widget TTL caching, a hard fetch
// timeout and error fallback ({ok:false,error} instead of HTTP 500), so a
// dead upstream renders as a dimmed card, never a broken homepage.
package widgets

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/liuziyi16/leopanel/internal/outbound"
	"github.com/liuziyi16/leopanel/internal/store"
)

// ParamSchema declares one configurable parameter; the frontend renders
// the edit form from it automatically.
type ParamSchema struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Type    string `json:"type"` // text | number | url | url-list | date
	Default any    `json:"default"`
}

// Widget is one registered widget type. Fetch receives the instance params
// (already defaulted/coerced by ValidateParams) and returns JSON-able data.
type Widget struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Description  string        `json:"description"`
	RefreshSec   int           `json:"refreshSec"`
	ParamsSchema []ParamSchema `json:"paramsSchema"`
	DefaultSize  string        `json:"defaultSize"` // 1x1 | 2x1 | 2x2 | 4x2

	Fetch func(ctx context.Context, deps *Deps, params map[string]any) (any, error) `json:"-"`
	// ErrorCacheSec, when >0, caps how long a fetch *error* is cached
	// (daily widgets must not pin a transient failure for a day).
	ErrorCacheSec int `json:"-"`
	// FetchTimeout overrides the engine's 8s fetch cap for widgets
	// whose upstream legitimately needs longer (MoviePilot list +
	// history). Zero = engine default.
	FetchTimeout time.Duration `json:"-"`
}

// cacheTTLer lets a widget's data shorten its own cache entry (e.g.
// media-recommendations unconfigured/stale states retry in a minute,
// while a good daily payload stays cached for the day).
type cacheTTLer interface{ CacheTTLSeconds() int }

// Deps carries everything fetch functions may need. Zero fields get sane
// defaults in NewEngine; tests inject fakes through here.
type Deps struct {
	DockerSocket string
	Store        *store.Store // may be nil (todo/magpie widgets degrade)
	HTTPClient   *http.Client // probe client; default skips TLS verify (LAN availability probe only)
	DialContext  func(ctx context.Context, network, addr string) (net.Conn, error)
	Now          func() time.Time
	ProcRoot     string // default /proc
	SysRoot      string // default /sys
	DiskPath     string // default: $LEOPANEL_DATA_DIR or /
	// TMDBKey resolves the user-configured TMDB credential for the
	// media-recommendations widget ("" = not configured). The api
	// layer decrypts it from settings; widgets never see storage.
	TMDBKey func() (string, error)
	// TMDBConfig resolves key + custom API base + optional proxy.
	// When set it wins over TMDBKey/TMDBBaseURL.
	TMDBConfig     func() (TMDBConfig, error)
	Weather        func(ctx context.Context) (any, error) // nil = 前端自取 /api/weather
	TMDBBaseURL    string                                 // test hook; default api.themoviedb.org/3
	TMDBHTTPClient *http.Client                           // test hook; default 10s timeout, TLS verified
	// MediaSourceBases overrides keyless media source base URLs by
	// source id (tencent/bilibili/iqiyi/mango/migu/cctv/bangumi);
	// test hook. An empty value disables that source.
	MediaSourceBases map[string]string
	// MediaDetailBases overrides per-source detail endpoint base
	// URLs by source id (detail hosts differ from list hosts for
	// tencent/mango/migu/bangumi); test hook.
	MediaDetailBases map[string]string
	// MediaHTTPClient, when set, is used for keyless media sources
	// instead of the outbound-routed client (test hook).
	MediaHTTPClient *http.Client
	// GithubTrending resolves the GitHub trending list (githubmon
	// client, 30min cache); nil = widget shows unconfigured note.
	GithubTrending func(ctx context.Context, period, language string) (any, error)
	// MoviePilotSubscriptions resolves the MoviePilot subscription
	// list (api layer owns config/credentials); nil = widget shows
	// an unconfigured note. typeFilter is all/movie/tv.
	MoviePilotSubscriptions func(ctx context.Context, limit int, typeFilter string) (any, error)
	// MagpieUsage resolves magpie usage through the SAME cache/fetch
	// path as the console usage tab (api layer owns config/credentials),
	// so widget and console can never show different numbers. nil =
	// fall back to the persisted snapshot only.
	MagpieUsage func(ctx context.Context) (any, error)
	// Containers resolves the container list through the SAME
	// stale-while-revalidate cache as GET /api/containers (bound
	// cards), so widget and cards never show different states and
	// label stale identically. nil = direct socket list.
	Containers func(ctx context.Context) (ContainerList, error)
	// ProxyFor resolves proxy routing for probe widgets (outbound
	// category "probe"); nil = direct.
	ProxyFor func(category string) *url.URL
}

func (d *Deps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d *Deps) httpClient() *http.Client {
	if d.HTTPClient != nil {
		return d.HTTPClient
	}
	if d.ProxyFor != nil {
		if proxy := d.ProxyFor("probe"); proxy != nil {
			tr := defaultProbeClient.Transport.(*http.Transport).Clone()
			tr.Proxy = http.ProxyURL(proxy)
			return &http.Client{Transport: tr, CheckRedirect: defaultProbeClient.CheckRedirect}
		}
	}
	return defaultProbeClient
}

// Probe widgets only check availability of LAN services, which often use
// self-signed certs; certificate validity is the certs module's job.
var defaultProbeClient = &http.Client{
	Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // availability probe, see above
		DialContext:     (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

func (d *Deps) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if d.DialContext != nil {
		return d.DialContext(ctx, network, addr)
	}
	if d.ProxyFor != nil {
		if proxy := d.ProxyFor("probe"); proxy != nil {
			return outbound.DialViaProxy(ctx, proxy, addr)
		}
	}
	var dialer net.Dialer
	return dialer.DialContext(ctx, network, addr)
}

// Registry is the compile-time widget catalog.
type Registry struct {
	byID  map[string]*Widget
	order []*Widget
}

func NewRegistry(list ...*Widget) *Registry {
	// order starts non-nil so an empty registry's Catalog marshals
	// as [] ({"widgets":[]}), never null.
	r := &Registry{byID: map[string]*Widget{}, order: []*Widget{}}
	for _, w := range list {
		if w.ParamsSchema == nil {
			w.ParamsSchema = []ParamSchema{}
		}
		if w.RefreshSec <= 0 {
			w.RefreshSec = 60
		}
		if w.DefaultSize == "" {
			w.DefaultSize = "1x1"
		}
		r.byID[w.ID] = w
		r.order = append(r.order, w)
	}
	return r
}

func (r *Registry) Get(id string) (*Widget, bool) {
	w, ok := r.byID[id]
	return w, ok
}

// Catalog returns widget definitions in registration order (no Fetch).
// Always non-nil: it is serialized as {"widgets":[...]} by REST + MCP.
func (r *Registry) Catalog() []*Widget {
	if r.order == nil {
		return []*Widget{}
	}
	return r.order
}

// DefaultRegistry is the built-in widget set.
func DefaultRegistry() *Registry {
	return NewRegistry(
		nasStatusWidget(),
		dockerContainersWidget(),
		healthCheckWidget(),
		deviceOnlineWidget(),
		countdownWidget(),
		briefingLinkWidget(),
		todoSummaryWidget(),
		magpieUsageWidget(),
		calendarWidget(),
		mediaRecommendationsWidget(),
		weatherWidget(),
		importantDatesWidget(),
		githubTrendingWidget(),
		moviePilotSubscriptionsWidget(),
	)
}

// ValidSize reports whether size is one of the grid sizes.
func ValidSize(size string) bool {
	return size == "1x1" || size == "2x1" || size == "2x2" || size == "4x2"
}

// ValidateParams applies schema defaults and coerces types, dropping
// unknown keys. It returns a user-facing error for malformed values.
func ValidateParams(w *Widget, raw map[string]any) (map[string]any, error) {
	out := map[string]any{}
	for _, p := range w.ParamsSchema {
		v, present := raw[p.Key]
		if !present || v == nil {
			v = p.Default
		}
		switch p.Type {
		case "number":
			n, err := coerceNumber(v)
			if err != nil {
				return nil, fmt.Errorf("参数「%s」必须是数字", p.Label)
			}
			out[p.Key] = n
		case "url":
			s := strings.TrimSpace(fmt.Sprint(v))
			if s != "" {
				normalized, err := normalizeProbeURL(s)
				if err != nil {
					return nil, fmt.Errorf("参数「%s」不是有效的 http(s) 地址", p.Label)
				}
				s = normalized
			}
			out[p.Key] = s
		case "url-list":
			list, err := coerceURLList(v)
			if err != nil {
				return nil, fmt.Errorf("参数「%s」%s", p.Label, err.Error())
			}
			out[p.Key] = list
		case "date":
			s := strings.TrimSpace(fmt.Sprint(v))
			if s != "" {
				if _, err := time.Parse("2006-01-02", s); err != nil {
					return nil, fmt.Errorf("参数「%s」应为 YYYY-MM-DD 日期", p.Label)
				}
			}
			out[p.Key] = s
		default: // text
			out[p.Key] = strings.TrimSpace(fmt.Sprint(v))
		}
	}
	// 简报入口旧参数 urlWan/urlCustom 并入 otherUrls（旧实例/旧备份不丢）
	if w.ID == "briefing-link" {
		if list, _ := out["otherUrls"].([]any); len(list) == 0 {
			merged := []any{}
			for _, key := range []string{"urlWan", "urlCustom"} {
				if s, ok := raw[key].(string); ok && strings.TrimSpace(s) != "" {
					if normalized, err := normalizeProbeURL(strings.TrimSpace(s)); err == nil {
						merged = append(merged, normalized)
					}
				}
			}
			out["otherUrls"] = merged
		}
	}
	return out, nil
}

// coerceURLList accepts []any/[]string of http(s) URLs (max 8, empties
// dropped, duplicates removed); a bare string becomes a one-item list.
func coerceURLList(v any) ([]any, error) {
	var raw []string
	switch list := v.(type) {
	case []any:
		for _, item := range list {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("必须是地址数组")
			}
			raw = append(raw, s)
		}
	case []string:
		raw = list
	case string:
		if strings.TrimSpace(list) != "" {
			raw = []string{list}
		}
	case nil:
	default:
		return nil, fmt.Errorf("必须是地址数组")
	}
	if len(raw) > store.MaxOtherURLs {
		return nil, fmt.Errorf("最多 %d 个", store.MaxOtherURLs)
	}
	out := []any{}
	seen := map[string]bool{}
	for _, s := range raw {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		normalized, err := normalizeProbeURL(s)
		if err != nil {
			return nil, fmt.Errorf("含无效的 http(s) 地址")
		}
		seen[s] = true
		out = append(out, normalized)
	}
	return out, nil
}

// ParamURLList reads a url-list param (already validated) as []string.
func ParamURLList(params map[string]any, key string) []string {
	out := []string{}
	switch list := params[key].(type) {
	case []any:
		for _, item := range list {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
	case []string:
		out = append(out, list...)
	}
	return out
}

func coerceNumber(v any) (any, error) {
	switch n := v.(type) {
	case float64:
		if n == float64(int64(n)) {
			return int64(n), nil
		}
		return n, nil
	case int64:
		return n, nil
	case int:
		return int64(n), nil
	case json.Number:
		return coerceNumberString(n.String())
	case string:
		if strings.TrimSpace(n) == "" {
			return int64(0), nil
		}
		return coerceNumberString(strings.TrimSpace(n))
	default:
		return nil, fmt.Errorf("not a number: %T", v)
	}
}

func coerceNumberString(s string) (any, error) {
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return i, nil
	}
	return strconv.ParseFloat(s, 64)
}

// normalizeProbeURL adds http:// when the scheme is missing and requires
// an http(s) URL with a host.
func normalizeProbeURL(s string) (string, error) {
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("invalid url %q", s)
	}
	if u.User != nil {
		return "", fmt.Errorf("url must not contain credentials: %q", s)
	}
	return u.String(), nil
}

// --- param accessors for fetch functions ---

func paramString(params map[string]any, key string) string {
	if v, ok := params[key]; ok && v != nil {
		return strings.TrimSpace(fmt.Sprint(v))
	}
	return ""
}

func paramInt(params map[string]any, key string, fallback int) int {
	switch n := params[key].(type) {
	case int64:
		return int(n)
	case int:
		return n
	case float64:
		return int(n)
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
			return i
		}
	}
	return fallback
}

// --- engine: cache + timeout + error envelope ---

// Result is the data envelope returned by GET /api/widgets/data/{id}.
// Errors are data, not HTTP failures: Ok=false with Error set.
type Result struct {
	Ok        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
	FetchedAt string `json:"fetchedAt"`
	Data      any    `json:"data"`
}

type cacheEntry struct {
	result  Result
	expires time.Time
}

type Engine struct {
	registry *Registry
	deps     *Deps
	timeout  time.Duration

	mu      sync.Mutex
	cache   map[string]cacheEntry
	flights map[string]*widgetFlight
}

// widgetFlight is one in-flight fetch; concurrent Data calls for the
// same key wait on it instead of duplicating the upstream fetch.
type widgetFlight struct {
	done   chan struct{}
	result Result
}

func NewEngine(deps *Deps) *Engine {
	return NewEngineWithRegistry(DefaultRegistry(), deps)
}

func NewEngineWithRegistry(registry *Registry, deps *Deps) *Engine {
	if deps == nil {
		deps = &Deps{}
	}
	return &Engine{
		registry: registry,
		deps:     deps,
		timeout:  8 * time.Second,
		cache:    map[string]cacheEntry{},
		flights:  map[string]*widgetFlight{},
	}
}

func (e *Engine) Catalog() []*Widget { return e.registry.Catalog() }

func (e *Engine) Lookup(id string) (*Widget, bool) { return e.registry.Get(id) }

// Data fetches (or serves from cache) one instance's data. The cache key
// includes the canonical params, so editing params never serves stale
// data for the old configuration. force bypasses the cache (manual refresh).
func (e *Engine) Data(ctx context.Context, inst store.WidgetInstance, force bool) Result {
	w, ok := e.registry.Get(inst.WidgetID)
	if !ok {
		return Result{Ok: false, Error: "未知小组件：" + inst.WidgetID,
			FetchedAt: e.deps.now().UTC().Format(time.RFC3339)}
	}
	params, err := ValidateParams(w, inst.Params)
	if err != nil {
		return Result{Ok: false, Error: err.Error(),
			FetchedAt: e.deps.now().UTC().Format(time.RFC3339)}
	}
	key := cacheKey(inst.ID, w.ID, params)

	e.mu.Lock()
	if !force {
		if entry, hit := e.cache[key]; hit && e.deps.now().Before(entry.expires) {
			e.mu.Unlock()
			return entry.result
		}
	}
	if flight, flying := e.flights[key]; flying {
		// Singleflight: join the in-flight fetch (also for force —
		// a refresh already running is the freshest data there is).
		e.mu.Unlock()
		select {
		case <-flight.done:
			return flight.result
		case <-ctx.Done():
			return Result{Ok: false, Error: ctx.Err().Error(),
				FetchedAt: e.deps.now().UTC().Format(time.RFC3339)}
		}
	}
	flight := &widgetFlight{done: make(chan struct{})}
	e.flights[key] = flight
	e.mu.Unlock()

	go e.runFetch(flight, key, w, params, ctx)
	select {
	case <-flight.done:
		return flight.result
	case <-ctx.Done():
		// The fetch continues detached and still lands in the cache;
		// this caller just stops waiting.
		return Result{Ok: false, Error: ctx.Err().Error(),
			FetchedAt: e.deps.now().UTC().Format(time.RFC3339)}
	}
}

// runFetch executes one widget fetch on a detached context (caller
// cancellation must not poison the cache with a cancelled error) and
// publishes the result to the cache and any waiting callers.
func (e *Engine) runFetch(flight *widgetFlight, key string, w *Widget, params map[string]any, ctx context.Context) {
	fetchTimeout := e.timeout
	if w.FetchTimeout > 0 {
		fetchTimeout = w.FetchTimeout
	}
	fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), fetchTimeout)
	data, fetchErr := w.Fetch(fetchCtx, e.deps, params)
	cancelled := fetchCtx.Err() == context.Canceled
	cancel()

	now := e.deps.now()
	result := Result{Ok: fetchErr == nil, FetchedAt: now.UTC().Format(time.RFC3339), Data: data}
	if fetchErr != nil {
		result.Error = fetchErr.Error()
		result.Data = nil
	}
	// Errors are cached too (same TTL): a dead upstream should not be
	// hammered by every homepage poll, and recovery shows within one
	// refresh interval. A cancelled fetch is not a verdict: skip.
	// Widget-declared refresh may be long (media-recommendations is
	// daily); a per-instance refreshSec param stays capped at 300s
	// so one instance cannot pin stale data for a day.
	ttl := w.RefreshSec
	if v := paramInt(params, "refreshSec", 0); v > 0 {
		ttl = v
		if ttl > 300 {
			ttl = 300
		}
	}
	if ttl < 5 {
		ttl = 5
	}
	if ttl > 86400 {
		ttl = 86400
	}
	if fetchErr != nil && w.ErrorCacheSec > 0 && ttl > w.ErrorCacheSec {
		ttl = w.ErrorCacheSec
	}
	if fetchErr == nil {
		if ct, ok := data.(cacheTTLer); ok {
			if v := ct.CacheTTLSeconds(); v > 0 && v < ttl {
				ttl = v
			}
		}
	}
	e.mu.Lock()
	// Bound the cache: keys embed instance params, so param edits and
	// deleted instances would otherwise leave entries behind forever.
	// Expired first, then soonest-to-expire; the entry being written
	// is exempt.
	if len(e.cache) >= 512 {
		for k, entry := range e.cache {
			if k != key && now.After(entry.expires) {
				delete(e.cache, k)
			}
		}
		for len(e.cache) >= 512 {
			oldestKey, oldestExp := "", time.Time{}
			for k, entry := range e.cache {
				if k == key {
					continue
				}
				if oldestKey == "" || entry.expires.Before(oldestExp) {
					oldestKey, oldestExp = k, entry.expires
				}
			}
			if oldestKey == "" {
				break
			}
			delete(e.cache, oldestKey)
		}
	}
	if fetchErr != nil {
		// Serve the last good payload stale instead of blanking the
		// card on a transient upstream timeout; keep its FetchedAt
		// so the UI can show data age, and retry after ErrorCacheSec
		// (or 60s). Only when the stale entry itself was a success.
		if entry, hit := e.cache[key]; hit && entry.result.Ok {
			stale := entry.result
			retry := 60 * time.Second
			if w.ErrorCacheSec > 0 {
				retry = time.Duration(w.ErrorCacheSec) * time.Second
			}
			e.cache[key] = cacheEntry{result: stale, expires: now.Add(retry)}
			result = stale
		} else if !cancelled {
			e.cache[key] = cacheEntry{result: result, expires: now.Add(time.Duration(ttl) * time.Second)}
		}
	} else if !cancelled {
		e.cache[key] = cacheEntry{result: result, expires: now.Add(time.Duration(ttl) * time.Second)}
	}
	delete(e.flights, key)
	flight.result = result
	close(flight.done)
	e.mu.Unlock()
}

func cacheKey(instanceID int64, widgetID string, params map[string]any) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	fmt.Fprintf(&b, "%d|%s", instanceID, widgetID)
	for _, k := range keys {
		raw, _ := json.Marshal(params[k])
		fmt.Fprintf(&b, "|%s=%s", k, raw)
	}
	return b.String()
}
