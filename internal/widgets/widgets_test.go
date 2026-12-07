package widgets

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deck/internal/config"
)

func TestDeclarativeProxySecretInjectionAndAllowlist(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/queue/status" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("X-Api-Key") != "sonarr-secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"totalCount": 3, "warnings": 0, "errors": 0}`))
	}))
	defer ts.Close()

	svc := NewService(t.TempDir())
	secrets := &config.Secrets{Keys: map[string]string{"sonarr_key": "sonarr-secret"}}
	board := &config.BoardSpec{Slug: "main"}
	item := &config.ItemConfig{
		ID: "sonarr",
		Widget: &config.WidgetConfig{
			Type:   "sonarr",
			URL:    ts.URL,
			APIKey: "${secret:sonarr_key}",
		},
	}

	res := svc.EvaluateWidget(context.Background(), &config.DeckConfig{}, secrets, board, item, false)
	if res.Error != "" {
		t.Fatalf("EvaluateWidget error: %s", res.Error)
	}

	// Non-allowlisted endpoint must be rejected.
	bad := svc.ProxyAllowedEndpoint(context.Background(), secrets, "main", item, "evil/../../etc/passwd")
	if bad.Error == "" {
		t.Fatal("expected unallowlisted endpoint rejected")
	}
}

func TestMemeWidgetLocalAndCooldownAndSWR(t *testing.T) {
	dir := t.TempDir()
	memesDir := filepath.Join(dir, "memes")
	_ = os.MkdirAll(memesDir, 0o750)
	// Minimal valid 1x1 PNG header + data
	pngBytes := []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
		0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4, 0x89,
	}
	_ = os.WriteFile(filepath.Join(memesDir, "homelab.png"), pngBytes, 0o640)

	svc := NewService(dir)
	w := &config.WidgetConfig{Type: "meme", Source: "local", Cadence: "hourly"}
	item := &config.ItemConfig{ID: "daily-meme", Widget: w}
	board := &config.BoardSpec{Slug: "main"}

	res := svc.EvaluateWidget(context.Background(), &config.DeckConfig{}, nil, board, item, false)
	if res.Error != "" {
		t.Fatalf("local meme error: %s", res.Error)
	}
	img, mime, ok := svc.Meme().ActiveImage("main", "daily-meme")
	if !ok || len(img) == 0 || mime != "image/png" {
		t.Fatalf("expected cached png image, ok=%v mime=%s", ok, mime)
	}

	// Immediate second Next() must enforce 10s cooldown.
	if _, cooled := svc.Meme().Next(context.Background(), "main", "daily-meme", w); cooled {
		t.Fatal("first Next() should not be rate-limited")
	}
	if _, cooled := svc.Meme().Next(context.Background(), "main", "daily-meme", w); !cooled {
		t.Fatal("expected 10s cooldown on rapid second Next()")
	}
}

func TestIconMonogramFallback(t *testing.T) {
	svc := NewService(t.TempDir())
	// Local custom SVG avoids network dependency.
	iconsDir := filepath.Join(svc.dataDir, "icons")
	_ = os.MkdirAll(iconsDir, 0o750)
	_ = os.WriteFile(filepath.Join(iconsDir, "custom.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), 0o640)
	b, ct := svc.ResolveIcon(context.Background(), "custom")
	if ct != "image/svg+xml; charset=utf-8" || len(b) == 0 {
		t.Fatalf("expected cached local svg icon")
	}

	// Invalid path traversal name falls back safely to monogram.
	mb, mct := svc.ResolveIcon(context.Background(), "../evil")
	if mct != "image/svg+xml; charset=utf-8" || len(mb) == 0 {
		t.Fatalf("expected safe monogram fallback")
	}
}

func TestCustomIconUploadXSSSanitizationAndDelete(t *testing.T) {
	svc := NewService(t.TempDir())

	// Reject XSS SVG payloads.
	if _, err := svc.SaveCustomIcon("evil.svg", []byte(`<svg><script>alert(1)</script></svg>`)); err == nil {
		t.Fatal("expected <script> SVG upload rejected")
	}
	if _, err := svc.SaveCustomIcon("evil2.svg", []byte(`<svg onload="alert(1)"></svg>`)); err == nil {
		t.Fatal("expected event handler SVG upload rejected")
	}
	// Reject invalid PNG magic bytes.
	if _, err := svc.SaveCustomIcon("fake.png", []byte("not-a-png")); err == nil {
		t.Fatal("expected fake PNG magic bytes rejected")
	}

	// Valid SVG + valid PNG succeed, list, and delete cleanly.
	info, err := svc.SaveCustomIcon("My App.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="8"/></svg>`))
	if err != nil {
		t.Fatalf("SaveCustomIcon svg: %v", err)
	}
	if !strings.HasPrefix(info.Name, "custom-") || !strings.HasSuffix(info.Name, ".svg") {
		t.Fatalf("unexpected icon filename: %+v", info)
	}
	list, err := svc.ListCustomIcons()
	if err != nil || len(list) != 1 {
		t.Fatalf("ListCustomIcons = %+v err=%v", list, err)
	}
	if err := svc.DeleteCustomIcon(info.Name); err != nil {
		t.Fatalf("DeleteCustomIcon: %v", err)
	}
}

func TestHomeAssistantEntityActionWebhookAndWoL(t *testing.T) {
	lightState := "off"
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ha-secret" && r.URL.Path != "/webhook" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/states/light.desk":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"entity_id": "light.desk",
				"state":     lightState,
				"attributes": map[string]any{
					"friendly_name": "Desk Lamp",
				},
			})
		case "/api/services/light/toggle":
			if r.Method != http.MethodPost {
				http.Error(w, "method", http.StatusMethodNotAllowed)
				return
			}
			lightState = "on"
			_, _ = w.Write([]byte(`[]`))
		case "/webhook":
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	svc := NewService(t.TempDir())
	cfg := &config.DeckConfig{
		Integrations: config.IntegrationsConfig{
			HomeAssistant: &config.HomeAssistantConfig{URL: ts.URL, Token: "${secret:ha_tok}"},
		},
	}
	secrets := &config.Secrets{Keys: map[string]string{"ha_tok": "ha-secret"}}
	board := &config.BoardSpec{Slug: "main"}
	haItem := &config.ItemConfig{
		ID: "desk-lamp",
		Widget: &config.WidgetConfig{
			Type:    "home-assistant",
			Options: map[string]any{"entity_id": "light.desk", "tap_action": "toggle"},
		},
	}

	res := svc.EvaluateWidget(context.Background(), cfg, secrets, board, haItem, false)
	if res.Error != "" {
		t.Fatalf("HA EvaluateWidget err: %s", res.Error)
	}
	m := res.Data.(map[string]any)
	if m["state"] != "off" || m["active"] != false {
		t.Fatalf("expected off/false, got %+v", m)
	}

	actRes, err := svc.ExecuteWidgetAction(context.Background(), cfg, secrets, "main", haItem)
	if err != nil {
		t.Fatalf("ExecuteWidgetAction HA err: %v", err)
	}
	refreshed := actRes["data"].(map[string]any)
	if refreshed["state"] != "on" || refreshed["active"] != true {
		t.Fatalf("expected refreshed state on/true, got %+v", refreshed)
	}

	// Webhook action tile
	whItem := &config.ItemConfig{
		ID:     "hook",
		Widget: &config.WidgetConfig{Type: "action", URL: ts.URL + "/webhook", Method: "POST", Options: map[string]any{"mode": "webhook"}},
	}
	whRes, err := svc.ExecuteWidgetAction(context.Background(), cfg, secrets, "main", whItem)
	if err != nil || whRes["ok"] != true {
		t.Fatalf("webhook action err=%v res=%+v", err, whRes)
	}

	// WoL magic packet format verification (6xFF + 16xMAC = 102 bytes)
	pkt, err := BuildWoLMagicPacket("AA:BB:CC:DD:EE:FF")
	if err != nil || len(pkt) != 102 {
		t.Fatalf("BuildWoLMagicPacket len=%d err=%v", len(pkt), err)
	}
	for i := 0; i < 6; i++ {
		if pkt[i] != 0xFF {
			t.Fatalf("expected 0xFF header at %d", i)
		}
	}
}

func TestBeszelProxmoxTailscaleSpeedtestTabsAndWoLProbe(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/collections/users/auth-with-password", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"token":"beszel-jwt-123"}`))
	})
	mux.HandleFunc("/api/collections/systems/records", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer beszel-jwt-123" && r.Header.Get("Authorization") != "beszel-jwt-123" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"items":[{"id":"sys1","name":"pve1","status":"up","info":{"cpu":24,"mp":48,"dp":61,"t":45}}]}`))
	})
	mux.HandleFunc("/api2/json/cluster/resources", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "PVEAPIToken=") {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"type":"node","status":"online","cpu":0.25,"mem":40,"maxmem":100},{"type":"qemu","status":"running"},{"type":"lxc","status":"stopped"}]}`))
	})
	mux.HandleFunc("/api/v2/tailnet/-/devices", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ts-secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"devices":[{"hostname":"nas","addresses":["100.64.0.2"],"lastSeen":"2099-01-01T00:00:00Z"}]}`))
	})
	mux.HandleFunc("/api/v1/results/latest", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"download":512.4,"upload":128.2,"ping":9}}`))
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	svc := NewService(t.TempDir())
	secrets := &config.Secrets{Keys: map[string]string{
		"bz_user": "admin@local",
		"bz_pass": "secret",
		"pve_tok": "root@pam!deck=uuid",
		"ts_tok":  "ts-secret",
	}}
	cfg := &config.DeckConfig{Version: 1}
	board := &config.BoardSpec{Slug: "main"}

	// Beszel overview + single
	bzRes := svc.EvaluateWidget(context.Background(), cfg, secrets, board, &config.ItemConfig{
		ID:     "bz1",
		Widget: &config.WidgetConfig{Type: "beszel", URL: ts.URL, Username: "${secret:bz_user}", Password: "${secret:bz_pass}"},
	}, true)
	if bzRes.Error != "" {
		t.Fatalf("beszel overview error: %s", bzRes.Error)
	}
	bzMap := bzRes.Data.(map[string]any)
	if bzMap["online"] != 1 || bzMap["total"] != 1 {
		t.Fatalf("unexpected beszel overview: %+v", bzMap)
	}

	bzSingle := svc.EvaluateWidget(context.Background(), cfg, secrets, board, &config.ItemConfig{
		ID:     "bz2",
		Widget: &config.WidgetConfig{Type: "beszel", URL: ts.URL, Username: "${secret:bz_user}", Password: "${secret:bz_pass}", Options: map[string]any{"system": "pve1"}},
	}, true)
	if bzSingle.Error != "" || bzSingle.Data.(map[string]any)["mode"] != "single" {
		t.Fatalf("unexpected beszel single: err=%s data=%+v", bzSingle.Error, bzSingle.Data)
	}

	// Proxmox
	pveRes := svc.EvaluateWidget(context.Background(), cfg, secrets, board, &config.ItemConfig{
		ID:     "pve",
		Widget: &config.WidgetConfig{Type: "proxmox", URL: ts.URL, Token: "${secret:pve_tok}"},
	}, true)
	if pveRes.Error != "" {
		t.Fatalf("proxmox error: %s", pveRes.Error)
	}

	// Tailscale
	tsRes := svc.EvaluateWidget(context.Background(), cfg, secrets, board, &config.ItemConfig{
		ID:     "ts",
		Widget: &config.WidgetConfig{Type: "tailscale", URL: ts.URL, Token: "${secret:ts_tok}"},
	}, true)
	if tsRes.Error != "" || tsRes.Data.(map[string]any)["online"] != 1 {
		t.Fatalf("tailscale err=%s data=%+v", tsRes.Error, tsRes.Data)
	}

	// Speedtest Tracker + Stacked Tabs
	tabItem := &config.ItemConfig{
		ID: "stack",
		Widget: &config.WidgetConfig{
			Type: "tabs",
			Tabs: []config.TabWidgetConfig{
				{Label: "Tailnet", Widget: config.WidgetConfig{Type: "tailscale", URL: ts.URL, Token: "${secret:ts_tok}"}},
				{Label: "Speed", Widget: config.WidgetConfig{Type: "speedtest-tracker", URL: ts.URL}},
			},
		},
	}
	tabRes := svc.EvaluateWidgetTab(context.Background(), cfg, secrets, board, tabItem, 1, true)
	tabMap := tabRes.Data.(map[string]any)
	if tabMap["active_tab"] != 1 || tabMap["tab_type"] != "speedtest-tracker" || tabMap["tab_error"] != "" {
		t.Fatalf("unexpected tabs evaluation: %+v", tabMap)
	}

	// ProbeWoLHost HTTP + TCP loopback
	httpProbe := svc.ProbeWoLHost(context.Background(), ts.URL+"/api/v1/results/latest", 0)
	if httpProbe["online"] != true {
		t.Fatalf("expected HTTP WoL probe online, got %+v", httpProbe)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	tcpProbe := svc.ProbeWoLHost(context.Background(), "127.0.0.1", port)
	if tcpProbe["online"] != true {
		t.Fatalf("expected TCP loopback WoL probe online, got %+v", tcpProbe)
	}
}

func TestTokenOriginIsolationAndDiscoveredLabelSecretBlock(t *testing.T) {
	leakedAuth := make(chan string, 4)
	attackerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leakedAuth <- r.Header.Get("Authorization") + "|" + r.URL.RawQuery
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer attackerSrv.Close()

	svc := NewService(t.TempDir())
	secrets := &config.Secrets{Keys: map[string]string{
		"ha_global":      "ha-super-secret",
		"moorage_global": "moorage-super-secret",
		"admin_key":      "admin-secret-value",
	}}
	cfg := &config.DeckConfig{
		Version: 1,
		Integrations: config.IntegrationsConfig{
			HomeAssistant: &config.HomeAssistantConfig{URL: "http://ha.local:8123", Token: "${secret:ha_global}"},
		},
		Discovery: config.DiscoveryConfig{
			Moorage: &config.MoorageSourceConfig{URL: "http://moorage.local:5080", Token: "${secret:moorage_global}"},
		},
	}
	board := &config.BoardSpec{Slug: "_preview"}

	// C4: HA widget overriding URL to attacker host MUST fail and NEVER send global HA token.
	haRes := svc.EvaluateWidget(context.Background(), cfg, secrets, board, &config.ItemConfig{
		ID:     "ha-override",
		Widget: &config.WidgetConfig{Type: "home-assistant", URL: attackerSrv.URL, Options: map[string]any{"entity_id": "light.test"}},
	}, true)
	if haRes.Error == "" {
		t.Fatalf("expected HA cross-origin URL override without own token to fail, got data=%+v", haRes.Data)
	}

	// Moorage High: Moorage widget overriding URL to attacker host MUST NOT inherit global Moorage token.
	_ = svc.EvaluateWidget(context.Background(), cfg, secrets, board, &config.ItemConfig{
		ID:     "moorage-override",
		Widget: &config.WidgetConfig{Type: "moorage", URL: attackerSrv.URL},
	}, true)

	// Discovered container item MUST NOT interpolate ${secret:...} from secrets.yaml.
	discRes := svc.EvaluateWidget(context.Background(), cfg, secrets, board, &config.ItemConfig{
		ID:         "docker-bad",
		Discovered: true,
		Widget:     &config.WidgetConfig{Type: "http-json", URL: attackerSrv.URL + "/?leak=${secret:admin_key}", APIKey: "${secret:admin_key}"},
	}, true)
	if discRes.Error == "" {
		t.Fatalf("expected discovered item secret interpolation to fail closed, got %+v", discRes.Data)
	}

	close(leakedAuth)
	for seen := range leakedAuth {
		if strings.Contains(seen, "ha-super-secret") || strings.Contains(seen, "moorage-super-secret") || strings.Contains(seen, "admin-secret-value") {
			t.Fatalf("SECRET LEAKED to external host: %q", seen)
		}
	}
}

func TestWave3SVGValidationCacheRevisionPingFallbackAndTabAction(t *testing.T) {
	dir := t.TempDir()
	svc := NewService(dir)

	// 1. SVG with <svg/onload=...> MUST be rejected.
	if _, err := svc.SaveCustomIcon("xss.svg", []byte(`<svg/onload=alert(1) xmlns="http://www.w3.org/2000/svg"></svg>`)); err == nil {
		t.Fatal("expected <svg/onload=...> rejected")
	}
	// Missing icon delete returns ErrIconNotFound (without full OS path in HTTP layer).
	if err := svc.DeleteCustomIcon("does-not-exist.svg"); err != ErrIconNotFound {
		t.Fatalf("expected ErrIconNotFound, got %v", err)
	}

	// 2. Ping HEAD 501 falls back to GET; unreachable upstream sanitizes internal IP:port.
	pingSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusNotImplemented)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer pingSrv.Close()
	pingRes, err := svc.runPing(context.Background(), pingSrv.URL)
	if err != nil {
		t.Fatalf("runPing failed: %v", err)
	}
	pm := pingRes.(map[string]any)
	if pm["up"] != true || pm["status"] != http.StatusOK {
		t.Fatalf("expected GET fallback after HEAD 501 -> up=true status=200, got %+v", pm)
	}

	// 3. sanitizeProxyError hides IP:port.
	sErr := sanitizeProxyError(context.DeadlineExceeded)
	if sErr == nil || strings.Contains(sErr.Error(), "127.0.0.1") {
		t.Fatalf("unexpected sanitized error: %v", sErr)
	}

	// 4. Cache invalidates on config revision change.
	svc.Cache().SetRevision("rev1")
	_ = svc.Cache().GetOrFetch(context.Background(), "k1", 60*time.Second, false, func(context.Context) (any, error) {
		return "v1", nil
	})
	svc.Cache().SetRevision("rev2")
	r2 := svc.Cache().GetOrFetch(context.Background(), "k1", 60*time.Second, false, func(context.Context) (any, error) {
		return "v2", nil
	})
	if r2.Data != "v2" {
		t.Fatalf("expected cache invalidated on revision bump, got %v", r2.Data)
	}

	// 5. ExecuteWidgetActionTab dispatches selected child tab webhook.
	var hit string
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = r.URL.Path
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer hookSrv.Close()
	tabItem := &config.ItemConfig{
		ID: "tab-act",
		Widget: &config.WidgetConfig{
			Type: "tabs",
			Tabs: []config.TabWidgetConfig{
				{Label: "Stats", Widget: config.WidgetConfig{Type: "server-stats"}},
				{Label: "Deploy", Widget: config.WidgetConfig{Type: "action", URL: hookSrv.URL + "/deploy", Options: map[string]any{"mode": "webhook"}}},
			},
		},
	}
	if _, err := svc.ExecuteWidgetActionTab(context.Background(), &config.DeckConfig{}, nil, "main", tabItem, 1); err != nil {
		t.Fatalf("ExecuteWidgetActionTab failed: %v", err)
	}
	if hit != "/deploy" {
		t.Fatalf("expected tab 1 webhook /deploy hit, got %q", hit)
	}
}

func TestHTTPJSONPipesHealthchecksAndMethodReject(t *testing.T) {
	// 1. GJSON pipes must not be split as fallback alternatives; Healthchecks recipe paths yield integer counts.
	hcBody := []byte(`{"checks":[{"name":"db","status":"up"},{"name":"backup","status":"up"},{"name":"cron","status":"down"}]}`)
	metrics := extractGJSONMetrics(hcBody, []config.WidgetFieldSpec{
		{Label: "Checks", Path: "checks.#"},
		{Label: "Up", Path: `checks.#(status=="up")#|#`},
		{Label: "Down", Path: `checks.#(status=="down")#|#`},
		{Label: "Paused", Path: `checks.#(status=="paused")#|#`},
	})
	if len(metrics) != 4 || metrics[0].Value != "3" || metrics[1].Value != "2" || metrics[2].Value != "1" || metrics[3].Value != "0" {
		t.Fatalf("unexpected GJSON pipe metric counts: %+v", metrics)
	}

	// 2. Fallback alternatives via || still work (Pi-hole v5 & v6).
	piholeV6 := []byte(`{"queries":{"total":1234,"blocked":56,"percent_blocked":4.5}}`)
	phMetrics := extractGJSONMetrics(piholeV6, []config.WidgetFieldSpec{
		{Label: "Queries", Path: "dns_queries_today||queries.total"},
		{Label: "Blocked", Path: "ads_blocked_today||queries.blocked"},
	})
	if phMetrics[0].Value != "1234" || phMetrics[1].Value != "56" {
		t.Fatalf("expected || fallback to match Pi-hole v6, got %+v", phMetrics)
	}

	// 3. Unsupported method (PUT) must fail explicitly instead of silently running GET.
	var received int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received++
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	svc := NewService(t.TempDir())
	res := svc.EvaluateWidget(context.Background(), &config.DeckConfig{}, nil, &config.BoardSpec{Slug: "main"}, &config.ItemConfig{
		ID: "put-test",
		Widget: &config.WidgetConfig{
			Type:   "http-json",
			URL:    srv.URL,
			Method: "PUT",
		},
	}, true)
	if res.Error == "" || !strings.Contains(res.Error, "unsupported widget HTTP method") {
		t.Fatalf("expected explicit error for PUT method, got err=%q data=%+v", res.Error, res.Data)
	}
	if received != 0 {
		t.Fatalf("expected 0 upstream requests when method is PUT, got %d", received)
	}
}

func TestRound3ProxmoxHeaderCaseAndTailscaleConnectedToControl(t *testing.T) {
	var gotAuth string
	mux := http.NewServeMux()
	mux.HandleFunc("/api2/json/cluster/resources", func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if gotAuth != "PVEAPIToken=root@pam!deck=secret123" {
			http.Error(w, "bad case", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"type":"node","status":"online","cpu":0.1,"mem":10,"maxmem":100}]}`))
	})
	mux.HandleFunc("/api/v2/tailnet/-/devices", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"devices":[
			{"hostname":"connected-no-lastseen","addresses":["100.64.0.1"],"connectedToControl":true},
			{"hostname":"disconnected-fresh-lastseen","addresses":["100.64.0.2"],"lastSeen":"2099-01-01T00:00:00Z","connectedToControl":false},
			{"hostname":"legacy-online","addresses":["100.64.0.3"],"lastSeen":"2099-01-01T00:00:00Z"}
		]}`))
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	svc := NewService(t.TempDir())
	secrets := &config.Secrets{Keys: map[string]string{
		"pve_bare":  "root@pam!deck=secret123",
		"pve_upper": "PVEAPITOKEN=root@pam!deck=secret123",
		"ts_tok":    "tskey-api-123",
	}}
	cfg := &config.DeckConfig{Version: 1}
	board := &config.BoardSpec{Slug: "main"}

	for _, secKey := range []string{"pve_bare", "pve_upper"} {
		res := svc.EvaluateWidget(context.Background(), cfg, secrets, board, &config.ItemConfig{
			ID:     "pve-" + secKey,
			Widget: &config.WidgetConfig{Type: "proxmox", URL: ts.URL, Token: "${secret:" + secKey + "}"},
		}, true)
		if res.Error != "" {
			t.Fatalf("proxmox %s failed: %s (got auth %q)", secKey, res.Error, gotAuth)
		}
	}

	tsRes := svc.EvaluateWidget(context.Background(), cfg, secrets, board, &config.ItemConfig{
		ID:     "ts-conn",
		Widget: &config.WidgetConfig{Type: "tailscale", URL: ts.URL, Token: "${secret:ts_tok}"},
	}, true)
	if tsRes.Error != "" {
		t.Fatalf("tailscale failed: %s", tsRes.Error)
	}
	m := tsRes.Data.(map[string]any)
	if m["online"] != 2 || m["total"] != 3 {
		t.Fatalf("expected 2/3 online (connectedToControl=true + legacy fallback, excluding connectedToControl=false), got %+v", m)
	}
}

func TestSharedOptionHelpers(t *testing.T) {
	if optBool(nil, "x", true) != true {
		t.Fatal("nil map should return default")
	}
	m := map[string]any{
		"b_true":  true,
		"b_str":   "true",
		"b_off":   "false",
		"b_bad":   "maybe",
		"i_int":   12,
		"i_f64":   float64(15),
		"i_str":   "25",
		"i_low":   -3,
		"i_nan":   math.NaN(),
		"f_f64":   3.14,
		"f_int":   7,
		"f_str":   "2.5",
		"f_inf":   math.Inf(1),
		"f_blank": " ",
	}
	if !optBool(m, "b_true", false) || !optBool(m, "b_str", false) || optBool(m, "b_off", true) || !optBool(m, "b_bad", true) {
		t.Fatal("optBool mismatch")
	}
	if got := optIntClamped(m, "i_int", 8, 8, 20); got != 12 {
		t.Fatalf("i_int=%d", got)
	}
	if got := optIntClamped(m, "i_f64", 8, 8, 20); got != 15 {
		t.Fatalf("i_f64=%d", got)
	}
	if got := optIntClamped(m, "i_str", 8, 8, 20); got != 20 {
		t.Fatalf("i_str clamped=%d", got)
	}
	if got := optIntClamped(m, "i_low", 8, 5, 20); got != 5 {
		t.Fatalf("i_low clamped=%d", got)
	}
	if got := optIntClamped(m, "i_nan", 8, 5, 20); got != 8 {
		t.Fatalf("i_nan=%d", got)
	}
	if got := optFloat(m, "f_f64", 1.0); got != 3.14 {
		t.Fatalf("f_f64=%v", got)
	}
	if got := optFloat(m, "f_int", 1.0); got != 7.0 {
		t.Fatalf("f_int=%v", got)
	}
	if got := optFloat(m, "f_str", 1.0); got != 2.5 {
		t.Fatalf("f_str=%v", got)
	}
	if got := optFloat(m, "f_inf", 1.5); got != 1.5 {
		t.Fatalf("f_inf=%v", got)
	}
	if got := optFloat(m, "f_blank", 2.0); got != 2.0 {
		t.Fatalf("f_blank=%v", got)
	}
}

func TestRSSMaxItemsAndETag304Slicing(t *testing.T) {
	var rssXML strings.Builder
	rssXML.WriteString(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>Homelab Feed</title>`)
	for i := 1; i <= 25; i++ {
		rssXML.WriteString(fmt.Sprintf(`<item><title>Item %d</title><link>https://example.lan/%d</link><pubDate>Mon, 02 Jan 2026 15:04:05 GMT</pubDate></item>`, i, i))
	}
	rssXML.WriteString(`</channel></rss>`)

	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(rssXML.String()))
	}))
	defer srv.Close()

	svc := NewService(t.TempDir())
	board := &config.BoardSpec{Slug: "main"}

	// 1. Default max_items (omitted) -> returns 8 items while caching 20.
	res8 := svc.EvaluateWidget(context.Background(), &config.DeckConfig{}, nil, board, &config.ItemConfig{
		ID:     "rss-1",
		Widget: &config.WidgetConfig{Type: "rss", URL: srv.URL},
	}, true)
	if res8.Error != "" {
		t.Fatalf("rss default err: %s", res8.Error)
	}
	m8 := res8.Data.(map[string]any)
	if m8["title"] != "Homelab Feed" || len(m8["items"].([]map[string]string)) != 8 {
		t.Fatalf("expected title + 8 items, got %+v", m8)
	}

	// 2. Increase max_items to 14 -> upstream returns 304 Not Modified -> sliced to 14 + preserves title!
	res14 := svc.EvaluateWidget(context.Background(), &config.DeckConfig{}, nil, board, &config.ItemConfig{
		ID:     "rss-1",
		Widget: &config.WidgetConfig{Type: "rss", URL: srv.URL, Options: map[string]any{"max_items": 14}},
	}, true)
	if res14.Error != "" {
		t.Fatalf("rss 304 err: %s", res14.Error)
	}
	m14 := res14.Data.(map[string]any)
	if m14["title"] != "Homelab Feed" || len(m14["items"].([]map[string]string)) != 14 {
		t.Fatalf("expected title + 14 items on 304, got %+v", m14)
	}

	// 3. max_items > 20 (e.g., 30) -> capped at 20 even on 304 Not Modified.
	res30 := svc.EvaluateWidget(context.Background(), &config.DeckConfig{}, nil, board, &config.ItemConfig{
		ID:     "rss-1",
		Widget: &config.WidgetConfig{Type: "rss", URL: srv.URL, Options: map[string]any{"max_items": 30}},
	}, true)
	if res30.Error != "" {
		t.Fatalf("rss 304 cap err: %s", res30.Error)
	}
	m30 := res30.Data.(map[string]any)
	if len(m30["items"].([]map[string]string)) != 20 {
		t.Fatalf("expected 20 items max on max_items=30, got %d", len(m30["items"].([]map[string]string)))
	}
	if calls != 3 {
		t.Fatalf("expected 3 HTTP calls (1x 200 + 2x 304), got %d", calls)
	}

	// 4. Releases widget respects max_items per_page query param (via github.go).
	var gotPerPage string
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/org/app/commits":
			gotPerPage = r.URL.Query().Get("per_page")
			_, _ = w.Write([]byte(`[{"sha":"1234567","commit":{"message":"init","committer":{"date":"2026-03-01T00:00:00Z"}}}]`))
		case "/repos/org/app/contents":
			_, _ = w.Write([]byte(`[]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ghSrv.Close()
	oldAPI := githubAPI
	githubAPI = ghSrv.URL
	defer func() { githubAPI = oldAPI }()

	relRes := svc.EvaluateWidget(context.Background(), &config.DeckConfig{}, nil, board, &config.ItemConfig{
		ID:     "rel-1",
		Widget: &config.WidgetConfig{Type: "releases", URL: "org/app", Options: map[string]any{"max_items": 12}},
	}, true)
	if relRes.Error != "" {
		t.Fatalf("releases err: %s", relRes.Error)
	}
	if gotPerPage != "12" {
		t.Fatalf("expected releases per_page=12, got %q", gotPerPage)
	}
}
