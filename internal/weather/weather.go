// Package weather fetches current conditions + 3-day forecast from
// Open-Meteo (default, no key), Gaode （高德） or QWeather （和风）.
// Any provider failure falls back to Open-Meteo. Upstream hosts are
// hardcoded except QWeather's per-account host, which must be https.
// Results are cached 10 minutes per city+provider.
package weather

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Daily struct {
	Date       string   `json:"date"`
	Label      string   `json:"label"`
	Text       string   `json:"text"`
	Code       int      `json:"code"`
	TempMin    float64  `json:"tempMin"`
	TempMax    float64  `json:"tempMax"`
	PrecipProb *float64 `json:"precipProb"`
}

// Hourly is one hour of forecast. Time is local wall-clock
// ("2006-01-02T15:04" from Open-Meteo, RFC3339 with offset from
// QWeather); Label is the display hour ("15时"). PrecipProb is a
// percent, PrecipMm millimetres; nil when the provider has no data.
type Hourly struct {
	Time       string   `json:"time"`
	Label      string   `json:"label"`
	TempC      float64  `json:"tempC"`
	Code       int      `json:"code"`
	Text       string   `json:"text"`
	PrecipProb *float64 `json:"precipProb"`
	PrecipMm   *float64 `json:"precipMm"`
}

type Result struct {
	City       string   `json:"city"`
	TempC      float64  `json:"tempC"`
	Text       string   `json:"text"`
	FeelsLikeC float64  `json:"feelsLikeC"`
	Humidity   int      `json:"humidity"`
	WindText   string   `json:"windText"`
	Code       int      `json:"code"`
	Daily      []Daily  `json:"daily"`
	Hourly     []Hourly `json:"hourly"` // next 24h; [] when provider has none
	Provider   string   `json:"provider"`
	UpdatedAt  string   `json:"updatedAt"`
}

// Config carries decrypted keys; keys never leave the server.
type Config struct {
	City         string
	Provider     string // openmeteo | gaode | qweather
	GaodeKey     string
	QweatherKey  string
	QweatherHost string
}

type cacheEntry struct {
	result  *Result
	expires time.Time
}

type Service struct {
	// ProxyFor resolves per-provider proxy routing (outbound
	// categories weather-openmeteo/-gaode/-qweather); nil = direct.
	ProxyFor func(category string) *url.URL
	http     *http.Client
	mu       sync.Mutex
	cache    map[string]cacheEntry
}

func New() *Service {
	return &Service{
		http:  &http.Client{Timeout: 8 * time.Second},
		cache: map[string]cacheEntry{},
	}
}

// Get returns weather for cfg, falling back to Open-Meteo when the
// configured provider is unusable or fails.
func (s *Service) Get(ctx context.Context, cfg Config) (*Result, error) {
	if cfg.City == "" {
		cfg.City = "北京"
	}
	if cfg.Provider == "" {
		cfg.Provider = "openmeteo"
	}
	key := weatherCacheKey(cfg)
	s.mu.Lock()
	if e, ok := s.cache[key]; ok && time.Now().Before(e.expires) {
		s.mu.Unlock()
		return e.result, nil
	}
	s.mu.Unlock()

	var result *Result
	var err error
	switch cfg.Provider {
	case "gaode":
		if cfg.GaodeKey == "" {
			err = fmt.Errorf("未配置高德 Key")
		} else {
			result, err = s.fetchGaode(ctx, cfg)
		}
	case "qweather":
		if cfg.QweatherKey == "" || cfg.QweatherHost == "" {
			err = fmt.Errorf("未配置和风 Host/Key")
		} else {
			result, err = s.fetchQweather(ctx, cfg)
		}
	default:
		result, err = s.fetchOpenMeteo(ctx, cfg.City)
	}
	fellBack := false
	if err != nil && cfg.Provider != "openmeteo" {
		// Graceful degradation: Open-Meteo needs no key.
		if fallback, ferr := s.fetchOpenMeteo(ctx, cfg.City); ferr == nil {
			result, err = fallback, nil
			fellBack = true
		} else {
			err = fmt.Errorf("%s 失败 (%v)，Open-Meteo 回落也失败 (%v)", cfg.Provider, err, ferr)
		}
	}
	if err != nil {
		return nil, err
	}
	if result.Daily == nil {
		result.Daily = []Daily{}
	}
	if result.Hourly == nil {
		result.Hourly = []Hourly{}
	}
	result.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	// Fallback results get a short TTL so the configured provider is
	// retried soon instead of being masked for the full 10 minutes.
	ttl := 10 * time.Minute
	if fellBack {
		ttl = time.Minute
	}
	s.mu.Lock()
	// Bound the cache: keys embed city/provider/key-hash, so config
	// churn would otherwise leave expired entries behind forever.
	if _, exists := s.cache[key]; !exists && len(s.cache) >= 64 {
		now := time.Now()
		for k, e := range s.cache {
			if now.After(e.expires) {
				delete(s.cache, k)
			}
		}
		for len(s.cache) >= 64 {
			oldestKey, oldestExp := "", time.Time{}
			for k, e := range s.cache {
				if oldestKey == "" || e.expires.Before(oldestExp) {
					oldestKey, oldestExp = k, e.expires
				}
			}
			delete(s.cache, oldestKey)
		}
	}
	s.cache[key] = cacheEntry{result: result, expires: time.Now().Add(ttl)}
	s.mu.Unlock()
	return result, nil
}

// getJSON fetches and decodes one upstream response. Errors are
// sanitized before returning: Gaode carries its API key in the query
// string, and a raw *url.Error (or a request-construction error)
// embeds the full URL — these errors surface verbatim in
// /api/weather and the MCP weather tool, so the URL must never ride
// along. The inner transport error (host:port at most) is safe.
// weatherCacheKey includes a hash of the provider key: rotating or
// fixing a key must not keep serving results fetched (or fallen
// back) under the old one for the rest of the TTL.
func weatherCacheKey(cfg Config) string {
	keySum := sha256.Sum256([]byte(cfg.GaodeKey + "|" + cfg.QweatherKey))
	return cfg.Provider + "|" + cfg.City + "|" + cfg.QweatherHost + "|" +
		hex.EncodeToString(keySum[:8])
}

func (s *Service) getJSON(ctx context.Context, rawURL string, headers map[string]string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return fmt.Errorf("上游请求地址无效")
	}
	req.Header.Set("User-Agent", "Leopanel/0.1")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := s.http
	if s.ProxyFor != nil {
		category := "weather-openmeteo"
		host := req.URL.Hostname()
		switch {
		case strings.HasSuffix(host, "amap.com"):
			category = "weather-gaode"
		case !strings.HasSuffix(host, "open-meteo.com"):
			category = "weather-qweather"
		}
		if proxy := s.ProxyFor(category); proxy != nil {
			client = &http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return friendlyNetError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, resp.Body)
		return fmt.Errorf("上游返回 %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(out)
}

// friendlyNetError renders a transport failure without the request
// URL (see getJSON).
func friendlyNetError(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline exceeded"):
		return fmt.Errorf("连接超时")
	case strings.Contains(msg, "connection refused"):
		return fmt.Errorf("连接被拒绝")
	case strings.Contains(msg, "no such host"):
		return fmt.Errorf("域名解析失败")
	case strings.Contains(msg, "certificate"):
		return fmt.Errorf("TLS 证书校验失败")
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("连接失败: %v", ue.Err)
	}
	return fmt.Errorf("连接失败")
}

// --- Open-Meteo ---

func (s *Service) fetchOpenMeteo(ctx context.Context, city string) (*Result, error) {
	geoURL := "https://geocoding-api.open-meteo.com/v1/search?" + url.Values{
		"name": {city}, "count": {"1"}, "language": {"zh"}, "format": {"json"},
	}.Encode()
	var geo struct {
		Results []struct {
			Name      string  `json:"name"`
			Latitude  float64 `json:"latitude"`
			Longitude float64 `json:"longitude"`
		} `json:"results"`
	}
	if err := s.getJSON(ctx, geoURL, nil, &geo); err != nil {
		return nil, fmt.Errorf("Open-Meteo 地理编码: %w", err)
	}
	if len(geo.Results) == 0 {
		return nil, fmt.Errorf("Open-Meteo 未找到城市 %q", city)
	}
	loc := geo.Results[0]

	fcURL := "https://api.open-meteo.com/v1/forecast?" + url.Values{
		"latitude":      {strconv.FormatFloat(loc.Latitude, 'f', 4, 64)},
		"longitude":     {strconv.FormatFloat(loc.Longitude, 'f', 4, 64)},
		"current":       {"temperature_2m,relative_humidity_2m,apparent_temperature,weather_code,wind_speed_10m,wind_direction_10m"},
		"daily":         {"weather_code,temperature_2m_max,temperature_2m_min,precipitation_probability_max"},
		"hourly":        {"temperature_2m,weather_code,precipitation_probability,precipitation"},
		"timezone":      {"auto"},
		"forecast_days": {"3"},
	}.Encode()
	var fc struct {
		Timezone string `json:"timezone"`
		Current  struct {
			Time        string  `json:"time"`
			Temperature float64 `json:"temperature_2m"`
			Humidity    float64 `json:"relative_humidity_2m"`
			Apparent    float64 `json:"apparent_temperature"`
			WeatherCode int     `json:"weather_code"`
			WindSpeed   float64 `json:"wind_speed_10m"`
			WindDir     float64 `json:"wind_direction_10m"`
		} `json:"current"`
		Daily struct {
			Time       []string   `json:"time"`
			Code       []int      `json:"weather_code"`
			TempMax    []float64  `json:"temperature_2m_max"`
			TempMin    []float64  `json:"temperature_2m_min"`
			PrecipProb []*float64 `json:"precipitation_probability_max"`
		} `json:"daily"`
		Hourly struct {
			Time       []string   `json:"time"`
			Temp       []float64  `json:"temperature_2m"`
			Code       []int      `json:"weather_code"`
			PrecipProb []*float64 `json:"precipitation_probability"`
			PrecipMm   []*float64 `json:"precipitation"`
		} `json:"hourly"`
	}
	if err := s.getJSON(ctx, fcURL, nil, &fc); err != nil {
		return nil, fmt.Errorf("Open-Meteo 预报: %w", err)
	}
	res := &Result{
		City:       firstNonEmpty(loc.Name, city),
		TempC:      fc.Current.Temperature,
		FeelsLikeC: fc.Current.Apparent,
		Humidity:   int(math.Round(fc.Current.Humidity)),
		Code:       fc.Current.WeatherCode,
		Text:       WMOText(fc.Current.WeatherCode),
		WindText:   windTextFromDegrees(fc.Current.WindDir, fc.Current.WindSpeed),
		Provider:   "openmeteo",
		Daily:      []Daily{},
		Hourly: sliceOpenMeteoHourly(fc.Hourly.Time, fc.Hourly.Temp,
			fc.Hourly.Code, fc.Hourly.PrecipProb, fc.Hourly.PrecipMm,
			fc.Current.Time, time.Now(), fc.Timezone),
	}
	for i, date := range fc.Daily.Time {
		d := Daily{Date: date, Label: dayLabel(date, i)}
		if i < len(fc.Daily.Code) {
			d.Code = fc.Daily.Code[i]
			d.Text = WMOText(d.Code)
		}
		if i < len(fc.Daily.TempMax) {
			d.TempMax = fc.Daily.TempMax[i]
		}
		if i < len(fc.Daily.TempMin) {
			d.TempMin = fc.Daily.TempMin[i]
		}
		if i < len(fc.Daily.PrecipProb) {
			d.PrecipProb = fc.Daily.PrecipProb[i]
		}
		res.Daily = append(res.Daily, d)
	}
	return res, nil
}

// --- Gaode （高德） ---

func (s *Service) fetchGaode(ctx context.Context, cfg Config) (*Result, error) {
	geoURL := "https://restapi.amap.com/v3/geocode/geo?" + url.Values{
		"address": {cfg.City}, "key": {cfg.GaodeKey},
	}.Encode()
	var geo struct {
		Status   string `json:"status"`
		Info     string `json:"info"`
		Geocodes []struct {
			Adcode string `json:"adcode"`
			City   string `json:"city"`
		} `json:"geocodes"`
	}
	if err := s.getJSON(ctx, geoURL, nil, &geo); err != nil {
		return nil, fmt.Errorf("高德地理编码: %w", err)
	}
	if geo.Status != "1" || len(geo.Geocodes) == 0 {
		return nil, fmt.Errorf("高德地理编码失败: %s", geo.Info)
	}
	adcode := geo.Geocodes[0].Adcode

	baseURL := "https://restapi.amap.com/v3/weather/weatherInfo?" + url.Values{
		"city": {adcode}, "key": {cfg.GaodeKey}, "extensions": {"base"},
	}.Encode()
	var base struct {
		Status string `json:"status"`
		Info   string `json:"info"`
		Lives  []struct {
			City          string `json:"city"`
			Weather       string `json:"weather"`
			Temperature   string `json:"temperature"`
			WindDirection string `json:"winddirection"`
			WindPower     string `json:"windpower"`
			Humidity      string `json:"humidity"`
		} `json:"lives"`
	}
	if err := s.getJSON(ctx, baseURL, nil, &base); err != nil {
		return nil, fmt.Errorf("高德实况: %w", err)
	}
	if base.Status != "1" || len(base.Lives) == 0 {
		return nil, fmt.Errorf("高德实况失败: %s", base.Info)
	}
	live := base.Lives[0]

	allURL := "https://restapi.amap.com/v3/weather/weatherInfo?" + url.Values{
		"city": {adcode}, "key": {cfg.GaodeKey}, "extensions": {"all"},
	}.Encode()
	var all struct {
		Status    string `json:"status"`
		Info      string `json:"info"`
		Forecasts []struct {
			Casts []struct {
				Date       string `json:"date"`
				DayWeather string `json:"dayweather"`
				DayTemp    string `json:"daytemp"`
				NightTemp  string `json:"nighttemp"`
			} `json:"casts"`
		} `json:"forecasts"`
	}
	if err := s.getJSON(ctx, allURL, nil, &all); err != nil {
		return nil, fmt.Errorf("高德预报: %w", err)
	}
	if all.Status != "1" || len(all.Forecasts) == 0 {
		return nil, fmt.Errorf("高德预报失败: %s", all.Info)
	}

	temp := parseFloat(live.Temperature)
	res := &Result{
		City:       firstNonEmpty(live.City, cfg.City),
		TempC:      temp,
		FeelsLikeC: temp, // Gaode has no feels-like; mirror temp.
		Humidity:   int(math.Round(parseFloat(live.Humidity))),
		Text:       live.Weather,
		Code:       GaodeTextToWMO(live.Weather),
		WindText:   strings.TrimSpace(live.WindDirection + "风 " + live.WindPower + "级"),
		Provider:   "gaode",
		Daily:      []Daily{},
		Hourly:     []Hourly{}, // Gaode has no hourly forecast API
	}
	casts := all.Forecasts[0].Casts
	if len(casts) > 3 {
		casts = casts[:3]
	}
	for i, cast := range casts {
		res.Daily = append(res.Daily, Daily{
			Date:    cast.Date,
			Label:   dayLabel(cast.Date, i),
			Text:    cast.DayWeather,
			Code:    GaodeTextToWMO(cast.DayWeather),
			TempMax: parseFloat(cast.DayTemp),
			TempMin: parseFloat(cast.NightTemp),
			// Gaode provides no precipitation probability.
		})
	}
	return res, nil
}

// --- QWeather （和风） ---

// NormalizeQweatherHost validates the per-account API host. Accepts a bare
// host or an https:// URL; rejects http and paths. Returns the bare host.
func NormalizeQweatherHost(input string) (string, error) {
	h := strings.TrimSpace(input)
	if h == "" {
		return "", nil
	}
	if strings.HasPrefix(strings.ToLower(h), "http://") {
		return "", fmt.Errorf("和风 Host 必须使用 https")
	}
	h = strings.TrimPrefix(h, "https://")
	h = strings.TrimSuffix(h, "/")
	if strings.ContainsAny(h, "/ ?#@") || !strings.Contains(h, ".") {
		return "", fmt.Errorf("和风 Host 格式不正确（应为 xxx.re.qweatherapi.com 形式）")
	}
	return h, nil
}

func (s *Service) fetchQweather(ctx context.Context, cfg Config) (*Result, error) {
	host, err := NormalizeQweatherHost(cfg.QweatherHost)
	if err != nil || host == "" {
		return nil, fmt.Errorf("和风 Host 未配置或不合法")
	}
	headers := map[string]string{"X-QW-Api-Key": cfg.QweatherKey}
	base := "https://" + host

	lookupURL := base + "/geo/v2/city/lookup?" + url.Values{"location": {cfg.City}}.Encode()
	var lookup struct {
		Code     string `json:"code"`
		Location []struct {
			Name string `json:"name"`
			ID   string `json:"id"`
		} `json:"location"`
	}
	if err := s.getJSON(ctx, lookupURL, headers, &lookup); err != nil {
		return nil, fmt.Errorf("和风城市查询: %w", err)
	}
	if lookup.Code != "200" || len(lookup.Location) == 0 {
		return nil, fmt.Errorf("和风城市查询失败 (code %s)", lookup.Code)
	}
	locID := lookup.Location[0].ID

	var now struct {
		Code string `json:"code"`
		Now  struct {
			Temp      string `json:"temp"`
			FeelsLike string `json:"feelsLike"`
			Text      string `json:"text"`
			Icon      string `json:"icon"`
			Humidity  string `json:"humidity"`
			WindDir   string `json:"windDir"`
			WindScale string `json:"windScale"`
		} `json:"now"`
	}
	if err := s.getJSON(ctx, base+"/v7/weather/now?location="+url.QueryEscape(locID), headers, &now); err != nil {
		return nil, fmt.Errorf("和风实况: %w", err)
	}
	if now.Code != "200" {
		return nil, fmt.Errorf("和风实况失败 (code %s)", now.Code)
	}

	var daily struct {
		Code  string `json:"code"`
		Daily []struct {
			FxDate  string `json:"fxDate"`
			TempMax string `json:"tempMax"`
			TempMin string `json:"tempMin"`
			TextDay string `json:"textDay"`
			IconDay string `json:"iconDay"`
		} `json:"daily"`
	}
	if err := s.getJSON(ctx, base+"/v7/weather/3d?location="+url.QueryEscape(locID), headers, &daily); err != nil {
		return nil, fmt.Errorf("和风预报: %w", err)
	}
	if daily.Code != "200" {
		return nil, fmt.Errorf("和风预报失败 (code %s)", daily.Code)
	}

	res := &Result{
		City:       firstNonEmpty(lookup.Location[0].Name, cfg.City),
		TempC:      parseFloat(now.Now.Temp),
		FeelsLikeC: parseFloat(now.Now.FeelsLike),
		Humidity:   int(math.Round(parseFloat(now.Now.Humidity))),
		Text:       now.Now.Text,
		Code:       QweatherIconToWMO(now.Now.Icon),
		WindText:   strings.TrimSpace(now.Now.WindDir + " " + now.Now.WindScale + "级"),
		Provider:   "qweather",
		Daily:      []Daily{},
		Hourly:     []Hourly{},
	}
	for i, d := range daily.Daily {
		res.Daily = append(res.Daily, Daily{
			Date:    d.FxDate,
			Label:   dayLabel(d.FxDate, i),
			Text:    d.TextDay,
			Code:    QweatherIconToWMO(d.IconDay),
			TempMax: parseFloat(d.TempMax),
			TempMin: parseFloat(d.TempMin),
			// QWeather precip is mm, not a probability; leave null.
		})
	}
	// Hourly is best-effort: a 24h failure keeps the daily result.
	res.Hourly = s.fetchQweatherHourly(ctx, base, locID, headers)
	return res, nil
}

// qweatherHourlyEntry mirrors one /v7/weather/24h hourly item.
type qweatherHourlyEntry struct {
	FxTime string `json:"fxTime"`
	Temp   string `json:"temp"`
	Icon   string `json:"icon"`
	Text   string `json:"text"`
	Pop    string `json:"pop"`    // precipitation probability %
	Precip string `json:"precip"` // precipitation mm
}

// parseQweatherHourly converts 24h entries to Hourly (max 24);
// unparsable pop/precip stay nil instead of becoming 0.
func parseQweatherHourly(entries []qweatherHourlyEntry) []Hourly {
	out := []Hourly{}
	for _, e := range entries {
		if len(out) >= 24 {
			break
		}
		h := Hourly{
			Time:  e.FxTime,
			TempC: parseFloat(e.Temp),
			Code:  QweatherIconToWMO(e.Icon),
			Text:  e.Text,
		}
		// QWeather fxTime has no seconds ("2026-12-13T20:00+08:00").
		if t, err := time.Parse("2006-01-02T15:04-07:00", e.FxTime); err == nil {
			h.Label = fmt.Sprintf("%d时", t.Hour())
		} else if t, err := time.Parse(time.RFC3339, e.FxTime); err == nil {
			h.Label = fmt.Sprintf("%d时", t.Hour())
		}
		if v, err := strconv.ParseFloat(strings.TrimSpace(e.Pop), 64); err == nil {
			h.PrecipProb = &v
		}
		if v, err := strconv.ParseFloat(strings.TrimSpace(e.Precip), 64); err == nil {
			h.PrecipMm = &v
		}
		out = append(out, h)
	}
	return out
}

func (s *Service) fetchQweatherHourly(ctx context.Context, base, locID string, headers map[string]string) []Hourly {
	var hourly struct {
		Code   string                `json:"code"`
		Hourly []qweatherHourlyEntry `json:"hourly"`
	}
	url := base + "/v7/weather/24h?location=" + url.QueryEscape(locID)
	if err := s.getJSON(ctx, url, headers, &hourly); err != nil || hourly.Code != "200" {
		return []Hourly{}
	}
	return parseQweatherHourly(hourly.Hourly)
}

// sliceOpenMeteoHourly picks the next 24 hours starting at the
// current local hour. currentTime is the API's current.time in the
// forecast timezone ("2006-01-02T15:04"); when absent, now is
// converted into tzName. Hourly timestamps use the same local
// format, so the start index is a lexicographic scan.
func sliceOpenMeteoHourly(times []string, temps []float64, codes []int,
	precipProb, precipMm []*float64, currentTime string, now time.Time, tzName string) []Hourly {
	out := []Hourly{}
	if len(times) == 0 {
		return out
	}
	startKey := ""
	if len(currentTime) >= 13 {
		startKey = currentTime[:13] // truncate to the hour
	} else {
		loc := now.Location()
		if tzName != "" {
			if loaded, err := time.LoadLocation(tzName); err == nil {
				loc = loaded
			}
		}
		startKey = now.In(loc).Format("2006-01-02T15")
	}
	start := len(times) - 1 // all in the past: keep at least the last
	for i, ts := range times {
		if len(ts) >= 13 && ts[:13] >= startKey {
			start = i
			break
		}
	}
	for i := start; i < len(times) && len(out) < 24; i++ {
		h := Hourly{Time: times[i]}
		if t, err := time.Parse("2006-01-02T15:04", times[i]); err == nil {
			h.Label = fmt.Sprintf("%d时", t.Hour())
		}
		if i < len(temps) {
			h.TempC = temps[i]
		}
		if i < len(codes) {
			h.Code = codes[i]
			h.Text = WMOText(h.Code)
		}
		if i < len(precipProb) {
			h.PrecipProb = precipProb[i]
		}
		if i < len(precipMm) {
			h.PrecipMm = precipMm[i]
		}
		out = append(out, h)
	}
	return out
}

// --- shared helpers / mappings ---

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func parseFloat(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v
}

func dayLabel(date string, index int) string {
	switch index {
	case 0:
		return "今天"
	case 1:
		return "明天"
	}
	if t, err := time.Parse("2006-01-02", date); err == nil {
		return "周" + []string{"日", "一", "二", "三", "四", "五", "六"}[t.Weekday()]
	}
	return date
}

func windTextFromDegrees(deg, speedKmh float64) string {
	if speedKmh < 1 {
		return "静风"
	}
	dirs := []string{"北", "东北", "东", "东南", "南", "西南", "西", "西北"}
	idx := int(math.Round(math.Mod(deg, 360)/45)) % 8
	return fmt.Sprintf("%s风 %.0fkm/h", dirs[idx], speedKmh)
}

// WMOText maps a WMO weather code to Chinese text (frontend fallback).
func WMOText(code int) string {
	switch code {
	case 0:
		return "晴"
	case 1:
		return "晴间多云"
	case 2:
		return "多云"
	case 3:
		return "阴"
	case 45, 48:
		return "雾"
	case 51, 53, 55:
		return "毛毛雨"
	case 56, 57:
		return "冻毛毛雨"
	case 61:
		return "小雨"
	case 63:
		return "中雨"
	case 65:
		return "大雨"
	case 66, 67:
		return "冻雨"
	case 71:
		return "小雪"
	case 73:
		return "中雪"
	case 75:
		return "大雪"
	case 77:
		return "雪粒"
	case 80:
		return "阵雨"
	case 81:
		return "强阵雨"
	case 82:
		return "暴雨"
	case 85, 86:
		return "阵雪"
	case 95:
		return "雷阵雨"
	case 96, 99:
		return "雷阵雨伴冰雹"
	}
	return "未知"
}

// GaodeTextToWMO approximates a WMO code from Gaode's phenomenon text.
func GaodeTextToWMO(text string) int {
	switch {
	case strings.Contains(text, "雷阵雨") && strings.Contains(text, "冰雹"):
		return 96
	case strings.Contains(text, "雷阵雨"), strings.Contains(text, "雷暴"):
		return 95
	case strings.Contains(text, "特大暴雨"), strings.Contains(text, "大暴雨"), strings.Contains(text, "暴雨"):
		return 82
	case strings.Contains(text, "大雨"):
		return 65
	case strings.Contains(text, "中雨"):
		return 63
	case strings.Contains(text, "阵雨"):
		return 80
	case strings.Contains(text, "小雨"), strings.Contains(text, "毛毛雨"):
		return 61
	case strings.Contains(text, "冻雨"):
		return 66
	case strings.Contains(text, "雨夹雪"):
		return 85
	case strings.Contains(text, "暴雪"), strings.Contains(text, "大雪"):
		return 75
	case strings.Contains(text, "中雪"):
		return 73
	case strings.Contains(text, "阵雪"):
		return 85
	case strings.Contains(text, "小雪"), strings.Contains(text, "雪"):
		return 71
	case strings.Contains(text, "雨"):
		return 63
	case strings.Contains(text, "雾"), strings.Contains(text, "霾"),
		strings.Contains(text, "沙尘"), strings.Contains(text, "扬沙"), strings.Contains(text, "浮尘"):
		return 45
	case text == "晴":
		return 0
	case strings.Contains(text, "多云"), strings.Contains(text, "少云"):
		return 2
	case strings.Contains(text, "阴"):
		return 3
	case strings.Contains(text, "晴"):
		return 1
	}
	return 3
}

// QweatherIconToWMO approximates a WMO code from a QWeather icon id.
func QweatherIconToWMO(icon string) int {
	n, err := strconv.Atoi(strings.TrimSpace(icon))
	if err != nil {
		return 3
	}
	switch {
	case n == 100 || n == 150:
		return 0
	case n == 102 || n == 152:
		return 1
	case n == 101 || n == 103 || n == 151 || n == 153:
		return 2
	case n == 104:
		return 3
	case n == 300 || n == 350:
		return 80
	case n == 301:
		return 81
	case n == 302 || n == 303:
		return 95
	case n == 304:
		return 96
	case n == 305 || n == 314:
		return 61
	case n == 306 || n == 399:
		return 63
	case n == 307 || n == 315:
		return 65
	case n >= 308 && n <= 318:
		if n == 309 {
			return 51
		}
		if n == 313 {
			return 66
		}
		return 82
	case n == 400 || n == 408:
		return 71
	case n == 401 || n == 409:
		return 73
	case n == 402 || n == 403 || n == 410:
		return 75
	case n >= 404 && n <= 407:
		return 85
	case n == 499:
		return 73
	case n >= 500 && n <= 515:
		return 45
	case n == 900:
		return 0
	}
	return 3
}
