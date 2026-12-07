package widgets

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"deck/internal/config"
)

// HAEntitySummary describes a Home Assistant entity for autocomplete pickers.
type HAEntitySummary struct {
	EntityID string `json:"entity_id"`
	Name     string `json:"name"`
	State    string `json:"state"`
	Domain   string `json:"domain"`
	Unit     string `json:"unit,omitempty"`
}

func haHTTPClient(ha *config.HomeAssistantConfig) (*http.Client, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if ha != nil && strings.TrimSpace(ha.CABundlePath) != "" {
		pemBytes, err := os.ReadFile(ha.CABundlePath)
		if err != nil {
			return nil, fmt.Errorf("read HA CA bundle: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		pool.AppendCertsFromPEM(pemBytes)
		tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{Timeout: 6 * time.Second, Transport: tr}, nil
}

func resolveHARequest(cfg *config.DeckConfig, w *config.WidgetConfig, secrets *config.Secrets) (string, string, *http.Client, error) {
	var ha *config.HomeAssistantConfig
	if cfg != nil && cfg.Integrations.HomeAssistant != nil {
		ha = cfg.Integrations.HomeAssistant
	}
	rawURL := ""
	rawTok := ""
	var resolvedGlobalURL string
	if ha != nil {
		rawURL = ha.URL
		rawTok = ha.Token
		resolvedGlobalURL, _ = config.InterpolateString(ha.URL, secrets, nil)
	}
	hasWidgetURLOverride := w != nil && strings.TrimSpace(w.URL) != ""
	hasWidgetTok := w != nil && strings.TrimSpace(w.Token) != ""
	if hasWidgetURLOverride {
		rawURL = w.URL
	}
	if hasWidgetTok {
		rawTok = w.Token
	}
	resolvedURL, m1 := config.InterpolateString(rawURL, secrets, nil)
	if hasWidgetURLOverride && !hasWidgetTok {
		if resolvedGlobalURL == "" || !sameOrigin(resolvedURL, resolvedGlobalURL) {
			return "", "", nil, errors.New("custom Home Assistant URL cannot reuse the global Home Assistant token")
		}
	}
	resolvedTok, m2 := config.InterpolateString(rawTok, secrets, nil)
	if len(m1)+len(m2) > 0 {
		return "", "", nil, fmt.Errorf("missing secret/env: %s", strings.Join(append(m1, m2...), ", "))
	}
	u, err := url.Parse(strings.TrimSpace(resolvedURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", "", nil, errors.New("Home Assistant URL is not configured")
	}
	if strings.TrimSpace(resolvedTok) == "" {
		return "", "", nil, errors.New("Home Assistant token is not configured")
	}
	cli, err := haHTTPClient(ha)
	if err != nil {
		return "", "", nil, err
	}
	return strings.TrimRight(u.String(), "/"), strings.TrimSpace(resolvedTok), cli, nil
}

// TestHomeAssistant verifies Home Assistant reachability & token via /api/config.
func (s *Service) TestHomeAssistant(ctx context.Context, ha *config.HomeAssistantConfig, secrets *config.Secrets) (map[string]any, error) {
	tmpCfg := &config.DeckConfig{Integrations: config.IntegrationsConfig{HomeAssistant: ha}}
	baseURL, tok, cli, err := resolveHARequest(tmpCfg, nil, secrets)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/config", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := cli.Do(req)
	if err != nil {
		return nil, sanitizeProxyError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, errors.New("Home Assistant rejected the access token (HTTP 401/403)")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Home Assistant returned HTTP %d", resp.StatusCode)
	}
	var out struct {
		LocationName string `json:"location_name"`
		Version      string `json:"version"`
		State        string `json:"state"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&out); err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":            true,
		"location_name": out.LocationName,
		"version":       out.Version,
		"state":         out.State,
	}, nil
}

// ListHomeAssistantEntities fetches /api/states and returns sorted compact entity summaries.
func (s *Service) ListHomeAssistantEntities(ctx context.Context, cfg *config.DeckConfig, secrets *config.Secrets) ([]HAEntitySummary, error) {
	baseURL, tok, cli, err := resolveHARequest(cfg, nil, secrets)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/states", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := cli.Do(req)
	if err != nil {
		return nil, sanitizeProxyError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Home Assistant returned HTTP %d", resp.StatusCode)
	}
	var raw []struct {
		EntityID   string         `json:"entity_id"`
		State      string         `json:"state"`
		Attributes map[string]any `json:"attributes"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4*1024*1024)).Decode(&raw); err != nil {
		return nil, err
	}
	out := make([]HAEntitySummary, 0, len(raw))
	for _, st := range raw {
		if len(out) >= 500 {
			break
		}
		fn, _ := st.Attributes["friendly_name"].(string)
		unit, _ := st.Attributes["unit_of_measurement"].(string)
		domain := ""
		if idx := strings.IndexByte(st.EntityID, '.'); idx > 0 {
			domain = st.EntityID[:idx]
		}
		out = append(out, HAEntitySummary{
			EntityID: st.EntityID,
			Name:     fn,
			State:    st.State,
			Domain:   domain,
			Unit:     unit,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].EntityID < out[j].EntityID })
	return out, nil
}

func (s *Service) fetchHomeAssistantState(ctx context.Context, cfg *config.DeckConfig, secrets *config.Secrets, w *config.WidgetConfig) (any, error) {
	entityID := optStr(w.Options, "entity_id", "")
	if entityID == "" {
		return nil, errors.New("entity_id is required")
	}
	baseURL, tok, cli, err := resolveHARequest(cfg, w, secrets)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/states/"+url.PathEscape(entityID), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := cli.Do(req)
	if err != nil {
		return nil, sanitizeProxyError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("entity %q not found in Home Assistant", entityID)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Home Assistant returned HTTP %d", resp.StatusCode)
	}
	var payload struct {
		EntityID    string         `json:"entity_id"`
		State       string         `json:"state"`
		Attributes  map[string]any `json:"attributes"`
		LastChanged string         `json:"last_changed"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&payload); err != nil {
		return nil, err
	}
	domain := ""
	if idx := strings.IndexByte(payload.EntityID, '.'); idx > 0 {
		domain = payload.EntityID[:idx]
	}
	fn, _ := payload.Attributes["friendly_name"].(string)
	unit, _ := payload.Attributes["unit_of_measurement"].(string)
	lowState := strings.ToLower(payload.State)
	active := lowState == "on" || lowState == "open" || lowState == "unlocked" || lowState == "home" || lowState == "playing" || lowState == "heating"
	tapAction := optStr(w.Options, "tap_action", "")

	res := map[string]any{
		"entity_id":     payload.EntityID,
		"domain":        domain,
		"state":         payload.State,
		"unit":          unit,
		"friendly_name": fn,
		"active":        active,
		"tap_action":    tapAction,
		"confirm":       w.Confirm,
		"confirm_text":  w.ConfirmText,
		"allow_viewers": w.AllowViewers,
		"last_changed":  payload.LastChanged,
	}
	if secAttr := optStr(w.Options, "secondary_attribute", ""); secAttr != "" && payload.Attributes != nil {
		if v, ok := payload.Attributes[secAttr]; ok {
			res["secondary_label"] = secAttr
			res["secondary_value"] = fmt.Sprint(v)
		}
	}
	return res, nil
}

// ActionParams carries optional per-action parameters for multi-control widgets like ha-room.
type ActionParams struct {
	EntityID string `json:"entity_id"`
}

// ExecuteWidgetAction triggers a server-side action for `home-assistant`, `ha-room`, or `action` (webhook/wol) widgets.
func (s *Service) ExecuteWidgetAction(ctx context.Context, cfg *config.DeckConfig, secrets *config.Secrets, boardSlug string, item *config.ItemConfig) (map[string]any, error) {
	return s.ExecuteWidgetActionTabWithParams(ctx, cfg, secrets, boardSlug, item, 0, ActionParams{})
}

// ExecuteWidgetActionTab triggers a server-side action, resolving child tab actions when item.Widget.Type == "tabs".
func (s *Service) ExecuteWidgetActionTab(ctx context.Context, cfg *config.DeckConfig, secrets *config.Secrets, boardSlug string, item *config.ItemConfig, tabIdx int) (map[string]any, error) {
	return s.ExecuteWidgetActionTabWithParams(ctx, cfg, secrets, boardSlug, item, tabIdx, ActionParams{})
}

// ExecuteWidgetActionTabWithParams triggers a server-side action with optional parameters, resolving child tab actions when item.Widget.Type == "tabs".
func (s *Service) ExecuteWidgetActionTabWithParams(ctx context.Context, cfg *config.DeckConfig, secrets *config.Secrets, boardSlug string, item *config.ItemConfig, tabIdx int, params ActionParams) (map[string]any, error) {
	if item == nil || item.Widget == nil {
		return nil, errors.New("widget has no action")
	}
	w := item.Widget
	if w.Type == "tabs" {
		if len(w.Tabs) == 0 {
			return nil, errors.New("tab stack has no widgets")
		}
		if tabIdx < 0 || tabIdx >= len(w.Tabs) {
			tabIdx = 0
		}
		childW := w.Tabs[tabIdx].Widget
		childItem := *item
		childItem.ID = fmt.Sprintf("%s_tab_%d", item.ID, tabIdx)
		childItem.Widget = &childW
		return s.ExecuteWidgetActionTabWithParams(ctx, cfg, secrets, boardSlug, &childItem, 0, params)
	}
	switch w.Type {
	case "home-assistant":
		return s.execHAAction(ctx, cfg, secrets, boardSlug, item)
	case "ha-room":
		return s.execHARoomAction(ctx, cfg, secrets, boardSlug, item, params.EntityID)
	case "action":
		return s.execActionTile(ctx, secrets, w)
	default:
		return nil, fmt.Errorf("widget type %q has no executable action", w.Type)
	}
}

func (s *Service) execHAAction(ctx context.Context, cfg *config.DeckConfig, secrets *config.Secrets, boardSlug string, item *config.ItemConfig) (map[string]any, error) {
	w := item.Widget
	entityID := optStr(w.Options, "entity_id", "")
	if entityID == "" {
		return nil, errors.New("entity_id is required")
	}
	actionSpec := optStr(w.Options, "tap_action", "toggle")
	if actionSpec == "" || actionSpec == "none" {
		return nil, errors.New("tap_action is disabled for this entity")
	}
	domain := ""
	if idx := strings.IndexByte(entityID, '.'); idx > 0 {
		domain = entityID[:idx]
	}
	serviceDomain := domain
	serviceName := actionSpec
	if parts := strings.SplitN(actionSpec, ".", 2); len(parts) == 2 {
		serviceDomain = parts[0]
		serviceName = parts[1]
	}
	if serviceDomain == "" || serviceName == "" {
		return nil, errors.New("invalid Home Assistant service target")
	}

	baseURL, tok, cli, err := resolveHARequest(cfg, w, secrets)
	if err != nil {
		return nil, err
	}
	bodyBytes, _ := json.Marshal(map[string]any{"entity_id": entityID})
	endpoint := fmt.Sprintf("%s/api/services/%s/%s", baseURL, url.PathEscape(serviceDomain), url.PathEscape(serviceName))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := cli.Do(req)
	if err != nil {
		return nil, sanitizeProxyError(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Home Assistant service returned HTTP %d", resp.StatusCode)
	}

	// Fetch refreshed state immediately (also updates cached snapshot).
	refreshed := s.EvaluateWidget(ctx, cfg, secrets, &config.BoardSpec{Slug: boardSlug}, item, true)
	return map[string]any{
		"ok":     true,
		"action": serviceDomain + "." + serviceName,
		"data":   refreshed.Data,
	}, nil
}

func (s *Service) execActionTile(ctx context.Context, secrets *config.Secrets, w *config.WidgetConfig) (map[string]any, error) {
	mode := strings.ToLower(optStr(w.Options, "mode", "webhook"))
	if mode == "wol" {
		mac := optStr(w.Options, "mac", "")
		pkt, err := BuildWoLMagicPacket(mac)
		if err != nil {
			return nil, err
		}
		broadcast := optStr(w.Options, "broadcast", "255.255.255.255")
		portStr := optStr(w.Options, "port", "9")
		if pFloat, ok := w.Options["port"].(float64); ok && pFloat > 0 {
			portStr = strconv.Itoa(int(pFloat))
		} else if pInt, ok := w.Options["port"].(int); ok && pInt > 0 {
			portStr = strconv.Itoa(pInt)
		}
		portNum, err := strconv.Atoi(portStr)
		if err != nil || portNum <= 0 || portNum > 65535 {
			portNum = 9
		}
		addr := net.JoinHostPort(broadcast, strconv.Itoa(portNum))
		conn, err := net.DialTimeout("udp4", addr, 3*time.Second)
		if err != nil {
			return nil, fmt.Errorf("WoL send failed: %w", err)
		}
		defer conn.Close()
		if _, err := conn.Write(pkt); err != nil {
			return nil, fmt.Errorf("WoL write failed: %w", err)
		}
		return map[string]any{
			"ok":        true,
			"mode":      "wol",
			"mac":       mac,
			"broadcast": broadcast,
			"port":      portNum,
			"message":   fmt.Sprintf("Magic packet sent to %s", mac),
		}, nil
	}

	rawURL, missing := config.InterpolateString(w.URL, secrets, nil)
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing secret/env: %s", strings.Join(missing, ", "))
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("valid http(s) webhook URL is required")
	}
	method := strings.ToUpper(strings.TrimSpace(w.Method))
	if method == "" {
		method = strings.ToUpper(optStr(w.Options, "method", "POST"))
	}
	if method != http.MethodGet && method != http.MethodPost && method != http.MethodPut {
		return nil, errors.New("webhook method must be GET, POST, or PUT")
	}
	var bodyReader io.Reader
	if bodyStr := optStr(w.Options, "body", ""); bodyStr != "" && method != http.MethodGet {
		resolvedBody, _ := config.InterpolateString(bodyStr, secrets, nil)
		bodyReader = strings.NewReader(resolvedBody)
	}
	tCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(tCtx, method, u.String(), bodyReader)
	if err != nil {
		return nil, err
	}
	if bodyReader != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if err := applyWidgetAuth(req, "bearer", w, secrets); err != nil {
		return nil, err
	}
	start := time.Now()
	resp, err := s.cache.client.Do(req)
	if err != nil {
		return nil, sanitizeProxyError(err)
	}
	_ = resp.Body.Close()
	ms := time.Since(start).Milliseconds()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return map[string]any{
		"ok":         true,
		"mode":       "webhook",
		"status":     resp.StatusCode,
		"latency_ms": ms,
		"message":    fmt.Sprintf("HTTP %d (%d ms)", resp.StatusCode, ms),
	}, nil
}

// BuildWoLMagicPacket constructs a 102-byte IEEE 802.3 Wake-on-LAN magic packet.
func BuildWoLMagicPacket(macStr string) ([]byte, error) {
	cleaned := strings.ReplaceAll(strings.TrimSpace(macStr), "-", ":")
	hw, err := net.ParseMAC(cleaned)
	if err != nil || len(hw) != 6 {
		return nil, errors.New("valid 6-byte MAC address is required (e.g. AA:BB:CC:DD:EE:FF)")
	}
	pkt := make([]byte, 6+16*6)
	for i := 0; i < 6; i++ {
		pkt[i] = 0xFF
	}
	for i := 0; i < 16; i++ {
		copy(pkt[6+i*6:], hw)
	}
	return pkt, nil
}

// ProbeWoLHost checks whether a Wake-on-LAN target host is awake using unprivileged
// HTTP HEAD/GET (for URLs) or fast concurrent TCP dials (works inside non-root Docker containers).
func (s *Service) ProbeWoLHost(ctx context.Context, rawHost string, explicitPort int) map[string]any {
	target := strings.TrimSpace(rawHost)
	if target == "" {
		return nil
	}
	start := time.Now()
	if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
		pCtx, cancel := context.WithTimeout(ctx, 1800*time.Millisecond)
		defer cancel()
		req, err := http.NewRequestWithContext(pCtx, http.MethodHead, target, nil)
		if err == nil {
			resp, err := s.cache.client.Do(req)
			if err != nil {
				reqGet, _ := http.NewRequestWithContext(pCtx, http.MethodGet, target, nil)
				resp, err = s.cache.client.Do(reqGet)
			}
			if err == nil {
				_ = resp.Body.Close()
				return map[string]any{
					"online":     resp.StatusCode < 500,
					"latency_ms": time.Since(start).Milliseconds(),
					"probe":      "http",
				}
			}
		}
		return map[string]any{"online": false, "latency_ms": 0, "probe": "http"}
	}

	host := target
	port := explicitPort
	if h, p, err := net.SplitHostPort(target); err == nil {
		host = h
		if pn, err := strconv.Atoi(p); err == nil && pn > 0 {
			port = pn
		}
	}

	dialPort := func(p int, timeout time.Duration) bool {
		d := net.Dialer{Timeout: timeout}
		conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(p)))
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}

	if port > 0 && port <= 65535 {
		up := dialPort(port, 1500*time.Millisecond)
		ms := time.Since(start).Milliseconds()
		if !up {
			ms = 0
		}
		return map[string]any{"online": up, "latency_ms": ms, "probe": fmt.Sprintf("tcp/%d", port)}
	}

	// Probe common LAN ports concurrently for bare hostnames/IPs.
	ports := []int{22, 80, 443, 445, 3389, 8080}
	pCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	ch := make(chan int, len(ports))
	for _, p := range ports {
		go func(pn int) {
			d := net.Dialer{Timeout: 1100 * time.Millisecond}
			if conn, err := d.DialContext(pCtx, "tcp", net.JoinHostPort(host, strconv.Itoa(pn))); err == nil {
				_ = conn.Close()
				ch <- pn
				return
			}
			ch <- 0
		}(p)
	}
	for range ports {
		if matched := <-ch; matched > 0 {
			return map[string]any{
				"online":     true,
				"latency_ms": time.Since(start).Milliseconds(),
				"probe":      fmt.Sprintf("tcp/%d", matched),
			}
		}
	}
	return map[string]any{"online": false, "latency_ms": 0, "probe": "tcp"}
}
