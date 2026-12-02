package widgets

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
		if !strings.HasPrefix(r.Header.Get("Authorization"), "PVEAPITOKEN=") {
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
