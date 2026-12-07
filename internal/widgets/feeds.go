package widgets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mmcdole/gofeed"

	"deck/internal/config"
)

const maxRSSCacheItems = 20

type rssETagEntry struct {
	etag         string
	lastModified string
	title        string
	items        []map[string]string
}

var (
	rssCacheMu sync.Mutex
	rssETags   = map[string]rssETagEntry{}
)

func (s *Service) evalFeedWidget(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	switch w.Type {
	case "rss":
		ttl := parseDurationOr(w.Refresh, 30*time.Minute)
		limit := rssFetchLimit(w)
		return s.cache.GetOrFetch(ctx, "feed:rss:"+boardSlug+":"+itemID, ttl, force, func(ctx context.Context) (any, error) {
			return s.fetchRSS(ctx, w.URL, limit)
		})
	case "releases":
		ttl := parseDurationOr(w.Refresh, 1*time.Hour)
		return s.cache.GetOrFetch(ctx, "feed:rel:"+boardSlug+":"+itemID, ttl, force, func(ctx context.Context) (any, error) {
			return s.fetchReleases(ctx, w, secrets)
		})
	case "weather":
		ttl := parseDurationOr(w.Refresh, 30*time.Minute)
		return s.cache.GetOrFetch(ctx, "feed:weather:"+boardSlug+":"+itemID, ttl, force, func(ctx context.Context) (any, error) {
			return s.fetchWeather(ctx, w)
		})
	case "calendar":
		hasURL := strings.TrimSpace(w.URL) != ""
		hasFeeds := false
		if w.Options != nil && w.Options["feeds"] != nil {
			if maps, ok := calICSExtractFeedMaps(w.Options["feeds"]); !ok || len(maps) > 0 {
				hasFeeds = true
			}
		}
		if hasURL || hasFeeds {
			ttl := parseDurationOr(w.Refresh, 30*time.Minute)
			return s.cache.GetOrFetch(ctx, "feed:cal:"+boardSlug+":"+itemID, ttl, force, func(ctx context.Context) (any, error) {
				return s.fetchCalendarAgenda(ctx, w, secrets)
			})
		}
		return CacheResult{
			Data: map[string]any{
				"today": time.Now().Format("2006-01-02"),
				"note":  optStr(w.Options, "label", "Calendar"),
			},
			FetchedAt: time.Now(),
		}
	case "search":
		return CacheResult{
			Data: map[string]any{
				"engine":      optStr(w.Options, "engine", "https://duckduckgo.com/?q="),
				"placeholder": optStr(w.Options, "placeholder", "Search services or web..."),
			},
			FetchedAt: time.Now(),
		}
	default:
		return CacheResult{Error: "unsupported feed widget"}
	}
}

func rssFetchLimit(w *config.WidgetConfig) int {
	if w == nil {
		return 8
	}
	return optIntClamped(w.Options, "max_items", 8, 8, maxRSSCacheItems)
}

func sliceRSSItems(items []map[string]string, limit int) []map[string]string {
	if limit <= 0 {
		return nil
	}
	if limit >= len(items) {
		return items
	}
	return items[:limit]
}

func (s *Service) fetchRSS(ctx context.Context, rawURL string, limit int) (any, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("invalid rss feed url")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Deck/1.0")
	rssCacheMu.Lock()
	prev, hasPrev := rssETags[u.String()]
	rssCacheMu.Unlock()
	if hasPrev {
		if prev.etag != "" {
			req.Header.Set("If-None-Match", prev.etag)
		}
		if prev.lastModified != "" {
			req.Header.Set("If-Modified-Since", prev.lastModified)
		}
	}

	body, hdr, status, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
	if err != nil {
		return nil, sanitizeProxyError(err)
	}
	if status == http.StatusNotModified && hasPrev {
		return map[string]any{
			"title": prev.title,
			"items": sliceRSSItems(prev.items, limit),
		}, nil
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("RSS feed HTTP %d", status)
	}
	fp := gofeed.NewParser()
	feed, err := fp.ParseString(string(body))
	if err != nil {
		return nil, err
	}
	var items []map[string]string
	for _, it := range feed.Items {
		if len(items) >= maxRSSCacheItems {
			break
		}
		safeLink := ""
		if config.IsSafeHref(it.Link) {
			safeLink = strings.TrimSpace(it.Link)
		}
		items = append(items, map[string]string{
			"title":     it.Title,
			"link":      safeLink,
			"published": it.Published,
		})
	}
	rssCacheMu.Lock()
	rssETags[u.String()] = rssETagEntry{
		etag:         hdr.Get("ETag"),
		lastModified: hdr.Get("Last-Modified"),
		title:        feed.Title,
		items:        items,
	}
	rssCacheMu.Unlock()
	return map[string]any{"title": feed.Title, "items": sliceRSSItems(items, limit)}, nil
}

func (s *Service) fetchWeather(ctx context.Context, w *config.WidgetConfig) (any, error) {
	lat := optStr(w.Options, "lat", "50.0755")
	lon := optStr(w.Options, "lon", "14.4378")
	location := optStr(w.Options, "location", "Prague")
	u := fmt.Sprintf("https://api.open-meteo.com/v1/forecast?latitude=%s&longitude=%s&current=temperature_2m,weather_code,wind_speed_10m",
		url.QueryEscape(lat), url.QueryEscape(lon))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	body, _, status, err := s.cache.FetchLimited(ctx, req, 1024*1024)
	if err != nil {
		return nil, sanitizeProxyError(err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("weather HTTP %d", status)
	}
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	parsed["location"] = location
	return parsed, nil
}

func optStr(m map[string]any, k, def string) string {
	if m == nil {
		return def
	}
	if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

func optBool(m map[string]any, k string, def bool) bool {
	if m == nil {
		return def
	}
	v, ok := m[k]
	if !ok || v == nil {
		return def
	}
	switch b := v.(type) {
	case bool:
		return b
	case string:
		switch strings.ToLower(strings.TrimSpace(b)) {
		case "true", "1", "yes", "on":
			return true
		case "false", "0", "no", "off":
			return false
		}
	}
	return def
}

func optIntClamped(m map[string]any, k string, def, minVal, maxVal int) int {
	if m == nil {
		return def
	}
	v, ok := m[k]
	if !ok || v == nil {
		return def
	}
	var parsed int
	switch n := v.(type) {
	case int:
		parsed = n
	case int64:
		parsed = int(n)
	case int32:
		parsed = int(n)
	case uint64:
		if n > math.MaxInt {
			parsed = maxVal
		} else {
			parsed = int(n)
		}
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return def
		}
		parsed = int(n)
	case float32:
		f := float64(n)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return def
		}
		parsed = int(f)
	case string:
		s := strings.TrimSpace(n)
		if s == "" {
			return def
		}
		p, err := strconv.Atoi(s)
		if err != nil {
			return def
		}
		parsed = p
	default:
		return def
	}
	if parsed < minVal {
		return minVal
	}
	if parsed > maxVal {
		return maxVal
	}
	return parsed
}

func optFloat(m map[string]any, k string, def float64) float64 {
	if m == nil {
		return def
	}
	v, ok := m[k]
	if !ok || v == nil {
		return def
	}
	switch n := v.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return def
		}
		return n
	case float32:
		f := float64(n)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return def
		}
		return f
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case int32:
		return float64(n)
	case uint64:
		return float64(n)
	case string:
		s := strings.TrimSpace(n)
		if s == "" {
			return def
		}
		p, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(p) || math.IsInf(p, 0) {
			return def
		}
		return p
	default:
		return def
	}
}
