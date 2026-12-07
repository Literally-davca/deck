package widgets

import (
	"bytes"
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

type crowdsecDecision struct {
	ID       int64  `json:"id"`
	Origin   string `json:"origin"`
	Type     string `json:"type"`
	Scope    string `json:"scope"`
	Value    string `json:"value"`
	Duration string `json:"duration"`
	Scenario string `json:"scenario"`
}

type crowdsecAlert struct {
	ID          int64  `json:"id"`
	Scenario    string `json:"scenario"`
	Message     string `json:"message"`
	CreatedAt   string `json:"created_at"`
	EventsCount int    `json:"events_count"`
	Source      struct {
		Scope string `json:"scope"`
		Value string `json:"value"`
		IP    string `json:"ip"`
		CN    string `json:"cn"`
	} `json:"source"`
}

type crowdsecItem struct {
	Scenario  string `json:"scenario"`
	Source    string `json:"source,omitempty"`
	Country   string `json:"country,omitempty"`
	Origin    string `json:"origin,omitempty"`
	Type      string `json:"type,omitempty"`
	Duration  string `json:"duration,omitempty"`
	Events    int    `json:"events,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

// evalCrowdSec queries CrowdSec LAPI active decisions and 24h alerts using X-Api-Key.
func (s *Service) evalCrowdSec(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	if w == nil {
		return CacheResult{Error: "widget config is required"}
	}
	ttl := parseDurationOr(w.Refresh, 60*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:crowdsec", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "CrowdSec")
		if err != nil {
			return nil, err
		}
		apiKey, err := crowdsecResolveKey(w, secrets)
		if err != nil {
			return nil, err
		}
		if apiKey == "" {
			return nil, errors.New("CrowdSec API key is required")
		}

		insecureTLS := optBool(w.Options, "insecure_tls", false)
		includeCAPI := optBool(w.Options, "include_capi", false)
		warnThreshold := optIntClamped(w.Options, "warn_threshold", 0, 0, 1_000_000)
		maxItems := optIntClamped(w.Options, "max_items", 4, 0, 30)

		var insecureCli *http.Client
		if insecureTLS {
			insecureCli = httpClientForWidget(true, false)
		}

		// Ask LAPI to leave the community blocklist out: it alone can exceed the response limit.
		decisionsURL := base + "/v1/decisions"
		if !includeCAPI {
			decisionsURL += "?origins=crowdsec,cscli,cscli-import,console,lists"
		}
		decBody, decStatus, err := s.crowdsecDoGet(ctx, insecureCli, decisionsURL, apiKey)
		if err != nil {
			return nil, err
		}
		if decStatus < 200 || decStatus >= 300 {
			return nil, fmt.Errorf("CrowdSec HTTP %d", decStatus)
		}

		decisions, err := crowdsecDecodeDecisions(decBody)
		if err != nil {
			return nil, fmt.Errorf("invalid CrowdSec decisions response: %w", err)
		}

		filtered := make([]crowdsecDecision, 0, len(decisions))
		decisionScenarios := make(map[string]int)
		for _, d := range decisions {
			if !includeCAPI && strings.EqualFold(strings.TrimSpace(d.Origin), "CAPI") {
				continue
			}
			filtered = append(filtered, d)
			if sc := strings.TrimSpace(d.Scenario); sc != "" {
				decisionScenarios[sc]++
			}
		}
		activeBans := len(filtered)

		alertsAvailable := false
		alertsRestricted := false
		var alerts []crowdsecAlert

		alertBody, alertStatus, alertErr := s.crowdsecDoGet(ctx, insecureCli, base+"/v1/alerts?since=24h&limit=20", apiKey)
		if alertErr != nil {
			return nil, alertErr
		}
		switch {
		case alertStatus == http.StatusUnauthorized || alertStatus == http.StatusForbidden:
			alertsRestricted = true
		case alertStatus >= 200 && alertStatus < 300:
			decodedAlerts, err := crowdsecDecodeAlerts(alertBody)
			if err != nil {
				return nil, fmt.Errorf("invalid CrowdSec alerts response: %w", err)
			}
			alerts = decodedAlerts
			alertsAvailable = true
		default:
			return nil, fmt.Errorf("CrowdSec alerts HTTP %d", alertStatus)
		}

		alertScenarios := make(map[string]int)
		for _, a := range alerts {
			if sc := strings.TrimSpace(a.Scenario); sc != "" {
				alertScenarios[sc]++
			}
		}

		topScenario := crowdsecTopScenario(alertScenarios)
		if topScenario == "" {
			topScenario = crowdsecTopScenario(decisionScenarios)
		}

		items := crowdsecBuildItems(alerts, filtered, maxItems)
		topMetricVal := topScenario
		if topMetricVal == "" {
			topMetricVal = "-"
		}

		metrics := []MetricItem{
			{Label: "Active bans", Value: strconv.Itoa(activeBans)},
		}
		if alertsAvailable {
			metrics = append(metrics, MetricItem{Label: "Alerts 24h", Value: strconv.Itoa(len(alerts))})
		}
		metrics = append(metrics, MetricItem{Label: "Top scenario", Value: topMetricVal})

		out := map[string]any{
			"active_bans":    activeBans,
			"include_capi":   includeCAPI,
			"warn_threshold": warnThreshold,
			"items":          items,
			"metrics":        metrics,
		}
		if topScenario != "" {
			out["top_scenario"] = topScenario
		}
		if alertsAvailable {
			out["alerts_24h"] = len(alerts)
		}
		if alertsRestricted {
			out["alerts_restricted"] = true
		}
		return out, nil
	})
}

func crowdsecResolveKey(w *config.WidgetConfig, secrets *config.Secrets) (string, error) {
	for _, raw := range []string{w.APIKey, w.Token} {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		v, missing := config.InterpolateString(raw, secrets, nil)
		if len(missing) > 0 {
			return "", fmt.Errorf("missing secret/env: %s", strings.Join(missing, ", "))
		}
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), nil
		}
	}
	return "", nil
}

func (s *Service) crowdsecDoGet(ctx context.Context, insecureCli *http.Client, targetURL, apiKey string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("X-Api-Key", apiKey)
	req.Header.Set("Accept", "application/json")

	if insecureCli == nil {
		body, _, status, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
		if err != nil {
			return nil, 0, sanitizeProxyError(err)
		}
		return body, status, nil
	}

	resp, err := insecureCli.Do(req)
	if err != nil {
		return nil, 0, sanitizeProxyError(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxUpstreamBodyBytes+1))
	if err != nil {
		return nil, resp.StatusCode, sanitizeProxyError(err)
	}
	if int64(len(body)) > MaxUpstreamBodyBytes {
		return nil, resp.StatusCode, fmt.Errorf("upstream response exceeded %d bytes", MaxUpstreamBodyBytes)
	}
	return body, resp.StatusCode, nil
}

func crowdsecDecodeDecisions(body []byte) ([]crowdsecDecision, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var decisions []crowdsecDecision
	if err := json.Unmarshal(trimmed, &decisions); err != nil {
		return nil, err
	}
	return decisions, nil
}

func crowdsecDecodeAlerts(body []byte) ([]crowdsecAlert, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var alerts []crowdsecAlert
	if err := json.Unmarshal(trimmed, &alerts); err != nil {
		return nil, err
	}
	return alerts, nil
}

func crowdsecTopScenario(counts map[string]int) string {
	bestName := ""
	bestCount := 0
	for name, cnt := range counts {
		if cnt > bestCount || (cnt == bestCount && cnt > 0 && (bestName == "" || name < bestName)) {
			bestName = name
			bestCount = cnt
		}
	}
	return bestName
}

func crowdsecBuildItems(alerts []crowdsecAlert, decisions []crowdsecDecision, maxItems int) []crowdsecItem {
	if maxItems <= 0 {
		return []crowdsecItem{}
	}
	items := make([]crowdsecItem, 0, maxItems)
	if len(alerts) > 0 {
		for _, a := range alerts {
			if len(items) >= maxItems {
				break
			}
			src := strings.TrimSpace(a.Source.Value)
			if src == "" {
				src = strings.TrimSpace(a.Source.IP)
			}
			sc := strings.TrimSpace(a.Scenario)
			if sc == "" {
				sc = strings.TrimSpace(a.Message)
			}
			items = append(items, crowdsecItem{
				Scenario:  sc,
				Source:    src,
				Country:   strings.TrimSpace(a.Source.CN),
				Events:    a.EventsCount,
				CreatedAt: strings.TrimSpace(a.CreatedAt),
			})
		}
		return items
	}
	for _, d := range decisions {
		if len(items) >= maxItems {
			break
		}
		items = append(items, crowdsecItem{
			Scenario: strings.TrimSpace(d.Scenario),
			Source:   strings.TrimSpace(d.Value),
			Origin:   strings.TrimSpace(d.Origin),
			Type:     strings.TrimSpace(d.Type),
			Duration: strings.TrimSpace(d.Duration),
		})
	}
	return items
}

type authentikOutpost struct {
	Name    string `json:"name"`
	Healthy bool   `json:"healthy"`
	pk      string
}

type authentikEventPage struct {
	Pagination struct {
		Next int `json:"next"`
	} `json:"pagination"`
	Results []struct {
		Created time.Time `json:"created"`
	} `json:"results"`
}

type authentikPaginatedCount struct {
	Pagination struct {
		Count int `json:"count"`
	} `json:"pagination"`
}

type authentikOutpostList struct {
	Results []struct {
		PK   string `json:"pk"`
		Name string `json:"name"`
	} `json:"results"`
}

// evalAuthentik queries Authentik /api/v3/ active users, 24h failed logins, and outpost health
// returning aggregate counts and outpost { name, healthy } only (zero PII).
func (s *Service) evalAuthentik(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	if w == nil {
		return CacheResult{Error: "widget config is required"}
	}
	ttl := parseDurationOr(w.Refresh, 60*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:authentik", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "Authentik")
		if err != nil {
			return nil, err
		}
		tok, err := authentikResolveToken(w, secrets)
		if err != nil {
			return nil, err
		}
		if tok == "" {
			return nil, errors.New("Authentik API token is required")
		}

		insecureTLS := optBool(w.Options, "insecure_tls", false)
		warnFailed := optIntClamped(w.Options, "warn_failed_logins", 0, 0, 1_000_000)

		var insecureCli *http.Client
		if insecureTLS {
			insecureCli = httpClientForWidget(true, false)
		}

		forbiddenCount := 0

		// 1. Active users count
		var activeUsers *int
		usersBody, usersStatus, err := s.authentikDoGet(ctx, insecureCli, base+"/api/v3/core/users/?is_active=true&page_size=1", tok)
		if err != nil {
			return nil, err
		}
		switch {
		case usersStatus == http.StatusForbidden:
			forbiddenCount++
		case usersStatus >= 200 && usersStatus < 300:
			cnt, err := authentikDecodeCount(usersBody)
			if err != nil {
				return nil, fmt.Errorf("invalid Authentik users response: %w", err)
			}
			activeUsers = &cnt
		default:
			return nil, fmt.Errorf("Authentik HTTP %d", usersStatus)
		}

		// 2. 24h failed login events. The events API has no date filter, so walk newest-first.
		var failedLogins *int
		since := time.Now().UTC().Add(-24 * time.Hour)
		recent := 0
		// shortcut: stops at 1000 events; raise the cap if a warn threshold above that matters.
		for page := 1; page <= 10; page++ {
			eventsURL := fmt.Sprintf("%s/api/v3/events/events/?action=login_failed&ordering=-created&page_size=100&page=%d", base, page)
			eventsBody, eventsStatus, err := s.authentikDoGet(ctx, insecureCli, eventsURL, tok)
			if err != nil {
				return nil, err
			}
			if eventsStatus == http.StatusForbidden {
				forbiddenCount++
				break
			}
			if eventsStatus < 200 || eventsStatus >= 300 {
				return nil, fmt.Errorf("Authentik HTTP %d", eventsStatus)
			}
			var events authentikEventPage
			if err := json.Unmarshal(eventsBody, &events); err != nil {
				return nil, fmt.Errorf("invalid Authentik events response: %w", err)
			}
			older := false
			for _, ev := range events.Results {
				if ev.Created.Before(since) {
					older = true
					break
				}
				recent++
			}
			count := recent
			failedLogins = &count
			if older || events.Pagination.Next <= page {
				break
			}
		}

		// 3. Outpost instances
		var outposts []authentikOutpost
		outpostsBody, outpostsStatus, err := s.authentikDoGet(ctx, insecureCli, base+"/api/v3/outposts/instances/?page_size=10", tok)
		if err != nil {
			return nil, err
		}
		switch {
		case outpostsStatus == http.StatusForbidden:
			forbiddenCount++
		case outpostsStatus >= 200 && outpostsStatus < 300:
			decoded, err := authentikDecodeOutposts(outpostsBody)
			if err != nil {
				return nil, fmt.Errorf("invalid Authentik outposts response: %w", err)
			}
			outposts = decoded
			// The list carries no health; each outpost reports its connected instances separately.
			for i := range outposts {
				body, status, err := s.authentikDoGet(ctx, insecureCli, base+"/api/v3/outposts/instances/"+url.PathEscape(outposts[i].pk)+"/health/", tok)
				if err != nil {
					return nil, err
				}
				if status < 200 || status >= 300 {
					outposts = nil // unknown health is not "healthy"
					break
				}
				var seen []struct {
					LastSeen string `json:"last_seen"`
				}
				if err := json.Unmarshal(body, &seen); err != nil {
					return nil, fmt.Errorf("invalid Authentik outpost health response: %w", err)
				}
				for _, inst := range seen {
					outposts[i].Healthy = outposts[i].Healthy || inst.LastSeen != ""
				}
			}
		default:
			return nil, fmt.Errorf("Authentik HTTP %d", outpostsStatus)
		}

		if forbiddenCount == 3 {
			return nil, errors.New("Authentik HTTP 403: token lacks required read permissions")
		}

		metrics := make([]MetricItem, 0, 3)
		out := map[string]any{
			"warn_failed_logins": warnFailed,
		}
		if activeUsers != nil {
			out["active_users"] = *activeUsers
			metrics = append(metrics, MetricItem{Label: "Active users", Value: strconv.Itoa(*activeUsers)})
		}
		if failedLogins != nil {
			out["failed_logins_24h"] = *failedLogins
			metrics = append(metrics, MetricItem{Label: "Failed logins 24h", Value: strconv.Itoa(*failedLogins)})
		}
		if len(outposts) > 0 {
			healthyCount := 0
			for _, op := range outposts {
				if op.Healthy {
					healthyCount++
				}
			}
			out["outposts"] = outposts
			out["outposts_healthy"] = healthyCount
			out["outposts_total"] = len(outposts)
			metrics = append(metrics, MetricItem{Label: "Outposts", Value: fmt.Sprintf("%d/%d", healthyCount, len(outposts))})
		}
		out["metrics"] = metrics
		return out, nil
	})
}

func authentikResolveToken(w *config.WidgetConfig, secrets *config.Secrets) (string, error) {
	for _, raw := range []string{w.Token, w.APIKey} {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		v, missing := config.InterpolateString(raw, secrets, nil)
		if len(missing) > 0 {
			return "", fmt.Errorf("missing secret/env: %s", strings.Join(missing, ", "))
		}
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), nil
		}
	}
	return "", nil
}

func (s *Service) authentikDoGet(ctx context.Context, insecureCli *http.Client, targetURL, token string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	if insecureCli == nil {
		body, _, status, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
		if err != nil {
			return nil, 0, sanitizeProxyError(err)
		}
		return body, status, nil
	}

	resp, err := insecureCli.Do(req)
	if err != nil {
		return nil, 0, sanitizeProxyError(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxUpstreamBodyBytes+1))
	if err != nil {
		return nil, resp.StatusCode, sanitizeProxyError(err)
	}
	if int64(len(body)) > MaxUpstreamBodyBytes {
		return nil, resp.StatusCode, fmt.Errorf("upstream response exceeded %d bytes", MaxUpstreamBodyBytes)
	}
	return body, resp.StatusCode, nil
}

func authentikDecodeCount(body []byte) (int, error) {
	var parsed authentikPaginatedCount
	if err := json.Unmarshal(body, &parsed); err != nil {
		return 0, err
	}
	if parsed.Pagination.Count < 0 {
		return 0, nil
	}
	return parsed.Pagination.Count, nil
}

func authentikDecodeOutposts(body []byte) ([]authentikOutpost, error) {
	var parsed authentikOutpostList
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	out := make([]authentikOutpost, 0, len(parsed.Results))
	for _, r := range parsed.Results {
		name := strings.TrimSpace(r.Name)
		if name == "" {
			continue
		}
		out = append(out, authentikOutpost{Name: name, pk: r.PK})
	}
	return out, nil
}
