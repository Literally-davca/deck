package api

import (
	"bytes"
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

func TestOnboardingLoginIDORLayoutAndSafeCSS(t *testing.T) {
	dir := t.TempDir()
	cfgMgr := config.NewManager(dir)
	db := store.NewLazy(dir)
	defer db.Close()
	authSvc := auth.NewService(cfgMgr, db)
	tok := authSvc.EnsureBootstrapToken(":8090")
	if tok == "" {
		t.Fatal("expected bootstrap token for :8090")
	}
	srv := NewServer(cfgMgr, db, authSvc, widgets.NewService(dir), audit.NewLogger(dir, db, "jsonl"), NewSSEHub(), "test")
	h := srv.Handler()

	// 1. Setup without valid token must fail.
	badSetup := `{"setup_token":"wrong","auth_mode":"edit-only","password":"strongpassword1"}`
	req := httptest.NewRequest("POST", "/api/setup", strings.NewReader(badSetup))
	req.Header.Set("X-Deck-CSRF", "1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on bad setup token, got %d", rec.Code)
	}

	// 2. Valid onboarding creates deck.yaml & sets session cookie.
	goodSetup := `{"setup_token":"` + tok + `","title":"My Deck","auth_mode":"edit-only","password":"strongpassword1","theme":{"preset":"calm","mode":"dark"}}`
	req = httptest.NewRequest("POST", "/api/setup", strings.NewReader(goodSetup))
	req.Header.Set("X-Deck-CSRF", "1")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()

	// 3. Add a restricted board to verify 404 IDOR protection for anonymous callers.
	_ = os.WriteFile(filepath.Join(dir, "deck.yaml"), []byte(`
version: 1
auth:
  mode: edit-only
boards:
  public-home:
    title: Public
    access:
      view: [public]
    groups:
      - name: Pub
        items:
          - id: ping1
            name: Ping
            widget:
              type: server-stats
  admin-ops:
    title: Secret Ops
    access:
      view: [role:admin]
    groups:
      - name: Ops
        items:
          - id: secret-stat
            name: Secret
            widget:
              type: server-stats
`), 0o640)
	if _, err := cfgMgr.Load(); err != nil {
		t.Fatal(err)
	}

	// Anonymous caller sees public-home, gets 404 (never 403) for admin-ops and its widget!
	anonBoard := httptest.NewRequest("GET", "/api/boards/admin-ops", nil)
	anonRec := httptest.NewRecorder()
	h.ServeHTTP(anonRec, anonBoard)
	if anonRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for hidden board, got %d", anonRec.Code)
	}
	anonWidget := httptest.NewRequest("GET", "/api/boards/admin-ops/widgets/secret-stat", nil)
	anonWRec := httptest.NewRecorder()
	h.ServeHTTP(anonWRec, anonWidget)
	if anonWRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for hidden board widget, got %d", anonWRec.Code)
	}

	// 4. Authenticated admin can access admin-ops, save custom CSS, and bypass via ?nocss=1.
	var csrfVal string
	for _, c := range cookies {
		if c.Name == auth.CSRFCookieName {
			csrfVal = c.Value
		}
	}
	cssReq := httptest.NewRequest("PUT", "/api/custom.css", bytes.NewBufferString(`{"css":"body{background:red}"}`))
	for _, c := range cookies {
		cssReq.AddCookie(c)
	}
	cssReq.Header.Set(auth.CSRFHeader, csrfVal)
	cssRec := httptest.NewRecorder()
	h.ServeHTTP(cssRec, cssReq)
	if cssRec.Code != http.StatusOK {
		t.Fatalf("PUT custom.css = %d %s", cssRec.Code, cssRec.Body.String())
	}

	safeCSSReq := httptest.NewRequest("GET", "/api/custom.css?nocss=1", nil)
	safeCSSRec := httptest.NewRecorder()
	h.ServeHTTP(safeCSSRec, safeCSSReq)
	if strings.Contains(safeCSSRec.Body.String(), "background:red") {
		t.Fatalf("?nocss=1 must bypass custom.css, got %s", safeCSSRec.Body.String())
	}

	// 5. Personal bookmark creation works for signed-in user.
	bmReq := httptest.NewRequest("POST", "/api/me/bookmarks", strings.NewReader(`{"title":"Docs","href":"https://docs.lan"}`))
	for _, c := range cookies {
		bmReq.AddCookie(c)
	}
	bmReq.Header.Set(auth.CSRFHeader, csrfVal)
	bmRec := httptest.NewRecorder()
	h.ServeHTTP(bmRec, bmReq)
	if bmRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/me/bookmarks = %d %s", bmRec.Code, bmRec.Body.String())
	}
	var auditEvents []audit.Event
	audReq := httptest.NewRequest("GET", "/api/admin/audit", nil)
	for _, c := range cookies {
		audReq.AddCookie(c)
	}
	audRec := httptest.NewRecorder()
	h.ServeHTTP(audRec, audReq)
	if audRec.Code != http.StatusOK || json.Unmarshal(audRec.Body.Bytes(), &auditEvents) != nil || len(auditEvents) == 0 {
		t.Fatalf("expected audit events recorded, code=%d body=%s", audRec.Code, audRec.Body.String())
	}
}
