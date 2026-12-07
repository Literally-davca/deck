package widgets

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"deck/internal/config"
	"deck/internal/discovery"
)

// MetricItem represents a single display metric rendered inside a widget card.
type MetricItem struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Unit  string `json:"unit,omitempty"`
}

// DeclarativeSpec defines a compact server-side widget proxy descriptor (Homepage pattern in Go).
type DeclarativeSpec struct {
	Type             string
	AllowedEndpoints map[string]string // endpointKey -> URL path
	AuthScheme       string            // none | bearer | x-api-key | query-auth | query-apikey | basic | header:<Name>
	DefaultTTL       time.Duration
	Fields           []config.WidgetFieldSpec
}

var builtinSpecs = map[string]DeclarativeSpec{
	"pihole": {
		Type:             "pihole",
		AllowedEndpoints: map[string]string{"summary": "/admin/api.php?summaryRaw", "stats": "/api/stats/summary"},
		AuthScheme:       "query-auth",
		DefaultTTL:       30 * time.Second,
		Fields: []config.WidgetFieldSpec{
			{Label: "Queries", Path: "dns_queries_today||queries.total"},
			{Label: "Blocked", Path: "ads_blocked_today||queries.blocked"},
			{Label: "Percent", Path: "ads_percentage_today||queries.percent_blocked", Unit: "%"},
		},
	},
	"adguard": {
		Type:             "adguard",
		AllowedEndpoints: map[string]string{"summary": "/control/stats"},
		AuthScheme:       "basic",
		DefaultTTL:       30 * time.Second,
		Fields: []config.WidgetFieldSpec{
			{Label: "Queries", Path: "num_dns_queries"},
			{Label: "Blocked", Path: "num_blocked_filtering"},
			{Label: "Latency", Path: "avg_processing_time", Unit: "s"},
		},
	},
	"uptimekuma": {
		Type:             "uptimekuma",
		AllowedEndpoints: map[string]string{"summary": "/api/status-page/heartbeat/default"},
		AuthScheme:       "none",
		DefaultTTL:       30 * time.Second,
		Fields: []config.WidgetFieldSpec{
			{Label: "Monitors", Path: "heartbeatList.@keys.#"},
		},
	},
	"sonarr": {
		Type:             "sonarr",
		AllowedEndpoints: map[string]string{"summary": "/api/v3/queue/status", "series": "/api/v3/series"},
		AuthScheme:       "x-api-key",
		DefaultTTL:       60 * time.Second,
		Fields: []config.WidgetFieldSpec{
			{Label: "Queue", Path: "totalCount"},
			{Label: "Warnings", Path: "warnings"},
			{Label: "Errors", Path: "errors"},
		},
	},
	"radarr": {
		Type:             "radarr",
		AllowedEndpoints: map[string]string{"summary": "/api/v3/queue/status", "movies": "/api/v3/movie"},
		AuthScheme:       "x-api-key",
		DefaultTTL:       60 * time.Second,
		Fields: []config.WidgetFieldSpec{
			{Label: "Queue", Path: "totalCount"},
			{Label: "Warnings", Path: "warnings"},
			{Label: "Errors", Path: "errors"},
		},
	},
	"jellyfin": {
		Type:             "jellyfin",
		AllowedEndpoints: map[string]string{"summary": "/System/Info", "sessions": "/Sessions"},
		AuthScheme:       "header:X-Emby-Token",
		DefaultTTL:       20 * time.Second,
		Fields: []config.WidgetFieldSpec{
			{Label: "Server", Path: "ServerName"},
			{Label: "Version", Path: "Version"},
		},
	},
	"plex": {
		Type:             "plex",
		AllowedEndpoints: map[string]string{"summary": "/status/sessions"},
		AuthScheme:       "header:X-Plex-Token",
		DefaultTTL:       20 * time.Second,
		Fields: []config.WidgetFieldSpec{
			{Label: "Streams", Path: "MediaContainer.size"},
		},
	},
	"prometheus": {
		Type:             "prometheus",
		AllowedEndpoints: map[string]string{"summary": "/api/v1/query"},
		AuthScheme:       "bearer",
		DefaultTTL:       30 * time.Second,
		Fields: []config.WidgetFieldSpec{
			{Label: "Status", Path: "status"},
			{Label: "Value", Path: "data.result.0.value.1"},
		},
	},
	"http-json": {
		Type:             "http-json",
		AllowedEndpoints: map[string]string{"summary": ""},
		AuthScheme:       "bearer",
		DefaultTTL:       30 * time.Second,
	},
}

// Service executes declarative widgets, system stats, ping, feeds, meme cadence, and Moorage/Docker widgets.
type Service struct {
	cache   *EngineCache
	dataDir string
	memes   *MemeService
}

// NewService creates a widget execution Service.
func NewService(dataDir string) *Service {
	c := NewEngineCache(DefaultCacheEntries)
	return &Service{
		cache:   c,
		dataDir: dataDir,
		memes:   NewMemeService(dataDir, c),
	}
}

// Meme returns the meme cadence sub-service.
func (s *Service) Meme() *MemeService {
	return s.memes
}

// Cache returns the widget proxy LRU/SWR cache.
func (s *Service) Cache() *EngineCache {
	return s.cache
}

// EvaluateWidget runs a widget strictly from its server-side config (never trusting client URLs).
func (s *Service) EvaluateWidget(ctx context.Context, cfg *config.DeckConfig, secrets *config.Secrets, board *config.BoardSpec, item *config.ItemConfig, force bool) CacheResult {
	if item == nil || item.Widget == nil {
		return CacheResult{Error: "item has no widget"}
	}
	if item.Discovered {
		// Discovered container labels are untrusted: never resolve ${secret:...} or ${ENV} values.
		secrets = &config.Secrets{NoSecrets: true, NoEnv: true}
	}
	w := item.Widget
	ttl := parseDurationOr(w.Refresh, 30*time.Second)

	switch w.Type {
	case "server-stats":
		return s.cache.GetOrFetch(ctx, "widget:"+board.Slug+":"+item.ID+":sys", parseDurationOr(w.Refresh, 15*time.Second), force, func(ctx context.Context) (any, error) {
			return CollectSysStats(ctx)
		})
	case "ping":
		target := w.URL
		if target == "" {
			target = item.Ping
		}
		if target == "" {
			target = item.Href
		}
		return s.cache.GetOrFetch(ctx, "widget:"+board.Slug+":"+item.ID+":ping", ttl, force, func(ctx context.Context) (any, error) {
			return s.runPing(ctx, target)
		})
	case "docker-containers":
		return s.cache.GetOrFetch(ctx, "widget:"+board.Slug+":"+item.ID+":docker", parseDurationOr(w.Refresh, 30*time.Second), force, func(ctx context.Context) (any, error) {
			return discovery.CollectContainers(ctx, cfg, secrets)
		})
	case "moorage":
		return s.cache.GetOrFetch(ctx, "widget:"+board.Slug+":"+item.ID+":moorage", parseDurationOr(w.Refresh, 30*time.Second), force, func(ctx context.Context) (any, error) {
			return s.fetchMoorageWidget(ctx, cfg, secrets, w)
		})
	case "rss", "releases", "weather", "calendar", "search":
		return s.evalFeedWidget(ctx, board.Slug, item.ID, w, secrets, force)
	case "meme":
		return s.memes.GetActive(ctx, board.Slug, item.ID, w, force)
	case "beszel":
		return s.evalBeszel(ctx, board.Slug, item.ID, w, secrets, force)
	case "proxmox":
		return s.evalProxmox(ctx, board.Slug, item.ID, w, secrets, force)
	case "tailscale":
		return s.evalTailscale(ctx, board.Slug, item.ID, w, secrets, force)
	case "speedtest-tracker":
		return s.evalSpeedtestTracker(ctx, board.Slug, item.ID, w, secrets, force)
	case "immich":
		return s.evalImmich(ctx, board.Slug, item.ID, w, secrets, force)
	case "paperless":
		return s.evalPaperless(ctx, board.Slug, item.ID, w, secrets, force)
	case "nextcloud":
		return s.evalNextcloud(ctx, board.Slug, item.ID, w, secrets, force)
	case "gitea", "forgejo":
		return s.evalGitea(ctx, board.Slug, item.ID, w, secrets, force)
	case "traefik":
		return s.evalTraefik(ctx, board.Slug, item.ID, w, secrets, force)
	case "npm", "nginx-proxy-manager":
		return s.evalNPM(ctx, board.Slug, item.ID, w, secrets, force)
	case "unifi":
		return s.evalUniFi(ctx, board.Slug, item.ID, w, secrets, force)
	case "opnsense":
		return s.evalOPNsense(ctx, board.Slug, item.ID, w, secrets, force)
	case "wg-easy":
		return s.evalWGEasy(ctx, board.Slug, item.ID, w, secrets, force)
	case "prowlarr":
		return s.evalProwlarr(ctx, board.Slug, item.ID, w, secrets, force)
	case "bazarr":
		return s.evalBazarr(ctx, board.Slug, item.ID, w, secrets, force)
	case "overseerr", "jellyseerr":
		return s.evalOverseerr(ctx, board.Slug, item.ID, w, secrets, force)
	case "tautulli":
		return s.evalTautulli(ctx, board.Slug, item.ID, w, secrets, force)
	case "qbittorrent":
		return s.evalQBittorrent(ctx, board.Slug, item.ID, w, secrets, force)
	case "sabnzbd":
		return s.evalSABnzbd(ctx, board.Slug, item.ID, w, secrets, force)
	case "tabs":
		return s.EvaluateWidgetTab(ctx, cfg, secrets, board, item, 0, force)
	case "certificate-expiry":
		return s.evalCertificateExpiry(ctx, board.Slug, item.ID, w, force)
	case "status-matrix":
		return s.evalStatusMatrix(ctx, board.Slug, item.ID, w, force)
	case "ups-nut":
		return s.evalUPSNut(ctx, board.Slug, item.ID, w, force)
	case "truenas":
		return s.evalTrueNAS(ctx, board.Slug, item.ID, w, secrets, force)
	case "proxmox-backup-server", "pbs":
		return s.evalPBS(ctx, board.Slug, item.ID, w, secrets, force)
	case "syncthing":
		return s.evalSyncthing(ctx, board.Slug, item.ID, w, secrets, force)
	case "crowdsec":
		return s.evalCrowdSec(ctx, board.Slug, item.ID, w, secrets, force)
	case "authentik":
		return s.evalAuthentik(ctx, board.Slug, item.ID, w, secrets, force)
	case "ha-room":
		return s.evalHARoom(ctx, cfg, secrets, board.Slug, item.ID, w, force)
	case "energy-spot":
		return s.evalEnergySpot(ctx, cfg, secrets, board.Slug, item.ID, w, force)
	case "notes":
		return CacheResult{
			Data:      map[string]any{"kind": "notes"},
			FetchedAt: time.Now(),
		}
	case "clock":
		return CacheResult{
			Data: map[string]any{
				"kind":         "clock",
				"zones":        w.Options["zones"],
				"countdown":    w.Options["countdown"],
				"format":       optStr(w.Options, "format", "24h"),
				"show_seconds": optBool(w.Options, "show_seconds", false),
			},
			FetchedAt: time.Now(),
		}
	case "home-assistant":
		return s.cache.GetOrFetch(ctx, "widget:"+board.Slug+":"+item.ID+":ha", parseDurationOr(w.Refresh, 10*time.Second), force, func(ctx context.Context) (any, error) {
			return s.fetchHomeAssistantState(ctx, cfg, secrets, w)
		})
	case "action":
		mode := optStr(w.Options, "mode", "webhook")
		statusHost := optStr(w.Options, "status_host", "")
		baseData := map[string]any{
			"mode":          mode,
			"label":         optStr(w.Options, "label", "Run action"),
			"confirm":       w.Confirm,
			"confirm_text":  w.ConfirmText,
			"allow_viewers": w.AllowViewers,
		}
		if mode == "wol" && statusHost != "" {
			statusPort := 0
			if pf, ok := w.Options["status_port"].(float64); ok && pf > 0 {
				statusPort = int(pf)
			} else if pi, ok := w.Options["status_port"].(int); ok && pi > 0 {
				statusPort = pi
			}
			probeRes := s.cache.GetOrFetch(ctx, fmt.Sprintf("widget:%s:%s:wolstatus", board.Slug, item.ID), parseDurationOr(w.Refresh, 15*time.Second), force, func(ctx context.Context) (any, error) {
				out := s.ProbeWoLHost(ctx, statusHost, statusPort)
				for k, v := range baseData {
					out[k] = v
				}
				out["status_host"] = statusHost
				return out, nil
			})
			return probeRes
		}
		return CacheResult{
			Data:      baseData,
			FetchedAt: time.Now(),
		}
	case "iframe":
		u, err := url.Parse(strings.TrimSpace(w.URL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return CacheResult{Error: "valid http(s) iframe URL is required"}
		}
		hPx := 260
		if hf, ok := w.Options["height_px"].(float64); ok && hf >= 120 && hf <= 900 {
			hPx = int(hf)
		} else if hi, ok := w.Options["height_px"].(int); ok && hi >= 120 && hi <= 900 {
			hPx = hi
		}
		return CacheResult{
			Data: map[string]any{
				"url":       u.String(),
				"height_px": hPx,
			},
			FetchedAt: time.Now(),
		}
	default:
		return s.evalDeclarative(ctx, board.Slug, item.ID, w, secrets, "summary", force)
	}
}

// PreviewWidget evaluates a draft widget configuration for Widget Studio live preview
// with a strict 5s timeout and isolated temporary cache keys so unsaved edits never pollute active tiles.
func (s *Service) PreviewWidget(ctx context.Context, cfg *config.DeckConfig, secrets *config.Secrets, item *config.ItemConfig) CacheResult {
	if item == nil || item.Widget == nil {
		return CacheResult{Error: "item has no widget"}
	}
	pCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	previewItem := *item
	previewItem.ID = fmt.Sprintf("_preview_%d", time.Now().UnixNano())
	if previewItem.Widget.Type == "meme" {
		return s.memes.PreviewMeme(pCtx, previewItem.Widget)
	}
	return s.EvaluateWidget(pCtx, cfg, secrets, &config.BoardSpec{Slug: "_preview"}, &previewItem, true)
}

// ProxyAllowedEndpoint validates endpointKey against the widget's server-side allowlist and returns raw JSON.
func (s *Service) ProxyAllowedEndpoint(ctx context.Context, secrets *config.Secrets, boardSlug string, item *config.ItemConfig, endpointKey string) CacheResult {
	if item == nil || item.Widget == nil {
		return CacheResult{Error: "widget not configured"}
	}
	return s.evalDeclarative(ctx, boardSlug, item.ID, item.Widget, secrets, endpointKey, false)
}

func (s *Service) evalDeclarative(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, secrets *config.Secrets, endpointKey string, force bool) CacheResult {
	spec, ok := builtinSpecs[w.Type]
	if !ok {
		return CacheResult{Error: fmt.Sprintf("unsupported widget type %q", w.Type)}
	}
	epPath, allowed := spec.AllowedEndpoints[endpointKey]
	if !allowed {
		return CacheResult{Error: fmt.Sprintf("endpoint %q is not allowlisted for %s", endpointKey, w.Type)}
	}

	rawURL, missing := config.InterpolateString(w.URL, secrets, nil)
	if len(missing) > 0 {
		return CacheResult{Error: "missing configuration values: " + strings.Join(missing, ", ")}
	}
	if strings.TrimSpace(rawURL) == "" {
		return CacheResult{Error: "widget url is required"}
	}

	ttl := spec.DefaultTTL
	if w.Refresh != "" {
		ttl = parseDurationOr(w.Refresh, ttl)
	}

	cacheKey := fmt.Sprintf("proxy:%s:%s:%s", boardSlug, itemID, endpointKey)
	return s.cache.GetOrFetch(ctx, cacheKey, ttl, force, func(ctx context.Context) (any, error) {
		targetURL, err := joinSafeURL(rawURL, epPath)
		if err != nil {
			return nil, err
		}
		if w.Type == "prometheus" {
			if q, ok := w.Options["query"].(string); ok && q != "" {
				u, _ := url.Parse(targetURL)
				qs := u.Query()
				qs.Set("query", q)
				u.RawQuery = qs.Encode()
				targetURL = u.String()
			}
		}

		method := http.MethodGet
		if m := strings.ToUpper(strings.TrimSpace(w.Method)); m != "" {
			if m != http.MethodGet && m != http.MethodPost {
				return nil, fmt.Errorf("unsupported widget HTTP method %q (only GET and POST are allowed)", m)
			}
			method = m
		}
		var reqBody io.Reader
		if method == http.MethodPost && strings.TrimSpace(w.Body) != "" {
			interpBody, missingBody := config.InterpolateString(w.Body, secrets, nil)
			if len(missingBody) > 0 {
				return nil, fmt.Errorf("missing secret/env: %s", strings.Join(missingBody, ", "))
			}
			reqBody = strings.NewReader(interpBody)
		}
		req, err := http.NewRequestWithContext(ctx, method, targetURL, reqBody)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		if reqBody != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if err := applyWidgetAuth(req, spec.AuthScheme, w, secrets); err != nil {
			return nil, err
		}

		body, _, status, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
		if err != nil {
			return nil, sanitizeProxyError(err)
		}
		if status < 200 || status >= 300 {
			return nil, fmt.Errorf("upstream returned HTTP %d", status)
		}

		fields := w.Fields
		if len(fields) == 0 {
			fields = spec.Fields
		}
		if len(fields) > 0 && gjson.ValidBytes(body) {
			metrics := extractGJSONMetrics(body, fields)
			return map[string]any{"metrics": metrics}, nil
		}
		var parsed any
		if json.Unmarshal(body, &parsed) == nil {
			return parsed, nil
		}
		return map[string]any{"raw": string(body)}, nil
	})
}

func (s *Service) runPing(ctx context.Context, rawURL string) (any, error) {
	if strings.TrimSpace(rawURL) == "" {
		return nil, errors.New("no ping url")
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("invalid ping url scheme")
	}
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.cache.client.Do(req)
	if err != nil || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented {
		if resp != nil {
			_ = resp.Body.Close()
		}
		// Retry once with GET in case upstream rejects HEAD or returns 405/501.
		reqGet, gErr := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if gErr != nil {
			return map[string]any{"up": false, "latency_ms": 0, "status": 0}, nil
		}
		resp, err = s.cache.client.Do(reqGet)
		if err != nil {
			return map[string]any{"up": false, "latency_ms": 0, "status": 0}, nil
		}
	}
	_ = resp.Body.Close()
	ms := time.Since(start).Milliseconds()
	return map[string]any{
		"up":         resp.StatusCode < 500,
		"status":     resp.StatusCode,
		"latency_ms": ms,
	}, nil
}

func (s *Service) fetchMoorageWidget(ctx context.Context, cfg *config.DeckConfig, secrets *config.Secrets, w *config.WidgetConfig) (any, error) {
	sock := w.Socket
	rawURL := w.URL
	tok := w.Token
	hasWidgetURL := strings.TrimSpace(w.URL) != ""
	hasWidgetSock := strings.TrimSpace(w.Socket) != ""
	hasWidgetTok := strings.TrimSpace(w.Token) != ""

	var resolvedGlobalURL string
	if cfg != nil && cfg.Discovery.Moorage != nil {
		resolvedGlobalURL, _ = config.InterpolateString(cfg.Discovery.Moorage.URL, secrets, nil)
		if !hasWidgetSock && !hasWidgetURL && sock == "" {
			sock = cfg.Discovery.Moorage.SocketPath
		}
		if !hasWidgetURL && !hasWidgetSock {
			rawURL = cfg.Discovery.Moorage.URL
		}
	}
	if !hasWidgetSock && !hasWidgetURL && sock == "" && rawURL == "" {
		if envSock := strings.TrimSpace(os.Getenv("MOORAGE_WIDGET_SOCKET")); envSock != "" {
			sock = envSock
		}
	}
	sock, _ = config.InterpolateString(sock, secrets, nil)
	resolvedURL, _ := config.InterpolateString(rawURL, secrets, nil)

	if !hasWidgetTok && cfg != nil && cfg.Discovery.Moorage != nil {
		if !hasWidgetURL {
			tok = cfg.Discovery.Moorage.Token
		} else if resolvedGlobalURL != "" && sameOrigin(resolvedURL, resolvedGlobalURL) {
			tok = cfg.Discovery.Moorage.Token
		}
	}
	tok, _ = config.InterpolateString(tok, secrets, nil)
	// The usual widget and preview deadlines are too short for this one.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), discovery.MoorageTimeout)
	defer cancel()
	return discovery.FetchMoorageSummary(ctx, sock, resolvedURL, tok)
}

func sameOrigin(rawA, rawB string) bool {
	ua, errA := url.Parse(strings.TrimSpace(rawA))
	ub, errB := url.Parse(strings.TrimSpace(rawB))
	if errA != nil || errB != nil || ua.Host == "" || ub.Host == "" {
		return false
	}
	if !strings.EqualFold(ua.Scheme, ub.Scheme) {
		return false
	}
	normHost := func(u *url.URL) string {
		h := strings.ToLower(u.Hostname())
		p := u.Port()
		if p == "" {
			if strings.EqualFold(u.Scheme, "https") {
				p = "443"
			} else if strings.EqualFold(u.Scheme, "http") {
				p = "80"
			}
		}
		return h + ":" + p
	}
	return normHost(ua) == normHost(ub)
}

func applyWidgetAuth(req *http.Request, scheme string, w *config.WidgetConfig, secrets *config.Secrets) error {
	apiKey, missing1 := config.InterpolateString(w.APIKey, secrets, nil)
	tok, missing2 := config.InterpolateString(w.Token, secrets, nil)
	user, missing3 := config.InterpolateString(w.Username, secrets, nil)
	pass, missing4 := config.InterpolateString(w.Password, secrets, nil)
	missing := append(append(missing1, missing2...), append(missing3, missing4...)...)
	if len(missing) > 0 {
		return fmt.Errorf("missing secret/env: %s", strings.Join(missing, ", "))
	}

	cred := apiKey
	if cred == "" {
		cred = tok
	}
	switch {
	case scheme == "x-api-key" && cred != "":
		req.Header.Set("X-Api-Key", cred)
	case scheme == "bearer" && cred != "":
		req.Header.Set("Authorization", "Bearer "+cred)
	case scheme == "query-auth" && cred != "":
		q := req.URL.Query()
		q.Set("auth", cred)
		req.URL.RawQuery = q.Encode()
	case scheme == "basic" && (user != "" || pass != ""):
		enc := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
		req.Header.Set("Authorization", "Basic "+enc)
	case strings.HasPrefix(scheme, "header:") && cred != "":
		req.Header.Set(strings.TrimPrefix(scheme, "header:"), cred)
	}
	for hk, hv := range w.Headers {
		val, _ := config.InterpolateString(hv, secrets, nil)
		req.Header.Set(hk, val)
	}
	return nil
}

func extractGJSONMetrics(body []byte, fields []config.WidgetFieldSpec) []MetricItem {
	out := make([]MetricItem, 0, len(fields))
	for _, f := range fields {
		val := "-"
		// Use "||" for fallback alternative paths so single "|" remains intact for native GJSON pipes (e.g. items.#(status=="up")#|#).
		for _, alt := range strings.Split(f.Path, "||") {
			p := strings.TrimSpace(alt)
			if p == "" {
				continue
			}
			res := gjson.GetBytes(body, p)
			if res.Exists() {
				val = formatMetricValue(res, f.Format)
				break
			}
		}
		out = append(out, MetricItem{Label: f.Label, Value: val, Unit: f.Unit})
	}
	return out
}

func formatMetricValue(res gjson.Result, format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "bytes":
		return formatBytesHuman(res.Float())
	case "percent":
		return fmt.Sprintf("%.1f", res.Float())
	case "number":
		f := res.Float()
		if f == float64(int64(f)) {
			return strconv.FormatInt(int64(f), 10)
		}
		return fmt.Sprintf("%.2f", f)
	default:
		return res.String()
	}
}

func joinSafeURL(baseRaw, epPath string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(baseRaw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("invalid widget base url")
	}
	if epPath == "" {
		return u.String(), nil
	}
	ep, err := url.Parse(epPath)
	if err != nil {
		return "", err
	}
	u.Path = path.Clean(strings.TrimRight(u.Path, "/") + "/" + strings.TrimLeft(ep.Path, "/"))
	if ep.RawQuery != "" {
		q := u.Query()
		for k, vs := range ep.Query() {
			for _, v := range vs {
				q.Set(k, v)
			}
		}
		u.RawQuery = q.Encode()
	}
	return u.String(), nil
}

var hostPortErrorRe = regexp.MustCompile(`(?i)\b(?:https?://)?(?:\d{1,3}(?:\.\d{1,3}){3}|\[[0-9a-f:]+\]|[a-z0-9.-]+\.(?:local|lan|internal|home|arpa|svc|cluster)|localhost)(?::\d{1,5})?\b`)

func sanitizeProxyError(err error) error {
	if err == nil {
		return nil
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("upstream request timed out")
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return errors.New("upstream request timed out")
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return fmt.Errorf("upstream %s failed", opErr.Op)
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return errors.New("upstream hostname lookup failed")
	}
	// x509 messages quote host names, IPs and CA names from the certificate.
	var hostErr x509.HostnameError
	var caErr x509.UnknownAuthorityError
	var certErr x509.CertificateInvalidError
	switch {
	case errors.As(err, &hostErr):
		return errors.New("tls: certificate does not match the host name")
	case errors.As(err, &caErr):
		return errors.New("tls: certificate signed by unknown authority")
	case errors.As(err, &certErr) && certErr.Reason == x509.Expired:
		return errors.New("tls: certificate has expired or is not yet valid")
	case errors.As(err, &certErr):
		return errors.New("tls: certificate is invalid")
	}
	msg := hostPortErrorRe.ReplaceAllString(err.Error(), "<upstream>")
	return errors.New(msg)
}

func parseDurationOr(s string, d time.Duration) time.Duration {
	if strings.TrimSpace(s) == "" {
		return d
	}
	parsed, err := time.ParseDuration(strings.TrimSpace(s))
	if err != nil || parsed <= 0 {
		return d
	}
	return parsed
}
