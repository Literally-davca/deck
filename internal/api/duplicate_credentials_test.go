package api

import (
	"encoding/json"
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

// A duplicated tile gets its source's sign-in when an admin saves it, never when an editor does,
// and the sign-in list carries references only.
func TestDuplicateTileCredentials(t *testing.T) {
	const yaml = `version: 1
auth:
  mode: edit-only
  trusted_proxies: ["127.0.0.1/32"]
  forward_auth_user_header: X-User
  forward_auth_groups_header: X-Groups
  groups:
    admins: ["admins"]
    editors: ["editors"]
groups:
  - name: A
    items:
      - id: hub
        name: Hub
        widget:
          type: beszel
          url: http://hub:8090
          username: ${secret:hub_user}
          password: ${secret:hub_pass}
      - id: old
        name: Old
        widget:
          type: pihole
          url: http://pi
          api_key: written-in-clear
`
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
		req.Header.Set("X-User", group+"-user")
		req.Header.Set("X-Groups", group)
		req.Header.Set("X-Deck-CSRF", "tok123")
		req.AddCookie(&http.Cookie{Name: "deck_csrf", Value: "tok123"})
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	list := do("admins", "GET", "/api/admin/credentials", "")
	if list.Code != 200 || !strings.Contains(list.Body.String(), "${secret:hub_pass}") || strings.Contains(list.Body.String(), "written-in-clear") {
		t.Fatalf("sign-in list: %d %s", list.Code, list.Body.String())
	}
	if rec := do("editors", "GET", "/api/admin/credentials", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("editors must not see sign-ins: %d", rec.Code)
	}

	save := func(group, copyID string) *config.WidgetConfig {
		widget := func(url string) map[string]any { return map[string]any{"type": "beszel", "url": url} }
		items := []map[string]any{
			{"id": "hub", "name": "Hub", "widget": widget("http://hub:8090")},
			{"id": copyID, "name": copyID, "copy_from": "hub", "widget": widget("http://other:8090")},
		}
		body, _ := json.Marshal(map[string]any{
			"revision": cfgMgr.Snapshot().Revision,
			"groups":   []map[string]any{{"name": "A", "items": items}},
		})
		if rec := do(group, "PUT", "/api/boards/main/layout", string(body)); rec.Code != 200 {
			t.Fatalf("%s save: %d %s", group, rec.Code, rec.Body.String())
		}
		for _, it := range cfgMgr.Snapshot().Config.EffectiveBoards()[0].Groups[0].Items {
			if it.ID == copyID {
				return it.Widget
			}
		}
		t.Fatalf("copy %s not saved", copyID)
		return nil
	}

	if w := save("admins", "hub-copy"); w.Username != "${secret:hub_user}" || w.Password != "${secret:hub_pass}" {
		t.Fatalf("admin copy lost the sign-in: %+v", w)
	}
	if w := save("editors", "hub-copy2"); w.Username != "" || w.Password != "" {
		t.Fatalf("editor copy took the sign-in: %+v", w)
	}
}
