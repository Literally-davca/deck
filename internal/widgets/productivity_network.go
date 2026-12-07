package widgets

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"time"

	"deck/internal/config"
)

func httpClientForWidget(insecureTLS, withJar bool) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if insecureTLS {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // explicit user opt-in for self-signed homelab TLS
	}
	cli := &http.Client{
		Timeout:   6 * time.Second,
		Transport: tr,
	}
	if withJar {
		jar, _ := cookiejar.New(nil)
		cli.Jar = jar
	}
	return cli
}

func resolveBaseURL(raw string, secrets *config.Secrets, name string) (string, error) {
	resolved, missing := config.InterpolateString(raw, secrets, nil)
	if len(missing) > 0 {
		return "", fmt.Errorf("missing secret/env: %s", strings.Join(missing, ", "))
	}
	u, err := url.Parse(strings.TrimSpace(resolved))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("valid %s URL is required", name)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func resolveFirstCred(w *config.WidgetConfig, secrets *config.Secrets) (string, error) {
	for _, raw := range []string{w.APIKey, w.Token, w.Password} {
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

func resolveUserPass(w *config.WidgetConfig, secrets *config.Secrets) (string, string, error) {
	u, m1 := config.InterpolateString(w.Username, secrets, nil)
	p, m2 := config.InterpolateString(w.Password, secrets, nil)
	if len(m1)+len(m2) > 0 {
		return "", "", fmt.Errorf("missing secret/env: %s", strings.Join(append(m1, m2...), ", "))
	}
	return strings.TrimSpace(u), strings.TrimSpace(p), nil
}

func isInsecureTLS(w *config.WidgetConfig) bool {
	if w == nil || w.Options == nil {
		return false
	}
	v, _ := w.Options["insecure_tls"].(bool)
	return v
}

func formatBytesHuman(n float64) string {
	if n < 0 {
		n = 0
	}
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	i := 0
	for n >= 1024 && i < len(units)-1 {
		n /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f %s", n, units[i])
	}
	return fmt.Sprintf("%.1f %s", n, units[i])
}

// 1. Immich: photos, videos, storage usage via GET /api/server/statistics.
func (s *Service) evalImmich(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	ttl := parseDurationOr(w.Refresh, 60*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:immich", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "Immich")
		if err != nil {
			return nil, err
		}
		key, err := resolveFirstCred(w, secrets)
		if err != nil {
			return nil, err
		}
		if key == "" {
			return nil, errors.New("Immich API key is required")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/server/statistics", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("x-api-key", key)
		req.Header.Set("Accept", "application/json")
		body, _, status, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
		if err != nil {
			return nil, sanitizeProxyError(err)
		}
		if status < 200 || status >= 300 {
			return nil, fmt.Errorf("Immich HTTP %d", status)
		}
		var parsed struct {
			Photos int64   `json:"photos"`
			Videos int64   `json:"videos"`
			Usage  float64 `json:"usage"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, err
		}
		return map[string]any{
			"metrics": []MetricItem{
				{Label: "Photos", Value: strconv.FormatInt(parsed.Photos, 10)},
				{Label: "Videos", Value: strconv.FormatInt(parsed.Videos, 10)},
				{Label: "Storage", Value: formatBytesHuman(parsed.Usage)},
			},
		}, nil
	})
}

// 2. Paperless-ngx: total documents & inbox count via GET /api/statistics/.
func (s *Service) evalPaperless(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	ttl := parseDurationOr(w.Refresh, 60*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:paperless", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "Paperless-ngx")
		if err != nil {
			return nil, err
		}
		key, err := resolveFirstCred(w, secrets)
		if err != nil {
			return nil, err
		}
		if key == "" {
			return nil, errors.New("Paperless-ngx API token is required")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/statistics/", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Token "+key)
		req.Header.Set("Accept", "application/json")
		body, _, status, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
		if err != nil {
			return nil, sanitizeProxyError(err)
		}
		if status < 200 || status >= 300 {
			return nil, fmt.Errorf("Paperless-ngx HTTP %d", status)
		}
		var parsed struct {
			DocumentsTotal int `json:"documents_total"`
			DocumentsInbox int `json:"documents_inbox"`
			TagCount       int `json:"tag_count"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, err
		}
		metrics := []MetricItem{
			{Label: "Documents", Value: strconv.Itoa(parsed.DocumentsTotal)},
			{Label: "Inbox", Value: strconv.Itoa(parsed.DocumentsInbox)},
		}
		if parsed.TagCount > 0 {
			metrics = append(metrics, MetricItem{Label: "Tags", Value: strconv.Itoa(parsed.TagCount)})
		}
		return map[string]any{"metrics": metrics}, nil
	})
}

// 3. Nextcloud: serverinfo version, active users, and free storage.
func (s *Service) evalNextcloud(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	ttl := parseDurationOr(w.Refresh, 60*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:nextcloud", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "Nextcloud")
		if err != nil {
			return nil, err
		}
		tok, err := resolveFirstCred(w, secrets)
		if err != nil {
			return nil, err
		}
		user, pass, err := resolveUserPass(w, secrets)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/ocs/v2.php/apps/serverinfo/api/v1/info?format=json", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("OCS-APIRequest", "true")
		req.Header.Set("Accept", "application/json")
		if user != "" && pass != "" {
			enc := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
			req.Header.Set("Authorization", "Basic "+enc)
		} else if tok != "" {
			req.Header.Set("NC-Token", tok)
		}
		body, _, status, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
		if err != nil {
			return nil, sanitizeProxyError(err)
		}
		if status < 200 || status >= 300 {
			return nil, fmt.Errorf("Nextcloud HTTP %d", status)
		}
		var parsed struct {
			OCS struct {
				Data struct {
					Nextcloud struct {
						System struct {
							Version   string  `json:"version"`
							Freespace float64 `json:"freespace"`
							Apps      struct {
								NumUpdatesAvailable int `json:"num_updates_available"`
							} `json:"apps"`
						} `json:"system"`
						Storage struct {
							NumUsers int `json:"num_users"`
						} `json:"storage"`
					} `json:"nextcloud"`
					ActiveUsers struct {
						Last24Hours int `json:"last24hours"`
					} `json:"activeUsers"`
				} `json:"data"`
			} `json:"ocs"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, err
		}
		sys := parsed.OCS.Data.Nextcloud.System
		ver := sys.Version
		if ver == "" {
			ver = "ok"
		}
		metrics := []MetricItem{
			{Label: "Version", Value: ver},
			{Label: "Free", Value: formatBytesHuman(sys.Freespace)},
			{Label: "Users", Value: fmt.Sprintf("%d/%d", parsed.OCS.Data.ActiveUsers.Last24Hours, parsed.OCS.Data.Nextcloud.Storage.NumUsers)},
		}
		if sys.Apps.NumUpdatesAvailable > 0 {
			metrics = append(metrics, MetricItem{Label: "Updates", Value: strconv.Itoa(sys.Apps.NumUpdatesAvailable)})
		}
		return map[string]any{"metrics": metrics}, nil
	})
}

// 4. Gitea / Forgejo: repos, unread notifications, and open issues.
func (s *Service) evalGitea(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	ttl := parseDurationOr(w.Refresh, 60*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:gitea", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "Gitea/Forgejo")
		if err != nil {
			return nil, err
		}
		tok, err := resolveFirstCred(w, secrets)
		if err != nil {
			return nil, err
		}
		if tok == "" {
			return nil, errors.New("Gitea/Forgejo access token is required")
		}
		doGet := func(ep string) ([]byte, int, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+ep, nil)
			if err != nil {
				return nil, 0, err
			}
			req.Header.Set("Authorization", "token "+tok)
			req.Header.Set("Accept", "application/json")
			b, _, st, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
			if err != nil {
				return nil, 0, sanitizeProxyError(err)
			}
			return b, st, nil
		}

		repoBody, st, err := doGet("/api/v1/user/repos?limit=50")
		if err != nil {
			return nil, err
		}
		if st < 200 || st >= 300 {
			return nil, fmt.Errorf("Gitea HTTP %d", st)
		}
		var repos []struct {
			OpenIssuesCount int `json:"open_issues_count"`
		}
		if err := json.Unmarshal(repoBody, &repos); err != nil {
			return nil, err
		}
		openIssues := 0
		for _, r := range repos {
			openIssues += r.OpenIssuesCount
		}

		unread := 0
		if notifBody, nSt, nErr := doGet("/api/v1/notifications?limit=50"); nErr == nil && nSt >= 200 && nSt < 300 {
			var notifs []struct {
				Unread bool `json:"unread"`
			}
			if json.Unmarshal(notifBody, &notifs) == nil {
				for _, n := range notifs {
					if n.Unread {
						unread++
					}
				}
			}
		}
		return map[string]any{
			"metrics": []MetricItem{
				{Label: "Repos", Value: strconv.Itoa(len(repos))},
				{Label: "Unread", Value: strconv.Itoa(unread)},
				{Label: "Issues", Value: strconv.Itoa(openIssues)},
			},
		}, nil
	})
}

// 5. Traefik: HTTP routers, services, and middlewares overview via GET /api/overview.
func (s *Service) evalTraefik(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	ttl := parseDurationOr(w.Refresh, 30*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:traefik", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "Traefik")
		if err != nil {
			return nil, err
		}
		user, pass, err := resolveUserPass(w, secrets)
		if err != nil {
			return nil, err
		}
		tok, err := resolveFirstCred(w, secrets)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/overview", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		if user != "" && pass != "" {
			enc := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
			req.Header.Set("Authorization", "Basic "+enc)
		} else if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		body, _, status, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
		if err != nil {
			return nil, sanitizeProxyError(err)
		}
		if status < 200 || status >= 300 {
			return nil, fmt.Errorf("Traefik HTTP %d", status)
		}
		var parsed struct {
			HTTP struct {
				Routers struct {
					Total  int `json:"total"`
					Errors int `json:"errors"`
				} `json:"routers"`
				Services struct {
					Total int `json:"total"`
				} `json:"services"`
				Middlewares struct {
					Total int `json:"total"`
				} `json:"middlewares"`
			} `json:"http"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, err
		}
		metrics := []MetricItem{
			{Label: "Routers", Value: strconv.Itoa(parsed.HTTP.Routers.Total)},
			{Label: "Services", Value: strconv.Itoa(parsed.HTTP.Services.Total)},
			{Label: "Middlewares", Value: strconv.Itoa(parsed.HTTP.Middlewares.Total)},
		}
		if parsed.HTTP.Routers.Errors > 0 {
			metrics = append(metrics, MetricItem{Label: "Errors", Value: strconv.Itoa(parsed.HTTP.Routers.Errors)})
		}
		return map[string]any{"metrics": metrics}, nil
	})
}

// 6. Nginx Proxy Manager: proxy hosts (enabled/total) and SSL certs via Bearer token or POST /api/tokens.
func (s *Service) evalNPM(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	ttl := parseDurationOr(w.Refresh, 30*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:npm", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "Nginx Proxy Manager")
		if err != nil {
			return nil, err
		}
		tok, err := resolveFirstCred(w, secrets)
		if err != nil {
			return nil, err
		}
		user, pass, err := resolveUserPass(w, secrets)
		if err != nil {
			return nil, err
		}
		bearer := ""
		if strings.TrimSpace(w.Token) != "" || strings.TrimSpace(w.APIKey) != "" {
			bearer = tok
		} else if user != "" && pass != "" {
			payload, _ := json.Marshal(map[string]string{"identity": user, "secret": pass})
			loginReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/tokens", bytes.NewReader(payload))
			if err != nil {
				return nil, err
			}
			loginReq.Header.Set("Content-Type", "application/json")
			loginBody, _, st, err := s.cache.FetchLimited(ctx, loginReq, 64*1024)
			if err != nil {
				return nil, sanitizeProxyError(err)
			}
			if st < 200 || st >= 300 {
				return nil, fmt.Errorf("NPM login HTTP %d", st)
			}
			var lr struct {
				Token string `json:"token"`
			}
			if err := json.Unmarshal(loginBody, &lr); err != nil || lr.Token == "" {
				return nil, errors.New("NPM token response missing token")
			}
			bearer = lr.Token
		} else {
			return nil, errors.New("NPM requires username + password or API token")
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/nginx/proxy-hosts", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+bearer)
		req.Header.Set("Accept", "application/json")
		body, _, status, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
		if err != nil {
			return nil, sanitizeProxyError(err)
		}
		if status < 200 || status >= 300 {
			return nil, fmt.Errorf("NPM HTTP %d", status)
		}
		var hosts []struct {
			Enabled       any `json:"enabled"`
			CertificateID any `json:"certificate_id"`
		}
		if err := json.Unmarshal(body, &hosts); err != nil {
			return nil, err
		}
		enabledCount := 0
		sslCount := 0
		for _, h := range hosts {
			switch v := h.Enabled.(type) {
			case bool:
				if v {
					enabledCount++
				}
			case float64:
				if v != 0 {
					enabledCount++
				}
			}
			switch c := h.CertificateID.(type) {
			case float64:
				if c > 0 {
					sslCount++
				}
			case string:
				if c != "" && c != "0" {
					sslCount++
				}
			}
		}
		return map[string]any{
			"metrics": []MetricItem{
				{Label: "Hosts", Value: fmt.Sprintf("%d/%d", enabledCount, len(hosts))},
				{Label: "SSL", Value: strconv.Itoa(sslCount)},
			},
		}, nil
	})
}

// 7. UniFi Controller / UniFi OS: WAN health, active clients, and devices.
func (s *Service) evalUniFi(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	ttl := parseDurationOr(w.Refresh, 30*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:unifi", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "UniFi")
		if err != nil {
			return nil, err
		}
		site := optStr(w.Options, "site", "default")
		apiKey, err := resolveFirstCred(w, secrets)
		if err != nil {
			return nil, err
		}
		user, pass, err := resolveUserPass(w, secrets)
		if err != nil {
			return nil, err
		}
		useAPIKey := strings.TrimSpace(w.APIKey) != "" || strings.TrimSpace(w.Token) != ""
		cli := httpClientForWidget(isInsecureTLS(w), !useAPIKey)

		isUniFiOS := false
		if !useAPIKey {
			if user == "" || pass == "" {
				return nil, errors.New("UniFi requires API key or username + password")
			}
			loginBody, _ := json.Marshal(map[string]string{"username": user, "password": pass})
			// Try UniFi OS (/api/auth/login) first, fallback to classic controller (/api/login).
			var loginOK bool
			for _, ep := range []struct {
				path string
				os   bool
			}{{"/api/auth/login", true}, {"/api/login", false}} {
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+ep.path, bytes.NewReader(loginBody))
				if err != nil {
					return nil, err
				}
				req.Header.Set("Content-Type", "application/json")
				resp, err := cli.Do(req)
				if err != nil {
					return nil, sanitizeProxyError(err)
				}
				_ = resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					isUniFiOS = ep.os
					loginOK = true
					break
				}
			}
			if !loginOK {
				return nil, errors.New("UniFi authentication failed")
			}
		}

		healthPaths := []string{
			fmt.Sprintf("/proxy/network/api/s/%s/stat/health", url.PathEscape(site)),
			fmt.Sprintf("/api/s/%s/stat/health", url.PathEscape(site)),
		}
		if !isUniFiOS && !useAPIKey {
			healthPaths[0], healthPaths[1] = healthPaths[1], healthPaths[0]
		}
		var body []byte
		var lastStatus int
		for _, hp := range healthPaths {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+hp, nil)
			if err != nil {
				return nil, err
			}
			req.Header.Set("Accept", "application/json")
			if useAPIKey {
				req.Header.Set("X-API-KEY", apiKey)
			}
			resp, err := cli.Do(req)
			if err != nil {
				return nil, sanitizeProxyError(err)
			}
			lastStatus = resp.StatusCode
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				body, _ = io.ReadAll(io.LimitReader(resp.Body, MaxUpstreamBodyBytes))
				_ = resp.Body.Close()
				break
			}
			_ = resp.Body.Close()
		}
		if len(body) == 0 {
			return nil, fmt.Errorf("UniFi HTTP %d", lastStatus)
		}
		var parsed struct {
			Data []struct {
				Subsystem  string `json:"subsystem"`
				Status     string `json:"status"`
				NumUser    int    `json:"num_user"`
				NumAdopted int    `json:"num_adopted"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, err
		}
		wanStatus := "unknown"
		clients := 0
		devices := 0
		for _, row := range parsed.Data {
			switch row.Subsystem {
			case "wan":
				if row.Status != "" {
					wanStatus = row.Status
				}
			case "wlan", "lan":
				clients += row.NumUser
				devices += row.NumAdopted
			}
		}
		return map[string]any{
			"metrics": []MetricItem{
				{Label: "WAN", Value: wanStatus},
				{Label: "Clients", Value: strconv.Itoa(clients)},
				{Label: "Devices", Value: strconv.Itoa(devices)},
			},
		}, nil
	})
}

// 8. OPNsense: gateway status (online/total + RTT) via GET /api/routes/gateway/status.
func (s *Service) evalOPNsense(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	ttl := parseDurationOr(w.Refresh, 30*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:opnsense", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "OPNsense")
		if err != nil {
			return nil, err
		}
		user, pass, err := resolveUserPass(w, secrets)
		if err != nil {
			return nil, err
		}
		if user == "" || pass == "" {
			if combined, cErr := resolveFirstCred(w, secrets); cErr == nil && strings.Contains(combined, ":") {
				parts := strings.SplitN(combined, ":", 2)
				user, pass = parts[0], parts[1]
			}
		}
		if user == "" || pass == "" {
			return nil, errors.New("OPNsense requires API key (username) and API secret (password)")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/routes/gateway/status", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		enc := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
		req.Header.Set("Authorization", "Basic "+enc)

		cli := httpClientForWidget(isInsecureTLS(w), false)
		resp, err := cli.Do(req)
		if err != nil {
			return nil, sanitizeProxyError(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("OPNsense HTTP %d", resp.StatusCode)
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, MaxUpstreamBodyBytes))
		var parsed struct {
			Items []struct {
				Name        string `json:"name"`
				Status      string `json:"status"`
				StatusTrans string `json:"status_translated"`
				Delay       string `json:"delay"`
				Loss        string `json:"loss"`
			} `json:"items"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, err
		}
		online := 0
		firstRTT := "-"
		firstLoss := "-"
		for _, gw := range parsed.Items {
			st := strings.ToLower(gw.Status + " " + gw.StatusTrans)
			if strings.Contains(st, "online") || strings.Contains(st, "none") {
				online++
			}
			if firstRTT == "-" && gw.Delay != "" && gw.Delay != "~" {
				firstRTT = gw.Delay
			}
			if firstLoss == "-" && gw.Loss != "" && gw.Loss != "~" {
				firstLoss = gw.Loss
			}
		}
		return map[string]any{
			"metrics": []MetricItem{
				{Label: "Gateways", Value: fmt.Sprintf("%d/%d", online, len(parsed.Items))},
				{Label: "RTT", Value: firstRTT},
				{Label: "Loss", Value: firstLoss},
			},
		}, nil
	})
}

// 9. wg-easy: active WireGuard peers and total RX/TX bytes via POST /api/session + GET /api/wireguard/client.
func (s *Service) evalWGEasy(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	ttl := parseDurationOr(w.Refresh, 30*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:wgeasy", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "wg-easy")
		if err != nil {
			return nil, err
		}
		pass, err := resolveFirstCred(w, secrets)
		if err != nil {
			return nil, err
		}
		cli := httpClientForWidget(isInsecureTLS(w), true)
		if pass != "" {
			payload, _ := json.Marshal(map[string]string{"password": pass})
			loginReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/session", bytes.NewReader(payload))
			if err != nil {
				return nil, err
			}
			loginReq.Header.Set("Content-Type", "application/json")
			loginResp, err := cli.Do(loginReq)
			if err != nil {
				return nil, sanitizeProxyError(err)
			}
			_ = loginResp.Body.Close()
			if loginResp.StatusCode < 200 || loginResp.StatusCode >= 300 {
				return nil, fmt.Errorf("wg-easy login HTTP %d", loginResp.StatusCode)
			}
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/wireguard/client", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		resp, err := cli.Do(req)
		if err != nil {
			return nil, sanitizeProxyError(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("wg-easy HTTP %d", resp.StatusCode)
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, MaxUpstreamBodyBytes))
		var clients []struct {
			Enabled           bool    `json:"enabled"`
			LatestHandshakeAt string  `json:"latestHandshakeAt"`
			TransferRx        float64 `json:"transferRx"`
			TransferTx        float64 `json:"transferTx"`
		}
		if err := json.Unmarshal(body, &clients); err != nil {
			return nil, err
		}
		active := 0
		var rxTotal, txTotal float64
		cutoff := time.Now().Add(-3 * time.Minute)
		for _, c := range clients {
			rxTotal += c.TransferRx
			txTotal += c.TransferTx
			if c.LatestHandshakeAt != "" {
				if ts, err := time.Parse(time.RFC3339, c.LatestHandshakeAt); err == nil && ts.After(cutoff) {
					active++
				}
			}
		}
		return map[string]any{
			"metrics": []MetricItem{
				{Label: "Active", Value: fmt.Sprintf("%d/%d", active, len(clients))},
				{Label: "RX", Value: formatBytesHuman(rxTotal)},
				{Label: "TX", Value: formatBytesHuman(txTotal)},
			},
		}, nil
	})
}
