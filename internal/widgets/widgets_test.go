package widgets

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
