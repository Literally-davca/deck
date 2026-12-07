package widgets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"deck/internal/config"
)

const (
	beszelMaxSparklinePoints = 30
	beszelDefaultMaxItems    = 5
	beszelMaxOverviewSystems = 30
)

var beszelSystemIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type beszelTokenEntry struct {
	token     string
	fetchedAt time.Time
}

var (
	beszelAuthMu sync.Mutex
	beszelTokens = map[string]beszelTokenEntry{}
)

func (s *Service) evalBeszel(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	ttl := parseDurationOr(w.Refresh, 15*time.Second)
	targetSys := strings.TrimSpace(optStr(w.Options, "system", ""))
	wantSpark := optBool(w.Options, "sparklines", targetSys != "")
	histKey, _, _ := resolveBeszelHistory(w.Options)
	overviewCap := 0
	if targetSys == "" && wantSpark {
		overviewCap = optIntClamped(w.Options, "max_items", beszelDefaultMaxItems, 0, beszelMaxOverviewSystems)
	}
	cacheKey := fmt.Sprintf("widget:%s:%s:beszel:%s:%t:%s:%d", boardSlug, itemID, targetSys, wantSpark, histKey, overviewCap)
	return s.cache.GetOrFetch(ctx, cacheKey, ttl, force, func(ctx context.Context) (any, error) {
		return s.fetchBeszel(ctx, w, secrets)
	})
}

func (s *Service) fetchBeszel(ctx context.Context, w *config.WidgetConfig, secrets *config.Secrets) (any, error) {
	rawURL, m1 := config.InterpolateString(w.URL, secrets, nil)
	identity, m2 := config.InterpolateString(w.Username, secrets, nil)
	pass, m3 := config.InterpolateString(w.Password, secrets, nil)
	tokOverride, m4 := config.InterpolateString(w.Token, secrets, nil)
	missing := append(append(m1, m2...), append(m3, m4...)...)
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing secret/env: %s", strings.Join(missing, ", "))
	}

	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("valid Beszel Hub URL is required")
	}
	baseURL := strings.TrimRight(u.String(), "/")
	if identity == "" {
		identity = optStr(w.Options, "username", "")
	}

	token := strings.TrimSpace(tokOverride)
	if token == "" {
		var authErr error
		token, authErr = s.getBeszelToken(ctx, baseURL, identity, pass, false)
		if authErr != nil {
			return nil, authErr
		}
	}

	body, status, err := s.fetchBeszelRecords(ctx, baseURL, token)
	if err == nil && status == http.StatusUnauthorized && tokOverride == "" && identity != "" && pass != "" {
		// Invalidate stale JWT and re-authenticate once.
		token, err = s.getBeszelToken(ctx, baseURL, identity, pass, true)
		if err != nil {
			return nil, err
		}
		body, status, err = s.fetchBeszelRecords(ctx, baseURL, token)
	}
	if err != nil {
		return nil, sanitizeProxyError(err)
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return nil, errors.New("Beszel authentication rejected (check email/password)")
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("Beszel returned HTTP %d", status)
	}

	var parsed struct {
		Items []struct {
			ID     string         `json:"id"`
			Name   string         `json:"name"`
			Status string         `json:"status"`
			Host   string         `json:"host"`
			Info   map[string]any `json:"info"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("invalid Beszel JSON response: %w", err)
	}

	targetSys := strings.TrimSpace(optStr(w.Options, "system", ""))
	wantSparklines := optBool(w.Options, "sparklines", targetSys != "")
	_, histBucket, histDur := resolveBeszelHistory(w.Options)

	if targetSys != "" {
		for _, it := range parsed.Items {
			if strings.EqualFold(it.ID, targetSys) || strings.EqualFold(it.Name, targetSys) {
				payload := buildSingleBeszelPayload(it.Name, it.Status, it.Info)
				if wantSparklines && isBeszelSystemUp(it.Status) && beszelSystemIDRe.MatchString(it.ID) {
					if series := s.fetchBeszelSparklines(ctx, baseURL, token, []string{it.ID}, histBucket, histDur); series != nil {
						if hs, ok := series[it.ID]; ok {
							attachSingleBeszelSparklines(payload, hs.cpu, hs.ram)
						}
					}
				}
				return payload, nil
			}
		}
		return nil, fmt.Errorf("Beszel system %q not found", targetSys)
	}

	rows := make([]beszelSystemRow, 0, len(parsed.Items))
	online := 0
	for _, it := range parsed.Items {
		if isBeszelSystemUp(it.Status) {
			online++
		}
		rows = append(rows, beszelSystemRow{
			ID:     it.ID,
			Name:   it.Name,
			Status: it.Status,
			CPU:    formatInfoPct(it.Info, "cpu"),
			Mem:    formatInfoPct(it.Info, "mp", "mem"),
			Disk:   formatInfoPct(it.Info, "dp", "disk"),
		})
	}

	if wantSparklines && len(rows) > 0 {
		limit := optIntClamped(w.Options, "max_items", beszelDefaultMaxItems, 0, beszelMaxOverviewSystems)
		if limit > len(rows) {
			limit = len(rows)
		}
		if limit > 0 {
			queryIDs := make([]string, 0, limit)
			seenIDs := make(map[string]struct{}, limit)
			for i := 0; i < limit; i++ {
				id := rows[i].ID
				if !isBeszelSystemUp(rows[i].Status) || !beszelSystemIDRe.MatchString(id) {
					continue
				}
				if _, dup := seenIDs[id]; dup {
					continue
				}
				seenIDs[id] = struct{}{}
				queryIDs = append(queryIDs, id)
			}
			if len(queryIDs) > 0 {
				if series := s.fetchBeszelSparklines(ctx, baseURL, token, queryIDs, histBucket, histDur); series != nil {
					for i := 0; i < limit; i++ {
						if !isBeszelSystemUp(rows[i].Status) {
							continue
						}
						if hs, ok := series[rows[i].ID]; ok {
							if len(hs.cpu) >= 2 {
								rows[i].CPUHistory = hs.cpu
							}
							if len(hs.ram) >= 2 {
								rows[i].RAMHistory = hs.ram
							}
						}
					}
				}
			}
		}
	}

	return map[string]any{
		"mode":    "overview",
		"online":  online,
		"total":   len(rows),
		"systems": rows,
	}, nil
}

type beszelSystemRow struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Status     string    `json:"status"`
	CPU        string    `json:"cpu"`
	Mem        string    `json:"mem"`
	Disk       string    `json:"disk"`
	CPUHistory []float64 `json:"cpu_history,omitempty"`
	RAMHistory []float64 `json:"ram_history,omitempty"`
}

type beszelHistorySeries struct {
	cpu []float64
	ram []float64
}

func isBeszelSystemUp(status string) bool {
	return strings.EqualFold(strings.TrimSpace(status), "up")
}

func resolveBeszelHistory(options map[string]any) (key, bucketType string, dur time.Duration) {
	switch strings.ToLower(strings.TrimSpace(optStr(options, "history", "1h"))) {
	case "6h":
		return "6h", "10m", 6 * time.Hour
	case "24h":
		return "24h", "20m", 24 * time.Hour
	default:
		return "1h", "1m", 1 * time.Hour
	}
}

func attachSingleBeszelSparklines(payload map[string]any, cpuHist, ramHist []float64) {
	spark := map[string][]float64{}
	if len(cpuHist) >= 2 {
		payload["cpu_history"] = cpuHist
		spark["cpu"] = cpuHist
	}
	if len(ramHist) >= 2 {
		payload["ram_history"] = ramHist
		spark["ram"] = ramHist
	}
	if len(spark) > 0 {
		payload["sparklines"] = spark
	}
}

func (s *Service) fetchBeszelSparklines(ctx context.Context, baseURL, token string, systemIDs []string, bucketType string, window time.Duration) map[string]beszelHistorySeries {
	validIDs := make([]string, 0, len(systemIDs))
	for _, id := range systemIDs {
		if beszelSystemIDRe.MatchString(id) {
			validIDs = append(validIDs, id)
		}
	}
	if len(validIDs) == 0 {
		return nil
	}

	cutoff := time.Now().UTC().Add(-window).Format("2006-01-02 15:04:05")
	sysClauses := make([]string, 0, len(validIDs))
	for _, id := range validIDs {
		sysClauses = append(sysClauses, fmt.Sprintf("system='%s'", id))
	}
	filter := fmt.Sprintf("(created>='%s' && type='%s' && (%s))", cutoff, bucketType, strings.Join(sysClauses, " || "))

	q := url.Values{}
	q.Set("perPage", "1000") // newest first across all systems: 30 systems need ~30 points each
	q.Set("sort", "-created")
	q.Set("filter", filter)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/collections/system_stats/records?"+q.Encode(), nil)
	if err != nil {
		return nil
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Accept", "application/json")

	body, _, status, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
	if err != nil || status < 200 || status >= 300 {
		// Swallow history sub-request errors gracefully so current metrics still render.
		return nil
	}

	var parsed struct {
		Items []struct {
			System  string         `json:"system"`
			Type    string         `json:"type"`
			Created string         `json:"created"`
			Stats   map[string]any `json:"stats"`
			CPU     any            `json:"cpu"`
			MP      any            `json:"mp"`
			Mem     any            `json:"mem"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil
	}

	rawCPU := make(map[string][]float64, len(validIDs))
	rawRAM := make(map[string][]float64, len(validIDs))
	allowed := make(map[string]struct{}, len(validIDs))
	for _, id := range validIDs {
		allowed[id] = struct{}{}
	}

	for _, rec := range parsed.Items {
		if _, ok := allowed[rec.System]; !ok {
			continue
		}
		if cpu, ok := extractBeszelStatFloat(rec.Stats, []string{"cpu"}, rec.CPU); ok {
			rawCPU[rec.System] = append(rawCPU[rec.System], clampBeszelPct(cpu))
		}
		if ram, ok := extractBeszelStatFloat(rec.Stats, []string{"mp", "mem"}, rec.MP, rec.Mem); ok {
			rawRAM[rec.System] = append(rawRAM[rec.System], clampBeszelPct(ram))
		}
	}

	out := make(map[string]beszelHistorySeries, len(validIDs))
	for _, id := range validIDs {
		cpu := finalizeBeszelSeries(rawCPU[id], beszelMaxSparklinePoints)
		ram := finalizeBeszelSeries(rawRAM[id], beszelMaxSparklinePoints)
		if len(cpu) >= 2 || len(ram) >= 2 {
			out[id] = beszelHistorySeries{cpu: cpu, ram: ram}
		}
	}
	return out
}

func extractBeszelStatFloat(stats map[string]any, keys []string, fallbacks ...any) (float64, bool) {
	if stats != nil {
		for _, k := range keys {
			if raw, ok := stats[k]; ok {
				if v, ok := parseBeszelFloat(raw); ok {
					return v, true
				}
			}
		}
	}
	for _, fb := range fallbacks {
		if v, ok := parseBeszelFloat(fb); ok {
			return v, true
		}
	}
	return 0, false
}

func parseBeszelFloat(raw any) (float64, bool) {
	if raw == nil {
		return 0, false
	}
	switch n := raw.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return 0, false
		}
		return n, true
	case float32:
		f := float64(n)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	}
	return 0, false
}

func clampBeszelPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// finalizeBeszelSeries reverses newest-first samples into oldest-first chronological order
// and evenly downsamples to at most maxPoints, returning nil when fewer than 2 points exist.
func finalizeBeszelSeries(newestFirst []float64, maxPoints int) []float64 {
	n := len(newestFirst)
	if n < 2 || maxPoints < 2 {
		return nil
	}
	// Reverse in place to oldest-first.
	for i, j := 0, n-1; i < j; i, j = i+1, j-1 {
		newestFirst[i], newestFirst[j] = newestFirst[j], newestFirst[i]
	}
	if n <= maxPoints {
		return newestFirst
	}
	out := make([]float64, maxPoints)
	for i := 0; i < maxPoints; i++ {
		idx := (i * (n - 1)) / (maxPoints - 1)
		out[i] = newestFirst[idx]
	}
	return out
}

func buildSingleBeszelPayload(name, status string, info map[string]any) map[string]any {
	metrics := []MetricItem{
		{Label: "Status", Value: fallbackMetricStr(status, "unknown")},
		{Label: "CPU", Value: formatInfoPct(info, "cpu"), Unit: "%"},
		{Label: "RAM", Value: formatInfoPct(info, "mp", "mem"), Unit: "%"},
		{Label: "Disk", Value: formatInfoPct(info, "dp", "disk"), Unit: "%"},
	}
	if tVal := formatInfoNum(info, "t", "temp"); tVal != "" {
		metrics = append(metrics, MetricItem{Label: "Temp", Value: tVal, Unit: "°C"})
	}
	return map[string]any{
		"mode":    "single",
		"name":    name,
		"status":  status,
		"metrics": metrics,
	}
}

func formatInfoPct(info map[string]any, keys ...string) string {
	v := formatInfoNum(info, keys...)
	if v == "" {
		return "-"
	}
	return v
}

func formatInfoNum(info map[string]any, keys ...string) string {
	if info == nil {
		return ""
	}
	for _, k := range keys {
		if raw, ok := info[k]; ok {
			switch n := raw.(type) {
			case float64:
				return fmt.Sprintf("%.0f", n)
			case int:
				return fmt.Sprintf("%d", n)
			case json.Number:
				return n.String()
			}
		}
	}
	return ""
}

func fallbackMetricStr(v, d string) string {
	if strings.TrimSpace(v) == "" {
		return d
	}
	return v
}

func (s *Service) getBeszelToken(ctx context.Context, baseURL, identity, password string, forceRefresh bool) (string, error) {
	if strings.TrimSpace(identity) == "" || strings.TrimSpace(password) == "" {
		return "", errors.New("Beszel username/email and password (or token) are required")
	}
	key := baseURL + "|" + identity
	if !forceRefresh {
		beszelAuthMu.Lock()
		ent, ok := beszelTokens[key]
		beszelAuthMu.Unlock()
		if ok && ent.token != "" && time.Since(ent.fetchedAt) < 12*time.Hour {
			return ent.token, nil
		}
	}

	payload, _ := json.Marshal(map[string]string{"identity": identity, "password": password})
	var lastErr, usersErr error
	for _, ep := range []string{"/api/collections/users/auth-with-password", "/api/collections/_superusers/auth-with-password"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+ep, bytes.NewReader(payload))
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := s.cache.client.Do(req)
		if err != nil {
			lastErr = sanitizeProxyError(err)
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var authResp struct {
				Token string `json:"token"`
			}
			if json.Unmarshal(b, &authResp) == nil && authResp.Token != "" {
				beszelAuthMu.Lock()
				beszelTokens[key] = beszelTokenEntry{token: authResp.Token, fetchedAt: time.Now()}
				beszelAuthMu.Unlock()
				return authResp.Token, nil
			}
		}
		lastErr = beszelAuthError(resp.StatusCode, b)
		if usersErr == nil {
			usersErr = lastErr
		}
	}
	// The superuser attempt is a fallback; its answer says nothing about a normal account.
	if usersErr != nil {
		lastErr = usersErr
	}
	if lastErr == nil {
		lastErr = errors.New("Beszel authentication failed")
	}
	return "", lastErr
}

func beszelAuthError(status int, body []byte) error {
	switch {
	case status == http.StatusUnauthorized && bytes.Contains(body, []byte("mfaId")):
		return errors.New("Beszel asks for a second factor; use an account without MFA (HTTP 401)")
	case status == http.StatusBadRequest:
		return errors.New("Beszel rejected the sign-in: wrong email or password (HTTP 400)")
	case status == http.StatusForbidden:
		return errors.New("Beszel has password sign-in turned off (HTTP 403)")
	case status == http.StatusNotFound:
		return errors.New("no Beszel API at this address (HTTP 404)")
	}
	return fmt.Errorf("Beszel auth HTTP %d", status)
}

func (s *Service) fetchBeszelRecords(ctx context.Context, baseURL, token string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/collections/systems/records?perPage=30&sort=name", nil)
	if err != nil {
		return nil, 0, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Accept", "application/json")
	body, _, status, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
	return body, status, sanitizeProxyError(err)
}
