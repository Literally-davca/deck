package widgets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"deck/internal/config"
)

// 1. Prowlarr: active indexers, total queries, and grabs via /api/v1/indexer + /api/v1/indexerstats.
func (s *Service) evalProwlarr(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	ttl := parseDurationOr(w.Refresh, 60*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:prowlarr", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "Prowlarr")
		if err != nil {
			return nil, err
		}
		key, err := resolveFirstCred(w, secrets)
		if err != nil {
			return nil, err
		}
		if key == "" {
			return nil, errors.New("Prowlarr API key is required")
		}
		doGet := func(ep string) ([]byte, int, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+ep, nil)
			if err != nil {
				return nil, 0, err
			}
			req.Header.Set("X-Api-Key", key)
			req.Header.Set("Accept", "application/json")
			b, _, st, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
			if err != nil {
				return nil, 0, sanitizeProxyError(err)
			}
			return b, st, nil
		}

		idxBody, st, err := doGet("/api/v1/indexer")
		if err != nil {
			return nil, err
		}
		if st < 200 || st >= 300 {
			return nil, fmt.Errorf("Prowlarr HTTP %d", st)
		}
		var indexers []struct {
			Enable bool `json:"enable"`
		}
		if err := json.Unmarshal(idxBody, &indexers); err != nil {
			return nil, err
		}
		enabled := 0
		for _, idx := range indexers {
			if idx.Enable {
				enabled++
			}
		}

		var totalQueries, totalGrabs int64
		if stBody, sSt, sErr := doGet("/api/v1/indexerstats"); sErr == nil && sSt >= 200 && sSt < 300 {
			var stats struct {
				Indexers []struct {
					NumberOfQueries int64 `json:"numberOfQueries"`
					NumberOfGrabs   int64 `json:"numberOfGrabs"`
				} `json:"indexers"`
			}
			if json.Unmarshal(stBody, &stats) == nil {
				for _, is := range stats.Indexers {
					totalQueries += is.NumberOfQueries
					totalGrabs += is.NumberOfGrabs
				}
			}
		}
		return map[string]any{
			"metrics": []MetricItem{
				{Label: "Indexers", Value: fmt.Sprintf("%d/%d", enabled, len(indexers))},
				{Label: "Queries", Value: strconv.FormatInt(totalQueries, 10)},
				{Label: "Grabs", Value: strconv.FormatInt(totalGrabs, 10)},
			},
		}, nil
	})
}

// 2. Bazarr: wanted series & movie subtitles via /api/episodes/wanted & /api/movies/wanted.
func (s *Service) evalBazarr(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	ttl := parseDurationOr(w.Refresh, 60*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:bazarr", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "Bazarr")
		if err != nil {
			return nil, err
		}
		key, err := resolveFirstCred(w, secrets)
		if err != nil {
			return nil, err
		}
		if key == "" {
			return nil, errors.New("Bazarr API key is required")
		}
		fetchTotal := func(ep string) (int, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+ep, nil)
			if err != nil {
				return 0, err
			}
			req.Header.Set("X-API-KEY", key)
			req.Header.Set("Accept", "application/json")
			b, _, st, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
			if err != nil {
				return 0, sanitizeProxyError(err)
			}
			if st < 200 || st >= 300 {
				return 0, fmt.Errorf("Bazarr HTTP %d", st)
			}
			var resp struct {
				Total int `json:"total"`
			}
			if err := json.Unmarshal(b, &resp); err != nil {
				return 0, err
			}
			return resp.Total, nil
		}

		epWanted, err := fetchTotal("/api/episodes/wanted?length=1")
		if err != nil {
			return nil, err
		}
		mvWanted, err := fetchTotal("/api/movies/wanted?length=1")
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"metrics": []MetricItem{
				{Label: "Series", Value: strconv.Itoa(epWanted)},
				{Label: "Movies", Value: strconv.Itoa(mvWanted)},
				{Label: "Wanted", Value: strconv.Itoa(epWanted + mvWanted)},
			},
		}, nil
	})
}

// 3. Overseerr / Jellyseerr: pending, approved, and available requests via GET /api/v1/request/count.
func (s *Service) evalOverseerr(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	ttl := parseDurationOr(w.Refresh, 60*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:overseerr", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "Overseerr")
		if err != nil {
			return nil, err
		}
		key, err := resolveFirstCred(w, secrets)
		if err != nil {
			return nil, err
		}
		if key == "" {
			return nil, errors.New("Overseerr API key is required")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/request/count", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("X-Api-Key", key)
		req.Header.Set("Accept", "application/json")
		body, _, st, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
		if err != nil {
			return nil, sanitizeProxyError(err)
		}
		if st < 200 || st >= 300 {
			return nil, fmt.Errorf("Overseerr HTTP %d", st)
		}
		var parsed struct {
			Pending   int `json:"pending"`
			Approved  int `json:"approved"`
			Available int `json:"available"`
			Total     int `json:"total"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, err
		}
		return map[string]any{
			"metrics": []MetricItem{
				{Label: "Pending", Value: strconv.Itoa(parsed.Pending)},
				{Label: "Approved", Value: strconv.Itoa(parsed.Approved)},
				{Label: "Available", Value: strconv.Itoa(parsed.Available)},
			},
		}, nil
	})
}

// 4. Tautulli: active streams, transcodes, and total bandwidth via /api/v2?cmd=get_activity.
func (s *Service) evalTautulli(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	ttl := parseDurationOr(w.Refresh, 20*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:tautulli", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "Tautulli")
		if err != nil {
			return nil, err
		}
		key, err := resolveFirstCred(w, secrets)
		if err != nil {
			return nil, err
		}
		if key == "" {
			return nil, errors.New("Tautulli API key is required")
		}
		ep := fmt.Sprintf("%s/api/v2?apikey=%s&cmd=get_activity", base, url.QueryEscape(key))
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		body, _, st, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
		if err != nil {
			return nil, sanitizeProxyError(err)
		}
		if st < 200 || st >= 300 {
			return nil, fmt.Errorf("Tautulli HTTP %d", st)
		}
		var parsed struct {
			Response struct {
				Data struct {
					StreamCount    any `json:"stream_count"`
					TranscodeCount any `json:"stream_count_transcode"`
					TotalBandwidth any `json:"total_bandwidth"` // kbps
				} `json:"data"`
			} `json:"response"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, err
		}
		d := parsed.Response.Data
		streams := toIntLoose(d.StreamCount)
		transcodes := toIntLoose(d.TranscodeCount)
		kbps := toFloatLoose(d.TotalBandwidth)
		return map[string]any{
			"metrics": []MetricItem{
				{Label: "Streams", Value: strconv.Itoa(streams)},
				{Label: "Transcodes", Value: strconv.Itoa(transcodes)},
				{Label: "Bandwidth", Value: fmt.Sprintf("%.1f", kbps/1000.0), Unit: " Mbps"},
			},
		}, nil
	})
}

// 5. qBittorrent: download/upload speeds and active/leeching/seeding counts via WebUI API v2.
func (s *Service) evalQBittorrent(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	ttl := parseDurationOr(w.Refresh, 15*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:qbittorrent", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "qBittorrent")
		if err != nil {
			return nil, err
		}
		user, pass, err := resolveUserPass(w, secrets)
		if err != nil {
			return nil, err
		}
		cli := httpClientForWidget(isInsecureTLS(w), true)
		if user != "" || pass != "" {
			form := url.Values{"username": {user}, "password": {pass}}.Encode()
			loginReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v2/auth/login", strings.NewReader(form))
			if err != nil {
				return nil, err
			}
			loginReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			loginReq.Header.Set("Referer", base)
			resp, err := cli.Do(loginReq)
			if err != nil {
				return nil, sanitizeProxyError(err)
			}
			lBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 || strings.Contains(strings.ToLower(string(lBody)), "fails") {
				return nil, errors.New("qBittorrent authentication failed")
			}
		}

		tReq, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v2/transfer/info", nil)
		if err != nil {
			return nil, err
		}
		tResp, err := cli.Do(tReq)
		if err != nil {
			return nil, sanitizeProxyError(err)
		}
		defer tResp.Body.Close()
		if tResp.StatusCode < 200 || tResp.StatusCode >= 300 {
			return nil, fmt.Errorf("qBittorrent HTTP %d", tResp.StatusCode)
		}
		tBody, _ := io.ReadAll(io.LimitReader(tResp.Body, MaxUpstreamBodyBytes))
		var tInfo struct {
			DLSpeed float64 `json:"dl_info_speed"`
			UPSpeed float64 `json:"up_info_speed"`
		}
		if err := json.Unmarshal(tBody, &tInfo); err != nil {
			return nil, err
		}

		activeCount := 0
		if lReq, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v2/torrents/info?filter=active", nil); err == nil {
			if lResp, err := cli.Do(lReq); err == nil {
				if lResp.StatusCode >= 200 && lResp.StatusCode < 300 {
					lBody, _ := io.ReadAll(io.LimitReader(lResp.Body, MaxUpstreamBodyBytes))
					var active []json.RawMessage
					if json.Unmarshal(lBody, &active) == nil {
						activeCount = len(active)
					}
				}
				_ = lResp.Body.Close()
			}
		}
		return map[string]any{
			"metrics": []MetricItem{
				{Label: "Down", Value: formatBytesHuman(tInfo.DLSpeed) + "/s"},
				{Label: "Up", Value: formatBytesHuman(tInfo.UPSpeed) + "/s"},
				{Label: "Active", Value: strconv.Itoa(activeCount)},
			},
		}, nil
	})
}

// 6. SABnzbd: queue speed, remaining size, and slot count via GET /api?mode=queue&output=json.
func (s *Service) evalSABnzbd(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	ttl := parseDurationOr(w.Refresh, 15*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:sabnzbd", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "SABnzbd")
		if err != nil {
			return nil, err
		}
		key, err := resolveFirstCred(w, secrets)
		if err != nil {
			return nil, err
		}
		if key == "" {
			return nil, errors.New("SABnzbd API key is required")
		}
		ep := fmt.Sprintf("%s/api?mode=queue&output=json&apikey=%s", base, url.QueryEscape(key))
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		body, _, st, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
		if err != nil {
			return nil, sanitizeProxyError(err)
		}
		if st < 200 || st >= 300 {
			return nil, fmt.Errorf("SABnzbd HTTP %d", st)
		}
		var parsed struct {
			Queue struct {
				Speed    string `json:"speed"`
				SizeLeft string `json:"sizeleft"`
				TimeLeft string `json:"timeleft"`
				NoOfSlot any    `json:"noofslots"`
				Slots    []any  `json:"slots"`
			} `json:"queue"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, err
		}
		q := parsed.Queue
		slots := toIntLoose(q.NoOfSlot)
		if slots == 0 && len(q.Slots) > 0 {
			slots = len(q.Slots)
		}
		speed := strings.TrimSpace(q.Speed)
		if speed == "" {
			speed = "0 B/s"
		}
		left := strings.TrimSpace(q.SizeLeft)
		if left == "" {
			left = "0 B"
		}
		return map[string]any{
			"metrics": []MetricItem{
				{Label: "Speed", Value: speed},
				{Label: "Left", Value: left},
				{Label: "Queue", Value: strconv.Itoa(slots)},
			},
		}, nil
	})
}

func toIntLoose(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	default:
		return 0
	}
}

func toFloatLoose(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	default:
		return 0
	}
}
