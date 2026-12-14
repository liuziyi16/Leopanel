package services

import (
	"context"
	"fmt"
	"net/http"
)

const maxNowPlaying = 5

func embyHeaders(auth Auth) map[string]string {
	return map[string]string{"X-Emby-Token": firstNonEmpty(auth.APIKey, auth.Token)}
}

// FetchEmbySessions returns the current playback sessions (uncapped;
// callers cap for display). Used by the play-history poller.
func FetchEmbySessions(ctx context.Context, baseURL string, auth Auth) ([]NowPlaying, error) {
	base, err := ValidateBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	if firstNonEmpty(auth.APIKey, auth.Token) == "" {
		return nil, fmt.Errorf("Emby 需要 API Key")
	}
	var sessions []struct {
		ID             string `json:"Id"`
		DeviceID       string `json:"DeviceId"`
		UserName       string `json:"UserName"`
		NowPlayingItem *struct {
			ID           string `json:"Id"`
			Name         string `json:"Name"`
			SeriesName   string `json:"SeriesName"`
			RunTimeTicks int64  `json:"RunTimeTicks"`
		} `json:"NowPlayingItem"`
		PlayState *struct {
			PositionTicks int64 `json:"PositionTicks"`
			IsPaused      bool  `json:"IsPaused"`
		} `json:"PlayState"`
	}
	err = doJSON(ctx, client(base, false, nil), http.MethodGet, base+"/emby/Sessions",
		embyHeaders(auth), nil, "", &sessions)
	if err != nil {
		return nil, err
	}
	out := []NowPlaying{}
	for _, s := range sessions {
		if s.NowPlayingItem == nil {
			continue
		}
		title := s.NowPlayingItem.Name
		if s.NowPlayingItem.SeriesName != "" {
			title = s.NowPlayingItem.SeriesName + " · " + title
		}
		np := NowPlaying{User: s.UserName, Title: title, ItemID: s.NowPlayingItem.ID,
			SessionID: s.ID, DeviceID: s.DeviceID}
		if s.PlayState != nil {
			np.Paused = s.PlayState.IsPaused
			if s.NowPlayingItem.RunTimeTicks > 0 {
				np.Progress = float64(s.PlayState.PositionTicks) /
					float64(s.NowPlayingItem.RunTimeTicks)
				if np.Progress > 1 {
					np.Progress = 1
				}
				if np.Progress < 0 {
					np.Progress = 0
				}
			}
		}
		out = append(out, np)
	}
	return out, nil
}

// fetchEmby reads library counts + now-playing (capped at 5 for cards).
// A sessions failure degrades to counts-only rather than offline.
func fetchEmby(ctx context.Context, base string, auth Auth, cfg Config) Result {
	if firstNonEmpty(auth.APIKey, auth.Token) == "" {
		return offline(fmt.Errorf("Emby 需要 API Key"))
	}
	var counts struct {
		MovieCount   int `json:"MovieCount"`
		SeriesCount  int `json:"SeriesCount"`
		EpisodeCount int `json:"EpisodeCount"`
		SongCount    int `json:"SongCount"`
	}
	err := doJSON(ctx, client(base, false, nil), http.MethodGet, base+"/emby/Items/Counts",
		embyHeaders(auth), nil, "", &counts)
	if err != nil {
		return offline(err)
	}
	nowPlaying := []NowPlaying{}
	if cfg.ShowNowPlaying == nil || *cfg.ShowNowPlaying {
		if sessions, serr := FetchEmbySessions(ctx, base, auth); serr == nil {
			nowPlaying = sessions
			if len(nowPlaying) > maxNowPlaying {
				nowPlaying = nowPlaying[:maxNowPlaying]
			}
		}
	}
	extra := map[string]any{"nowPlaying": nowPlaying}
	if cfg.ShowLatest == nil || *cfg.ShowLatest {
		// Latest-added is decorative: failure degrades to an empty
		// strip + note, counts/now-playing still render.
		if latest, lerr := FetchEmbyLatest(ctx, base, auth); lerr == nil {
			extra["latest"] = latest
		} else {
			extra["latest"] = []LatestItem{}
			extra["latestError"] = lerr.Error()
		}
	}
	return Result{
		Online: true,
		Stats: []Stat{
			{Label: "电影", Value: fmt.Sprintf("%d", counts.MovieCount)},
			{Label: "系列", Value: fmt.Sprintf("%d", counts.SeriesCount)},
			{Label: "剧集", Value: fmt.Sprintf("%d", counts.EpisodeCount)},
			{Label: "歌曲", Value: fmt.Sprintf("%d", counts.SongCount)},
		},
		Extra: extra,
	}
}
