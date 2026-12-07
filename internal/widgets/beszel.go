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
	"strings"
	"sync"
	"time"

	"deck/internal/config"
)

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
	cacheKey := fmt.Sprintf("widget:%s:%s:beszel:%s", boardSlug, itemID, optStr(w.Options, "system", ""))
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
	if targetSys != "" {
		for _, it := range parsed.Items {
			if strings.EqualFold(it.ID, targetSys) || strings.EqualFold(it.Name, targetSys) {
				return buildSingleBeszelPayload(it.Name, it.Status, it.Info), nil
			}
		}
		return nil, fmt.Errorf("Beszel system %q not found", targetSys)
	}

	type sysRow struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Status string `json:"status"`
		CPU    string `json:"cpu"`
		Mem    string `json:"mem"`
		Disk   string `json:"disk"`
	}
	rows := make([]sysRow, 0, len(parsed.Items))
	online := 0
	for _, it := range parsed.Items {
		if strings.EqualFold(it.Status, "up") {
			online++
		}
		rows = append(rows, sysRow{
			ID:     it.ID,
			Name:   it.Name,
			Status: it.Status,
			CPU:    formatInfoPct(it.Info, "cpu"),
			Mem:    formatInfoPct(it.Info, "mp", "mem"),
			Disk:   formatInfoPct(it.Info, "dp", "disk"),
		})
	}
	return map[string]any{
		"mode":    "overview",
		"online":  online,
		"total":   len(rows),
		"systems": rows,
	}, nil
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
