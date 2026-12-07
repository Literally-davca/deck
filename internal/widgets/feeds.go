package widgets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/mmcdole/gofeed"

	"deck/internal/config"
)

type rssETagEntry struct {
	etag         string
	lastModified string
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
		return s.cache.GetOrFetch(ctx, "feed:rss:"+boardSlug+":"+itemID, ttl, force, func(ctx context.Context) (any, error) {
			return s.fetchRSS(ctx, w.URL, 8)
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
		return map[string]any{"items": prev.items}, nil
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
		if len(items) >= limit {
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
		items:        items,
	}
	rssCacheMu.Unlock()
	return map[string]any{"title": feed.Title, "items": items}, nil
}

func (s *Service) fetchReleases(ctx context.Context, w *config.WidgetConfig, secrets *config.Secrets) (any, error) {
	repo := optStr(w.Options, "repo", "")
	if repo == "" && w.URL != "" {
		repo = w.URL
	}
	repo = strings.TrimPrefix(strings.TrimSpace(repo), "https://github.com/")
	repo = strings.Trim(repo, "/")
	if !strings.Contains(repo, "/") {
		return nil, errors.New("releases widget expects repo owner/name")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+repo+"/releases?per_page=5", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Deck/1.0")
	if tok, _ := config.InterpolateString(w.Token, secrets, nil); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	body, _, status, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
	if err != nil {
		return nil, sanitizeProxyError(err)
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("GitHub releases HTTP %d", status)
	}
	var raw []struct {
		TagName     string `json:"tag_name"`
		Name        string `json:"name"`
		HTMLURL     string `json:"html_url"`
		PublishedAt string `json:"published_at"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	return map[string]any{"repo": repo, "releases": raw}, nil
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
