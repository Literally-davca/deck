package widgets

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"deck/internal/config"
)

func (s *Service) evalProxmox(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	ttl := parseDurationOr(w.Refresh, 20*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:proxmox", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		rawURL, m1 := config.InterpolateString(w.URL, secrets, nil)
		tok, m2 := config.InterpolateString(w.Token, secrets, nil)
		if tok == "" {
			tok, m1 = config.InterpolateString(w.APIKey, secrets, nil)
			m2 = append(m2, m1...)
			m1 = nil
		}
		if len(m1)+len(m2) > 0 {
			return nil, fmt.Errorf("missing secret/env: %s", strings.Join(append(m1, m2...), ", "))
		}
		u, err := url.Parse(strings.TrimSpace(rawURL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, errors.New("valid Proxmox URL is required")
		}
		target := strings.TrimRight(u.String(), "/") + "/api2/json/cluster/resources"
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		if strings.TrimSpace(tok) != "" {
			val := strings.TrimSpace(tok)
			if strings.HasPrefix(strings.ToUpper(val), "PVEAPITOKEN=") {
				val = "PVEAPIToken=" + val[len("PVEAPITOKEN="):]
			} else {
				val = "PVEAPIToken=" + val
			}
			req.Header.Set("Authorization", val)
		}

		cli := s.cache.client
		if insec, ok := w.Options["insecure_tls"].(bool); ok && insec {
			tr := http.DefaultTransport.(*http.Transport).Clone()
			tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // user opt-in for self-signed Proxmox node
			cli = &http.Client{Timeout: 6 * time.Second, Transport: tr}
		}
		resp, err := cli.Do(req)
		if err != nil {
			return nil, sanitizeProxyError(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("Proxmox HTTP %d", resp.StatusCode)
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, MaxUpstreamBodyBytes))
		var parsed struct {
			Data []struct {
				Type   string  `json:"type"`
				Status string  `json:"status"`
				CPU    float64 `json:"cpu"`
				Mem    float64 `json:"mem"`
				MaxMem float64 `json:"maxmem"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, err
		}
		nodes, nodesUp, vms, vmsUp, lxcs, lxcsUp := 0, 0, 0, 0, 0, 0
		var cpuSum, memUsed, memMax float64
		for _, r := range parsed.Data {
			switch r.Type {
			case "node":
				nodes++
				if r.Status == "online" {
					nodesUp++
				}
				cpuSum += r.CPU
				memUsed += r.Mem
				memMax += r.MaxMem
			case "qemu":
				vms++
				if r.Status == "running" {
					vmsUp++
				}
			case "lxc":
				lxcs++
				if r.Status == "running" {
					lxcsUp++
				}
			}
		}
		cpuPct := 0.0
		if nodes > 0 {
			cpuPct = (cpuSum / float64(nodes)) * 100
		}
		ramPct := 0.0
		if memMax > 0 {
			ramPct = (memUsed / memMax) * 100
		}
		return map[string]any{
			"metrics": []MetricItem{
				{Label: "Nodes", Value: fmt.Sprintf("%d/%d", nodesUp, nodes)},
				{Label: "VMs", Value: fmt.Sprintf("%d/%d", vmsUp, vms)},
				{Label: "LXC", Value: fmt.Sprintf("%d/%d", lxcsUp, lxcs)},
				{Label: "CPU", Value: fmt.Sprintf("%.0f", cpuPct), Unit: "%"},
				{Label: "RAM", Value: fmt.Sprintf("%.0f", ramPct), Unit: "%"},
			},
		}, nil
	})
}

func (s *Service) evalTailscale(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	ttl := parseDurationOr(w.Refresh, 60*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:tailscale", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		tok, missing := config.InterpolateString(w.Token, secrets, nil)
		if tok == "" && w.APIKey != "" {
			tok, missing = config.InterpolateString(w.APIKey, secrets, nil)
		}
		if len(missing) > 0 {
			return nil, fmt.Errorf("missing secret/env: %s", strings.Join(missing, ", "))
		}
		if strings.TrimSpace(tok) == "" {
			return nil, errors.New("Tailscale API token is required")
		}
		tailnet := optStr(w.Options, "tailnet", "-")
		base := "https://api.tailscale.com"
		if strings.TrimSpace(w.URL) != "" {
			base = strings.TrimRight(strings.TrimSpace(w.URL), "/")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v2/tailnet/"+url.PathEscape(tailnet)+"/devices", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(tok))
		req.Header.Set("Accept", "application/json")
		body, _, status, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
		if err != nil {
			return nil, sanitizeProxyError(err)
		}
		if status < 200 || status >= 300 {
			return nil, fmt.Errorf("Tailscale API HTTP %d", status)
		}
		var parsed struct {
			Devices []struct {
				Hostname           string   `json:"hostname"`
				Name               string   `json:"name"`
				Addresses          []string `json:"addresses"`
				LastSeen           string   `json:"lastSeen"`
				ConnectedToControl *bool    `json:"connectedToControl"`
			} `json:"devices"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, err
		}
		type devRow struct {
			Name   string `json:"name"`
			IP     string `json:"ip"`
			Online bool   `json:"online"`
		}
		now := time.Now()
		online := 0
		rows := make([]devRow, 0, len(parsed.Devices))
		for _, d := range parsed.Devices {
			var isUp bool
			if d.ConnectedToControl != nil {
				isUp = *d.ConnectedToControl
			} else {
				t, _ := time.Parse(time.RFC3339, d.LastSeen)
				isUp = !t.IsZero() && now.Sub(t) <= 5*time.Minute
			}
			if isUp {
				online++
			}
			nm := d.Hostname
			if nm == "" {
				nm = strings.Split(d.Name, ".")[0]
			}
			ip := ""
			if len(d.Addresses) > 0 {
				ip = d.Addresses[0]
			}
			rows = append(rows, devRow{Name: nm, IP: ip, Online: isUp})
		}
		return map[string]any{
			"online":  online,
			"total":   len(rows),
			"devices": rows,
			"metrics": []MetricItem{
				{Label: "Online", Value: fmt.Sprintf("%d/%d", online, len(rows))},
			},
		}, nil
	})
}

func (s *Service) evalSpeedtestTracker(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	ttl := parseDurationOr(w.Refresh, 2*time.Minute)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:speedtest", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		rawURL, _ := config.InterpolateString(w.URL, secrets, nil)
		u, err := url.Parse(strings.TrimSpace(rawURL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, errors.New("valid Speedtest Tracker URL is required")
		}
		target := strings.TrimRight(u.String(), "/") + "/api/v1/results/latest"
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		if err := applyWidgetAuth(req, "bearer", w, secrets); err != nil {
			return nil, err
		}
		body, _, status, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
		if err != nil {
			return nil, sanitizeProxyError(err)
		}
		if status < 200 || status >= 300 {
			return nil, fmt.Errorf("Speedtest Tracker HTTP %d", status)
		}
		var parsed struct {
			Data struct {
				Download float64 `json:"download"`
				Upload   float64 `json:"upload"`
				Ping     float64 `json:"ping"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, err
		}
		// Speedtest Tracker v1 reports download/upload in bytes/s or Mbps depending on version; format cleanly.
		dl := parsed.Data.Download
		ul := parsed.Data.Upload
		if dl > 10000 {
			dl = (dl * 8) / 1_000_000
		}
		if ul > 10000 {
			ul = (ul * 8) / 1_000_000
		}
		return map[string]any{
			"metrics": []MetricItem{
				{Label: "Download", Value: fmt.Sprintf("%.1f", dl), Unit: " Mbps"},
				{Label: "Upload", Value: fmt.Sprintf("%.1f", ul), Unit: " Mbps"},
				{Label: "Ping", Value: fmt.Sprintf("%.0f", parsed.Data.Ping), Unit: " ms"},
			},
		}, nil
	})
}

// EvaluateWidgetTab evaluates the requested tab index inside a stacked `type: tabs` widget card.
func (s *Service) EvaluateWidgetTab(ctx context.Context, cfg *config.DeckConfig, secrets *config.Secrets, board *config.BoardSpec, item *config.ItemConfig, tabIdx int, force bool) CacheResult {
	if item == nil || item.Widget == nil || len(item.Widget.Tabs) == 0 {
		return CacheResult{Error: "tabs widget has no configured tabs"}
	}
	if tabIdx < 0 || tabIdx >= len(item.Widget.Tabs) {
		tabIdx = 0
	}
	tabsMeta := make([]map[string]string, len(item.Widget.Tabs))
	for i, t := range item.Widget.Tabs {
		lbl := strings.TrimSpace(t.Label)
		if lbl == "" {
			lbl = t.Widget.Type
		}
		tabsMeta[i] = map[string]string{"label": lbl, "type": t.Widget.Type}
	}
	chosen := item.Widget.Tabs[tabIdx]
	wc := chosen.Widget
	subItem := &config.ItemConfig{
		ID:     fmt.Sprintf("%s_tab_%d", item.ID, tabIdx),
		Name:   chosen.Label,
		Href:   item.Href,
		Ping:   item.Ping,
		Widget: &wc,
	}
	res := s.EvaluateWidget(ctx, cfg, secrets, board, subItem, force)
	return CacheResult{
		Data: map[string]any{
			"active_tab": tabIdx,
			"tabs":       tabsMeta,
			"tab_type":   wc.Type,
			"tab_data":   res.Data,
			"tab_error":  res.Error,
		},
		FetchedAt: res.FetchedAt,
		Stale:     res.Stale,
	}
}
