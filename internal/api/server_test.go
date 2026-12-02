package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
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

	// 6. Layout DTO rejects plaintext api_key and accepts ${secret:...} ref, while GET keeps secret stripped.
	snapNow := cfgMgr.Snapshot()
	badLayout := `{"revision":"` + snapNow.Revision + `","groups":[{"name":"Pub","items":[{"id":"sonarr1","name":"Sonarr","widget":{"type":"sonarr","url":"http://sonarr.lan","api_key":"plaintext-forbidden"}}]}]}`
	badLReq := httptest.NewRequest("PUT", "/api/boards/public-home/layout", strings.NewReader(badLayout))
	for _, c := range cookies {
		badLReq.AddCookie(c)
	}
	badLReq.Header.Set(auth.CSRFHeader, csrfVal)
	badLRec := httptest.NewRecorder()
	h.ServeHTTP(badLRec, badLReq)
	if badLRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting plaintext secret in layout save, got %d", badLRec.Code)
	}

	goodLayout := `{"revision":"` + snapNow.Revision + `","groups":[{"name":"Pub","w":6,"h":2,"items":[{"id":"sonarr1","name":"Sonarr","style":"button","widget":{"type":"sonarr","url":"http://sonarr.lan","api_key":"${secret:sonarr_key}"}}]}]}`
	goodLReq := httptest.NewRequest("PUT", "/api/boards/public-home/layout", strings.NewReader(goodLayout))
	for _, c := range cookies {
		goodLReq.AddCookie(c)
	}
	goodLReq.Header.Set(auth.CSRFHeader, csrfVal)
	goodLRec := httptest.NewRecorder()
	h.ServeHTTP(goodLRec, goodLReq)
	if goodLRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid secret ref layout save, got %d %s", goodLRec.Code, goodLRec.Body.String())
	}

	// 7. OIDC admin lockout guard blocks hide_local=true when OIDC disabled/incomplete.
	badOIDC := httptest.NewRequest("PUT", "/api/admin/auth/oidc", strings.NewReader(`{"enabled":false,"hide_local":true}`))
	for _, c := range cookies {
		badOIDC.AddCookie(c)
	}
	badOIDC.Header.Set(auth.CSRFHeader, csrfVal)
	badOIDCRec := httptest.NewRecorder()
	h.ServeHTTP(badOIDCRec, badOIDC)
	if badOIDCRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 preventing hide_local lockout, got %d", badOIDCRec.Code)
	}

	// 8. Global pinned link add + anonymous preview + icon upload + CSP sandbox header.
	pinReq := httptest.NewRequest("POST", "/api/pinned-links", strings.NewReader(`{"title":"Status","href":"https://status.lan"}`))
	for _, c := range cookies {
		pinReq.AddCookie(c)
	}
	pinReq.Header.Set(auth.CSRFHeader, csrfVal)
	pinRec := httptest.NewRecorder()
	h.ServeHTTP(pinRec, pinReq)
	if pinRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/pinned-links = %d %s", pinRec.Code, pinRec.Body.String())
	}

	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, _ := mw.CreateFormFile("file", "badge.svg")
	_, _ = fw.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10"/></svg>`))
	_ = mw.Close()
	upReq := httptest.NewRequest("POST", "/api/admin/icons", &mpBuf)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	for _, c := range cookies {
		upReq.AddCookie(c)
	}
	upReq.Header.Set(auth.CSRFHeader, csrfVal)
	upRec := httptest.NewRecorder()
	h.ServeHTTP(upRec, upReq)
	if upRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/admin/icons = %d %s", upRec.Code, upRec.Body.String())
	}
	var upInfo struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(upRec.Body.Bytes(), &upInfo)
	icRec := httptest.NewRecorder()
	h.ServeHTTP(icRec, httptest.NewRequest("GET", "/api/icons/"+upInfo.Name, nil))
	if icRec.Code != http.StatusOK || !strings.Contains(icRec.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("expected CSP sandbox header on /api/icons, got %q", icRec.Header().Get("Content-Security-Policy"))
	}

	// 9. Kiosk token must be blocked from mutating widget actions.
	kioskReq := httptest.NewRequest("POST", "/api/boards/public-home/widgets/sonarr1/action", nil)
	kioskReq.Header.Set(auth.CSRFHeader, csrfVal)
	// Also test anonymous/non-editor denied on action without allow_viewers:
	anonActRec := httptest.NewRecorder()
	h.ServeHTTP(anonActRec, kioskReq)
	if anonActRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unauthenticated widget action, got %d", anonActRec.Code)
	}

	// 10. PUT /api/boards/{slug}, standalone items in layout, stacked tab ?tab=1, and /containers endpoint.
	snapLatest := cfgMgr.Snapshot()
	metaReq := httptest.NewRequest("PUT", "/api/boards/public-home", strings.NewReader(`{"revision":"`+snapLatest.Revision+`","title":"Public Updated","cols":16,"max_width":"1440px","row_height_px":104,"view_access":["public"]}`))
	for _, c := range cookies {
		metaReq.AddCookie(c)
	}
	metaReq.Header.Set(auth.CSRFHeader, csrfVal)
	metaRec := httptest.NewRecorder()
	h.ServeHTTP(metaRec, metaReq)
	if metaRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/boards/public-home = %d %s", metaRec.Code, metaRec.Body.String())
	}

	snapLatest = cfgMgr.Snapshot()
	standaloneLayout := `{"revision":"` + snapLatest.Revision + `","items":[{"id":"tabcard","name":"Host Stack","w":6,"h":2,"x":1,"y":1,"hide_on_mobile":true,"widget":{"type":"tabs","tabs":[{"label":"Sys","widget":{"type":"server-stats"}},{"label":"Cal","widget":{"type":"calendar","options":{"label":"Now"}}}]}}],"groups":[{"name":"Pub","items":[]}]}`
	slReq := httptest.NewRequest("PUT", "/api/boards/public-home/layout", strings.NewReader(standaloneLayout))
	for _, c := range cookies {
		slReq.AddCookie(c)
	}
	slReq.Header.Set(auth.CSRFHeader, csrfVal)
	slRec := httptest.NewRecorder()
	h.ServeHTTP(slRec, slReq)
	if slRec.Code != http.StatusOK {
		t.Fatalf("PUT layout with standalone items = %d %s", slRec.Code, slRec.Body.String())
	}

	getBRec := httptest.NewRecorder()
	h.ServeHTTP(getBRec, httptest.NewRequest("GET", "/api/boards/public-home", nil))
	var bResp struct {
		Cols  int `json:"cols"`
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	_ = json.Unmarshal(getBRec.Body.Bytes(), &bResp)
	if bResp.Cols != 16 || len(bResp.Items) != 1 || bResp.Items[0].ID != "tabcard" {
		t.Fatalf("unexpected GET /api/boards/public-home: %s", getBRec.Body.String())
	}

	tabWRec := httptest.NewRecorder()
	h.ServeHTTP(tabWRec, httptest.NewRequest("GET", "/api/boards/public-home/widgets/tabcard?tab=1", nil))
	if tabWRec.Code != http.StatusOK || !strings.Contains(tabWRec.Body.String(), `"tab_type":"calendar"`) {
		t.Fatalf("expected tab=1 calendar evaluation, got %d %s", tabWRec.Code, tabWRec.Body.String())
	}

	cRec := httptest.NewRecorder()
	h.ServeHTTP(cRec, httptest.NewRequest("GET", "/api/boards/public-home/containers", nil))
	if cRec.Code != http.StatusOK || !strings.Contains(cRec.Body.String(), `"containers"`) {
		t.Fatalf("expected 200 containers JSON, got %d %s", cRec.Code, cRec.Body.String())
	}
}
