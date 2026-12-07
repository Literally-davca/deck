package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"deck/internal/audit"
	"deck/internal/auth"
	"deck/internal/config"
	"deck/internal/store"
	"deck/internal/widgets"
)

func TestBoardEditAccessAndContainerListPermissions(t *testing.T) {
	const head = `version: 1
auth:
  mode: edit-only
  trusted_proxies: ["127.0.0.1/32"]
  forward_auth_user_header: X-User
  forward_auth_groups_header: X-Groups
  groups:
    admins: ["admins"]
    editors: ["editors"]
`
	layouts := map[string]string{
		"single": head + "groups:\n  - name: A\n    items: []\n",
		"multi":  head + "boards:\n  main:\n    title: Main\n    groups: []\n  other:\n    title: Other\n    groups: []\n",
	}
	for name, yaml := range layouts {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "deck.yaml"), []byte(yaml), 0o640); err != nil {
				t.Fatal(err)
			}
			cfgMgr := config.NewManager(dir)
			if _, err := cfgMgr.Load(); err != nil {
				t.Fatalf("load config: %v", err)
			}
			db := store.NewLazy(dir)
			defer db.Close()
			h := NewServer(cfgMgr, db, auth.NewService(cfgMgr, db), widgets.NewService(dir), audit.NewLogger(dir, db, "jsonl"), NewSSEHub(), "test").Handler()

			do := func(group, method, path, body string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(method, path, strings.NewReader(body))
				req.RemoteAddr = "127.0.0.1:44444"
				if group != "" {
					req.Header.Set("X-User", group+"-user")
					req.Header.Set("X-Groups", group)
				}
				req.Header.Set("X-Deck-CSRF", "tok123")
				req.AddCookie(&http.Cookie{Name: "deck_csrf", Value: "tok123"})
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				return rec
			}
			put := func(group, rule string) *httptest.ResponseRecorder {
				return do(group, "PUT", "/api/boards/main", `{"revision":"`+cfgMgr.Snapshot().Revision+`","edit_access":`+rule+`}`)
			}

			if rec := put("admins", `["role:admin","role:editor"]`); rec.Code != http.StatusOK {
				t.Fatalf("admin sets edit_access: %d %s", rec.Code, rec.Body.String())
			}
			saved, err := os.ReadFile(filepath.Join(dir, "deck.yaml"))
			if err != nil || !strings.Contains(string(saved), "role:editor") {
				t.Fatalf("edit_access not written to YAML: %v\n%s", err, saved)
			}
			// An editor may edit this board now, but not decide who else may.
			if rec := put("editors", `["public"]`); rec.Code != http.StatusForbidden {
				t.Fatalf("editor changing edit_access: want 403, got %d %s", rec.Code, rec.Body.String())
			}
			if rec := do("editors", "GET", "/api/boards/main", ""); !strings.Contains(rec.Body.String(), `"edit_access":["role:admin","role:editor"]`) {
				t.Fatalf("editor should get edit_access: %s", rec.Body.String())
			}
			if rec := do("", "GET", "/api/boards/main", ""); !strings.Contains(rec.Body.String(), `"edit_access":null`) {
				t.Fatalf("anonymous must not get edit_access: %s", rec.Body.String())
			}

			// Kiosk hides the controls for everyone, so only an admin decides it.
			kiosk := func(group, value string) *httptest.ResponseRecorder {
				return do(group, "PUT", "/api/boards/main", `{"revision":"`+cfgMgr.Snapshot().Revision+`","title":"Main","kiosk":`+value+`}`)
			}
			if rec := kiosk("editors", "true"); rec.Code != http.StatusForbidden {
				t.Fatalf("editor turning kiosk on: want 403, got %d %s", rec.Code, rec.Body.String())
			}
			if rec := kiosk("editors", "false"); rec.Code != http.StatusOK {
				t.Fatalf("editor saving settings with unchanged kiosk: %d %s", rec.Code, rec.Body.String())
			}
			if rec := do("editors", "POST", "/api/boards", `{"revision":"`+cfgMgr.Snapshot().Revision+`","slug":"wall","title":"Wall","kiosk":true}`); rec.Code != http.StatusForbidden {
				t.Fatalf("editor creating a kiosk board: want 403, got %d %s", rec.Code, rec.Body.String())
			}
			if rec := kiosk("admins", "true"); rec.Code != http.StatusOK {
				t.Fatalf("admin turning kiosk on: %d %s", rec.Code, rec.Body.String())
			}
			if rec := kiosk("editors", "false"); rec.Code != http.StatusForbidden {
				t.Fatalf("editor turning kiosk off: want 403, got %d %s", rec.Code, rec.Body.String())
			}
			if rec := kiosk("admins", "false"); rec.Code != http.StatusOK {
				t.Fatalf("admin turning kiosk off: %d %s", rec.Code, rec.Body.String())
			}

			// Auto height is written, and gone again once switched off.
			for _, fit := range []string{"true", "false"} {
				body := `{"revision":"` + cfgMgr.Snapshot().Revision + `","groups":[{"name":"A","items":[{"id":"t1","name":"T","fit":` + fit + `}]}]}`
				if rec := do("admins", "PUT", "/api/boards/main/layout", body); rec.Code != http.StatusOK {
					t.Fatalf("layout save: %d %s", rec.Code, rec.Body.String())
				}
				saved, err := os.ReadFile(filepath.Join(dir, "deck.yaml"))
				if err != nil || strings.Contains(string(saved), "fit: true") != (fit == "true") {
					t.Fatalf("fit=%s not reflected in YAML: %v\n%s", fit, err, saved)
				}
			}

			if rec := do("", "GET", "/api/admin/discovery/containers", ""); rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
				t.Fatalf("anonymous container list: got %d %s", rec.Code, rec.Body.String())
			}
			if rec := do("editors", "GET", "/api/admin/discovery/containers", ""); rec.Code != http.StatusOK {
				t.Fatalf("editor container list: got %d %s", rec.Code, rec.Body.String())
			}
		})
	}
}
