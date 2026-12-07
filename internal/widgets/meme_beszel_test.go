package widgets

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deck/internal/config"
)

// A browser only reloads an <img> whose address changed.
func TestNextMemeChangesImageAddress(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "memes"), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a.png", "b.png"} {
		if err := os.WriteFile(filepath.Join(dir, "memes", n), []byte("\x89PNG\r\n\x1a\n"+n), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	m := NewMemeService(dir, NewEngineCache(0))
	w := &config.WidgetConfig{Type: "meme", Source: "local", Cadence: "daily"}

	first, ok1 := m.GetActive(context.Background(), "main", "m", w, false).Data.(MemeEntry)
	next, _ := m.Next(context.Background(), "main", "m", w)
	second, ok2 := next.Data.(MemeEntry)
	if !ok1 || !ok2 {
		t.Fatalf("no meme: %+v", next)
	}
	if first.Title == second.Title || first.ImageURL == second.ImageURL {
		t.Fatalf("expected a different meme and address, got %q %q then %q %q", first.Title, first.ImageURL, second.Title, second.ImageURL)
	}
}

// The superuser fallback must not hide why a normal account was refused.
func TestBeszelReportsWhyTheAccountWasRefused(t *testing.T) {
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/users/") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer hub.Close()

	s := &Service{cache: NewEngineCache(0)}
	_, err := s.getBeszelToken(context.Background(), hub.URL, "me@example.com", "nope", true)
	if err == nil || !strings.Contains(err.Error(), "wrong email or password") {
		t.Fatalf("got %v", err)
	}
}

func TestMemeVersionAdvancesOnAFrozenClock(t *testing.T) {
	at := time.Now()
	if memeImageURL("main", "m", "d", at) == memeImageURL("main", "m", "d", at) {
		t.Fatal("two fetches within one clock tick share an image address")
	}
}
