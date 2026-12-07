package widgets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"deck/internal/config"
)

const (
	syncthingMaxFolders = 12
	syncthingMaxWorkers = 4
)

func infraFetchJSON(ctx context.Context, s *Service, insecureTLS bool, req *http.Request) ([]byte, int, error) {
	if !insecureTLS {
		body, _, status, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
		if err != nil {
			return nil, status, sanitizeProxyError(err)
		}
		return body, status, nil
	}
	cli := httpClientForWidget(true, false)
	resp, err := cli.Do(req.WithContext(ctx))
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

func infraResolveToken(w *config.WidgetConfig, secrets *config.Secrets, preferTokenFirst bool) (string, error) {
	if w == nil {
		return "", nil
	}
	order := []string{w.APIKey, w.Token}
	if preferTokenFirst {
		order = []string{w.Token, w.APIKey}
	}
	var missing []string
	for _, raw := range order {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		val, m := config.InterpolateString(raw, secrets, nil)
		missing = append(missing, m...)
		if len(m) == 0 && strings.TrimSpace(val) != "" {
			return strings.TrimSpace(val), nil
		}
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("missing secret/env: %s", strings.Join(missing, ", "))
	}
	return "", nil
}

func infraRound1(v float64) float64 {
	return math.Round(v*10) / 10
}

func infraRound2(v float64) float64 {
	return math.Round(v*100) / 100
}

func infraCleanText(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
}

// --- TrueNAS (/api/v2.0/pool, /api/v2.0/alert/list) ---

type truenasPoolRow struct {
	Name       string  `json:"name"`
	Status     string  `json:"status"`
	Healthy    bool    `json:"healthy"`
	UsedBytes  float64 `json:"used_bytes"`
	TotalBytes float64 `json:"total_bytes"`
	Used       string  `json:"used"`
	Total      string  `json:"total"`
	UsagePct   float64 `json:"usage_pct"`
}

type truenasAlertRow struct {
	Level   string `json:"level"`
	Message string `json:"message"`
}

func (s *Service) evalTrueNAS(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	if w == nil {
		return CacheResult{Error: "widget configuration is required"}
	}
	ttl := parseDurationOr(w.Refresh, 60*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:truenas", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "TrueNAS")
		if err != nil {
			return nil, err
		}
		tok, err := infraResolveToken(w, secrets, false)
		if err != nil {
			return nil, err
		}
		if tok == "" {
			return nil, errors.New("TrueNAS API key is required")
		}
		insecureTLS := optBool(w.Options, "insecure_tls", false)
		maxItems := optIntClamped(w.Options, "max_items", 5, 0, 30)

		poolReq, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v2.0/pool", nil)
		if err != nil {
			return nil, err
		}
		poolReq.Header.Set("Authorization", "Bearer "+tok)
		poolReq.Header.Set("Accept", "application/json")

		poolBody, poolStatus, err := infraFetchJSON(ctx, s, insecureTLS, poolReq)
		if err != nil {
			return nil, err
		}
		if poolStatus == http.StatusNotFound || poolStatus == http.StatusGone {
			return nil, fmt.Errorf("TrueNAS API /api/v2.0 endpoint unavailable (HTTP %d)", poolStatus)
		}
		if poolStatus < 200 || poolStatus >= 300 {
			return nil, fmt.Errorf("TrueNAS HTTP %d", poolStatus)
		}

		alertReq, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v2.0/alert/list", nil)
		if err != nil {
			return nil, err
		}
		alertReq.Header.Set("Authorization", "Bearer "+tok)
		alertReq.Header.Set("Accept", "application/json")

		alertBody, alertStatus, err := infraFetchJSON(ctx, s, insecureTLS, alertReq)
		if err != nil {
			return nil, err
		}
		if alertStatus == http.StatusNotFound || alertStatus == http.StatusGone {
			return nil, fmt.Errorf("TrueNAS API /api/v2.0 endpoint unavailable (HTTP %d)", alertStatus)
		}
		if alertStatus < 200 || alertStatus >= 300 {
			return nil, fmt.Errorf("TrueNAS HTTP %d", alertStatus)
		}

		var rawPools []struct {
			Name      string  `json:"name"`
			Status    string  `json:"status"`
			Healthy   *bool   `json:"healthy"`
			Size      float64 `json:"size"`
			Allocated float64 `json:"allocated"`
			Used      float64 `json:"used"`
			Free      float64 `json:"free"`
		}
		if err := json.Unmarshal(poolBody, &rawPools); err != nil {
			return nil, fmt.Errorf("invalid TrueNAS pool JSON: %w", err)
		}

		var rawAlerts []struct {
			Level     string `json:"level"`
			Formatted string `json:"formatted"`
			Text      string `json:"text"`
			Klass     string `json:"klass"`
			Dismissed bool   `json:"dismissed"`
		}
		if err := json.Unmarshal(alertBody, &rawAlerts); err != nil {
			return nil, fmt.Errorf("invalid TrueNAS alert JSON: %w", err)
		}

		pools := make([]truenasPoolRow, 0, len(rawPools))
		healthyPools := 0
		unhealthyPools := 0
		for _, p := range rawPools {
			status := strings.ToUpper(strings.TrimSpace(p.Status))
			if status == "" {
				if p.Healthy != nil && !*p.Healthy {
					status = "DEGRADED"
				} else {
					status = "ONLINE"
				}
			}
			isHealthy := status == "ONLINE"
			if p.Healthy != nil && !*p.Healthy {
				isHealthy = false
			}
			if isHealthy {
				healthyPools++
			} else {
				unhealthyPools++
			}

			total := p.Size
			if total < 0 {
				total = 0
			}
			used := p.Allocated
			if used <= 0 && p.Used > 0 {
				used = p.Used
			}
			if used <= 0 && total > 0 && p.Free > 0 && p.Free <= total {
				used = total - p.Free
			}
			if used < 0 {
				used = 0
			}
			usagePct := 0.0
			if total > 0 {
				usagePct = infraRound1((used / total) * 100)
			}

			name := strings.TrimSpace(p.Name)
			if name == "" {
				name = "pool"
			}
			pools = append(pools, truenasPoolRow{
				Name:       name,
				Status:     status,
				Healthy:    isHealthy,
				UsedBytes:  used,
				TotalBytes: total,
				Used:       formatBytesHuman(used),
				Total:      formatBytesHuman(total),
				UsagePct:   usagePct,
			})
		}

		sort.Slice(pools, func(i, j int) bool {
			if pools[i].Healthy != pools[j].Healthy {
				return !pools[i].Healthy
			}
			if pools[i].UsagePct != pools[j].UsagePct {
				return pools[i].UsagePct > pools[j].UsagePct
			}
			return strings.ToLower(pools[i].Name) < strings.ToLower(pools[j].Name)
		})

		alerts := make([]truenasAlertRow, 0)
		criticalAlerts := 0
		warningAlerts := 0
		for _, a := range rawAlerts {
			if a.Dismissed {
				continue
			}
			lvl := strings.ToUpper(strings.TrimSpace(a.Level))
			if lvl == "" {
				lvl = "INFO"
			}
			switch lvl {
			case "CRITICAL", "ALERT", "EMERGENCY", "ERROR":
				criticalAlerts++
			case "WARNING":
				warningAlerts++
			}
			msg := infraCleanText(a.Formatted)
			if msg == "" {
				msg = infraCleanText(a.Text)
			}
			if msg == "" {
				msg = infraCleanText(a.Klass)
			}
			if msg == "" {
				msg = "Active alert"
			}
			alerts = append(alerts, truenasAlertRow{
				Level:   lvl,
				Message: msg,
			})
		}

		sort.SliceStable(alerts, func(i, j int) bool {
			return truenasAlertRank(alerts[i].Level) < truenasAlertRank(alerts[j].Level)
		})

		totalPools := len(pools)
		activeAlerts := len(alerts)

		poolsOut := pools
		if maxItems < len(poolsOut) {
			poolsOut = poolsOut[:maxItems]
		}
		alertsOut := alerts
		if maxItems < len(alertsOut) {
			alertsOut = alertsOut[:maxItems]
		}

		return map[string]any{
			"pools":           poolsOut,
			"pools_total":     totalPools,
			"pools_healthy":   healthyPools,
			"unhealthy_pools": unhealthyPools,
			"alerts":          alertsOut,
			"active_alerts":   activeAlerts,
			"critical_alerts": criticalAlerts,
			"warning_alerts":  warningAlerts,
			"metrics": []MetricItem{
				{Label: "Pools", Value: fmt.Sprintf("%d/%d", healthyPools, totalPools)},
				{Label: "Alerts", Value: strconv.Itoa(activeAlerts)},
			},
		}, nil
	})
}

func truenasAlertRank(level string) int {
	switch strings.ToUpper(level) {
	case "EMERGENCY":
		return 0
	case "ALERT":
		return 1
	case "CRITICAL":
		return 2
	case "ERROR":
		return 3
	case "WARNING":
		return 4
	default:
		return 5
	}
}

// --- Proxmox Backup Server (/api2/json/status/datastore-usage, /api2/json/nodes/localhost/tasks) ---

type pbsDatastoreRow struct {
	Name       string  `json:"name"`
	UsedBytes  float64 `json:"used_bytes"`
	TotalBytes float64 `json:"total_bytes"`
	AvailBytes float64 `json:"avail_bytes"`
	Used       string  `json:"used"`
	Total      string  `json:"total"`
	UsagePct   float64 `json:"usage_pct"`
	DedupRatio float64 `json:"dedup_ratio,omitempty"`
}

type pbsTaskRow struct {
	Type   string `json:"type"`
	ID     string `json:"id"`
	Status string `json:"status"`
	Time   int64  `json:"time,omitempty"`
}

func pbsFormatAuthHeader(tok string) string {
	val := strings.TrimSpace(tok)
	if strings.HasPrefix(strings.ToUpper(val), "PBSAPITOKEN=") {
		return "PBSAPIToken=" + val[len("PBSAPITOKEN="):]
	}
	return "PBSAPIToken=" + val
}

func (s *Service) evalPBS(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	if w == nil {
		return CacheResult{Error: "widget configuration is required"}
	}
	ttl := parseDurationOr(w.Refresh, 60*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:pbs", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "Proxmox Backup Server")
		if err != nil {
			return nil, err
		}
		tok, err := infraResolveToken(w, secrets, true)
		if err != nil {
			return nil, err
		}
		if tok == "" {
			return nil, errors.New("Proxmox Backup Server API token is required")
		}
		authHeader := pbsFormatAuthHeader(tok)
		insecureTLS := optBool(w.Options, "insecure_tls", false)
		maxItems := optIntClamped(w.Options, "max_items", 4, 0, 30)

		dsReq, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api2/json/status/datastore-usage", nil)
		if err != nil {
			return nil, err
		}
		dsReq.Header.Set("Authorization", authHeader)
		dsReq.Header.Set("Accept", "application/json")

		dsBody, dsStatus, err := infraFetchJSON(ctx, s, insecureTLS, dsReq)
		if err != nil {
			return nil, err
		}
		if dsStatus < 200 || dsStatus >= 300 {
			return nil, fmt.Errorf("PBS HTTP %d", dsStatus)
		}

		var parsedDS struct {
			Data []struct {
				Store    string  `json:"store"`
				Name     string  `json:"name"`
				Total    float64 `json:"total"`
				Used     float64 `json:"used"`
				Avail    float64 `json:"avail"`
				GCStatus *struct {
					DiskBytes          float64 `json:"disk-bytes"`
					IndexDataBytes     float64 `json:"index-data-bytes"`
					DeduplicationRatio float64 `json:"deduplication-factor"`
				} `json:"gc-status"`
			} `json:"data"`
		}
		if err := json.Unmarshal(dsBody, &parsedDS); err != nil {
			return nil, fmt.Errorf("invalid PBS datastore JSON: %w", err)
		}

		stores := make([]pbsDatastoreRow, 0, len(parsedDS.Data))
		var totalUsed, totalSize, totalDiskBytes, totalIndexBytes float64
		var fallbackDedupSum float64
		var fallbackDedupCount int
		maxUsagePct := 0.0

		for _, ds := range parsedDS.Data {
			name := strings.TrimSpace(ds.Store)
			if name == "" {
				name = strings.TrimSpace(ds.Name)
			}
			if name == "" {
				name = "datastore"
			}
			total := ds.Total
			if total < 0 {
				total = 0
			}
			used := ds.Used
			if used < 0 {
				used = 0
			}
			avail := ds.Avail
			if avail < 0 {
				avail = 0
			}
			usagePct := 0.0
			if total > 0 {
				usagePct = infraRound1((used / total) * 100)
			}
			if usagePct > maxUsagePct {
				maxUsagePct = usagePct
			}
			totalUsed += used
			totalSize += total

			dedup := 0.0
			if ds.GCStatus != nil {
				if ds.GCStatus.DeduplicationRatio > 0 {
					dedup = infraRound2(ds.GCStatus.DeduplicationRatio)
					fallbackDedupSum += ds.GCStatus.DeduplicationRatio
					fallbackDedupCount++
				} else if ds.GCStatus.DiskBytes > 0 && ds.GCStatus.IndexDataBytes > 0 {
					dedup = infraRound2(ds.GCStatus.IndexDataBytes / ds.GCStatus.DiskBytes)
					totalDiskBytes += ds.GCStatus.DiskBytes
					totalIndexBytes += ds.GCStatus.IndexDataBytes
				} else if used > 0 && ds.GCStatus.IndexDataBytes > 0 {
					dedup = infraRound2(ds.GCStatus.IndexDataBytes / used)
					totalDiskBytes += used
					totalIndexBytes += ds.GCStatus.IndexDataBytes
				}
			}

			stores = append(stores, pbsDatastoreRow{
				Name:       name,
				UsedBytes:  used,
				TotalBytes: total,
				AvailBytes: avail,
				Used:       formatBytesHuman(used),
				Total:      formatBytesHuman(total),
				UsagePct:   usagePct,
				DedupRatio: dedup,
			})
		}

		sort.Slice(stores, func(i, j int) bool {
			if stores[i].UsagePct != stores[j].UsagePct {
				return stores[i].UsagePct > stores[j].UsagePct
			}
			return strings.ToLower(stores[i].Name) < strings.ToLower(stores[j].Name)
		})

		overallUsagePct := 0.0
		if totalSize > 0 {
			overallUsagePct = infraRound1((totalUsed / totalSize) * 100)
		}

		overallDedup := 0.0
		hasDedup := false
		if totalDiskBytes > 0 && totalIndexBytes > 0 {
			overallDedup = infraRound2(totalIndexBytes / totalDiskBytes)
			hasDedup = true
		} else if fallbackDedupCount > 0 {
			overallDedup = infraRound2(fallbackDedupSum / float64(fallbackDedupCount))
			hasDedup = true
		}

		// Query failed tasks; gracefully omit on 403.
		taskReq, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api2/json/nodes/localhost/tasks?limit=15&errors=1", nil)
		if err != nil {
			return nil, err
		}
		taskReq.Header.Set("Authorization", authHeader)
		taskReq.Header.Set("Accept", "application/json")

		taskBody, taskStatus, err := infraFetchJSON(ctx, s, insecureTLS, taskReq)
		if err != nil {
			return nil, err
		}

		tasksRestricted := false
		var failedTasks []pbsTaskRow
		if taskStatus == http.StatusForbidden {
			tasksRestricted = true
		} else if taskStatus < 200 || taskStatus >= 300 {
			return nil, fmt.Errorf("PBS tasks HTTP %d", taskStatus)
		} else {
			var parsedTasks struct {
				Data []struct {
					WorkerType string `json:"worker_type"`
					WorkerID   string `json:"worker_id"`
					Status     string `json:"status"`
					StartTime  int64  `json:"starttime"`
					EndTime    int64  `json:"endtime"`
				} `json:"data"`
			}
			if err := json.Unmarshal(taskBody, &parsedTasks); err != nil {
				return nil, fmt.Errorf("invalid PBS tasks JSON: %w", err)
			}
			cutoff := time.Now().Add(-24 * time.Hour).Unix()
			failedTasks = make([]pbsTaskRow, 0)
			for _, tk := range parsedTasks.Data {
				st := infraCleanText(tk.Status)
				if st == "" || strings.EqualFold(st, "OK") {
					continue
				}
				ts := tk.EndTime
				if ts <= 0 {
					ts = tk.StartTime
				}
				if ts > 0 && ts < cutoff {
					continue
				}
				failedTasks = append(failedTasks, pbsTaskRow{
					Type:   strings.TrimSpace(tk.WorkerType),
					ID:     strings.TrimSpace(tk.WorkerID),
					Status: st,
					Time:   ts,
				})
			}
		}

		storesOut := stores
		if maxItems < len(storesOut) {
			storesOut = storesOut[:maxItems]
		}

		metrics := []MetricItem{
			{Label: "Datastores", Value: strconv.Itoa(len(stores))},
			{Label: "Used", Value: fmt.Sprintf("%.1f", overallUsagePct), Unit: "%"},
		}
		if !tasksRestricted {
			metrics = append(metrics, MetricItem{Label: "Failed 24h", Value: strconv.Itoa(len(failedTasks))})
		}
		if hasDedup {
			metrics = append(metrics, MetricItem{Label: "Dedup", Value: fmt.Sprintf("%.2f", overallDedup), Unit: "x"})
		}

		out := map[string]any{
			"datastores":       storesOut,
			"datastores_total": len(stores),
			"used_pct":         overallUsagePct,
			"max_usage_pct":    maxUsagePct,
			"metrics":          metrics,
		}
		if hasDedup {
			out["dedup_ratio"] = overallDedup
		}
		if tasksRestricted {
			out["tasks_restricted"] = true
		} else {
			failedOut := failedTasks
			if maxItems < len(failedOut) {
				failedOut = failedOut[:maxItems]
			}
			out["failed_tasks_24h"] = len(failedTasks)
			out["failed_tasks"] = failedOut
		}
		return out, nil
	})
}

// --- Syncthing (/rest/system/connections, /rest/config/folders, /rest/db/status?folder=<id>) ---

type syncthingFolderRow struct {
	ID             string `json:"id"`
	Label          string `json:"label"`
	State          string `json:"state"`
	RawState       string `json:"raw_state,omitempty"`
	NeedTotalItems int64  `json:"need_total_items"`
	NeedBytes      int64  `json:"need_bytes,omitempty"`
	PullErrors     int64  `json:"pull_errors,omitempty"`
	Error          string `json:"error,omitempty"`
}

func (s *Service) evalSyncthing(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, force bool) CacheResult {
	if w == nil {
		return CacheResult{Error: "widget configuration is required"}
	}
	ttl := parseDurationOr(w.Refresh, 30*time.Second)
	return s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:syncthing", boardSlug, itemID), ttl, force, func(ctx context.Context) (any, error) {
		base, err := resolveBaseURL(w.URL, secrets, "Syncthing")
		if err != nil {
			return nil, err
		}
		apiKey, err := infraResolveToken(w, secrets, false)
		if err != nil {
			return nil, err
		}
		if apiKey == "" {
			return nil, errors.New("Syncthing API key is required")
		}
		insecureTLS := optBool(w.Options, "insecure_tls", false)
		maxItems := optIntClamped(w.Options, "max_items", 5, 0, 30)

		connReq, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/rest/system/connections", nil)
		if err != nil {
			return nil, err
		}
		connReq.Header.Set("X-API-Key", apiKey)
		connReq.Header.Set("Accept", "application/json")

		connBody, connStatus, err := infraFetchJSON(ctx, s, insecureTLS, connReq)
		if err != nil {
			return nil, err
		}
		if connStatus < 200 || connStatus >= 300 {
			return nil, fmt.Errorf("Syncthing HTTP %d", connStatus)
		}

		var parsedConn struct {
			Connections map[string]struct {
				Connected bool `json:"connected"`
				Paused    bool `json:"paused"`
			} `json:"connections"`
		}
		if err := json.Unmarshal(connBody, &parsedConn); err != nil {
			return nil, fmt.Errorf("invalid Syncthing connections JSON: %w", err)
		}

		devicesConnected := 0
		devicesTotal := 0
		for _, c := range parsedConn.Connections {
			if c.Paused {
				continue
			}
			devicesTotal++
			if c.Connected {
				devicesConnected++
			}
		}

		foldersReq, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/rest/config/folders", nil)
		if err != nil {
			return nil, err
		}
		foldersReq.Header.Set("X-API-Key", apiKey)
		foldersReq.Header.Set("Accept", "application/json")

		foldersBody, foldersStatus, err := infraFetchJSON(ctx, s, insecureTLS, foldersReq)
		if err != nil {
			return nil, err
		}
		if foldersStatus < 200 || foldersStatus >= 300 {
			return nil, fmt.Errorf("Syncthing HTTP %d", foldersStatus)
		}

		type stFolderCfg struct {
			ID     string `json:"id"`
			Label  string `json:"label"`
			Paused bool   `json:"paused"`
		}
		var rawFolders []stFolderCfg
		if err := json.Unmarshal(foldersBody, &rawFolders); err != nil {
			return nil, fmt.Errorf("invalid Syncthing folders JSON: %w", err)
		}

		activeFolders := make([]stFolderCfg, 0, len(rawFolders))
		for _, f := range rawFolders {
			if f.Paused || strings.TrimSpace(f.ID) == "" {
				continue
			}
			if strings.TrimSpace(f.Label) == "" {
				f.Label = f.ID
			}
			activeFolders = append(activeFolders, f)
		}
		sort.Slice(activeFolders, func(i, j int) bool {
			li := strings.ToLower(strings.TrimSpace(activeFolders[i].Label))
			lj := strings.ToLower(strings.TrimSpace(activeFolders[j].Label))
			if li != lj {
				return li < lj
			}
			return activeFolders[i].ID < activeFolders[j].ID
		})

		foldersCapped := len(activeFolders) > syncthingMaxFolders
		if foldersCapped {
			activeFolders = activeFolders[:syncthingMaxFolders]
		}

		folderRows := make([]syncthingFolderRow, len(activeFolders))
		if len(activeFolders) > 0 {
			var (
				wg      sync.WaitGroup
				sem     = make(chan struct{}, syncthingMaxWorkers)
				authMu  sync.Mutex
				authErr error
			)
			for idx, f := range activeFolders {
				wg.Add(1)
				go func(i int, fld stFolderCfg) {
					defer wg.Done()
					select {
					case sem <- struct{}{}:
						defer func() { <-sem }()
					case <-ctx.Done():
						folderRows[i] = syncthingFolderRow{
							ID:    fld.ID,
							Label: fld.Label,
							State: "error",
							Error: sanitizeProxyError(ctx.Err()).Error(),
						}
						return
					}

					stURL := base + "/rest/db/status?folder=" + url.QueryEscape(fld.ID)
					req, rErr := http.NewRequestWithContext(ctx, http.MethodGet, stURL, nil)
					if rErr != nil {
						folderRows[i] = syncthingFolderRow{
							ID:    fld.ID,
							Label: fld.Label,
							State: "error",
							Error: sanitizeProxyError(rErr).Error(),
						}
						return
					}
					req.Header.Set("X-API-Key", apiKey)
					req.Header.Set("Accept", "application/json")

					body, stCode, fErr := infraFetchJSON(ctx, s, insecureTLS, req)
					if fErr != nil {
						folderRows[i] = syncthingFolderRow{
							ID:    fld.ID,
							Label: fld.Label,
							State: "error",
							Error: fErr.Error(),
						}
						return
					}
					if stCode == http.StatusUnauthorized || stCode == http.StatusForbidden {
						authMu.Lock()
						if authErr == nil {
							authErr = fmt.Errorf("Syncthing HTTP %d", stCode)
						}
						authMu.Unlock()
						return
					}
					if stCode < 200 || stCode >= 300 {
						folderRows[i] = syncthingFolderRow{
							ID:    fld.ID,
							Label: fld.Label,
							State: "error",
							Error: fmt.Sprintf("HTTP %d", stCode),
						}
						return
					}

					var dbSt struct {
						State          string `json:"state"`
						Error          string `json:"error"`
						PullErrors     int64  `json:"pullErrors"`
						NeedTotalItems int64  `json:"needTotalItems"`
						NeedBytes      int64  `json:"needBytes"`
					}
					if uErr := json.Unmarshal(body, &dbSt); uErr != nil {
						folderRows[i] = syncthingFolderRow{
							ID:    fld.ID,
							Label: fld.Label,
							State: "error",
							Error: "invalid status JSON",
						}
						return
					}

					classified := syncthingClassifyState(dbSt.State, dbSt.Error, dbSt.PullErrors, dbSt.NeedTotalItems)
					folderRows[i] = syncthingFolderRow{
						ID:             fld.ID,
						Label:          fld.Label,
						State:          classified,
						RawState:       strings.TrimSpace(dbSt.State),
						NeedTotalItems: dbSt.NeedTotalItems,
						NeedBytes:      dbSt.NeedBytes,
						PullErrors:     dbSt.PullErrors,
						Error:          infraCleanText(dbSt.Error),
					}
				}(idx, f)
			}
			wg.Wait()
			if authErr != nil {
				return nil, authErr
			}
		}

		syncedFolders := 0
		errorFolders := 0
		outOfSyncFolders := 0
		var totalNeedItems int64
		for _, r := range folderRows {
			totalNeedItems += r.NeedTotalItems
			switch r.State {
			case "up-to-date":
				syncedFolders++
			case "error":
				errorFolders++
			case "out-of-sync":
				outOfSyncFolders++
			}
		}

		sort.SliceStable(folderRows, func(i, j int) bool {
			ri := syncthingStateRank(folderRows[i].State)
			rj := syncthingStateRank(folderRows[j].State)
			if ri != rj {
				return ri < rj
			}
			li := strings.ToLower(folderRows[i].Label)
			lj := strings.ToLower(folderRows[j].Label)
			if li != lj {
				return li < lj
			}
			return folderRows[i].ID < folderRows[j].ID
		})

		foldersOut := folderRows
		if maxItems < len(foldersOut) {
			foldersOut = foldersOut[:maxItems]
		}

		return map[string]any{
			"devices_connected":   devicesConnected,
			"devices_total":       devicesTotal,
			"folders":             foldersOut,
			"folders_total":       len(folderRows),
			"folders_synced":      syncedFolders,
			"folders_error":       errorFolders,
			"folders_out_of_sync": outOfSyncFolders,
			"folders_capped":      foldersCapped,
			"need_items":          totalNeedItems,
			"metrics": []MetricItem{
				{Label: "Devices", Value: fmt.Sprintf("%d/%d", devicesConnected, devicesTotal)},
				{Label: "Folders", Value: fmt.Sprintf("%d/%d", syncedFolders, len(folderRows))},
				{Label: "Need", Value: strconv.FormatInt(totalNeedItems, 10)},
			},
		}, nil
	})
}

func syncthingClassifyState(rawState, errText string, pullErrors, needTotalItems int64) string {
	st := strings.ToLower(strings.TrimSpace(rawState))
	if strings.TrimSpace(errText) != "" || pullErrors > 0 || st == "error" {
		return "error"
	}
	switch st {
	case "syncing", "sync-preparing", "sync-waiting", "scanning", "scan-waiting":
		return "syncing"
	}
	if needTotalItems > 0 {
		return "out-of-sync"
	}
	return "up-to-date"
}

func syncthingStateRank(state string) int {
	switch state {
	case "error":
		return 0
	case "out-of-sync":
		return 1
	case "syncing":
		return 2
	default:
		return 3
	}
}
