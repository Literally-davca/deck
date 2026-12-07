package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"deck/internal/audit"
	"deck/internal/auth"
	"deck/internal/config"
	"deck/internal/store"
	"deck/internal/widgets"
)

func setupTestServer(t *testing.T, deckYAML string, secrets *config.Secrets) (*config.Manager, *store.DB, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "deck.yaml"), []byte(deckYAML), 0o640); err != nil {
		t.Fatal(err)
	}
	if secrets != nil {
		if err := config.SaveSecrets(dir, secrets); err != nil {
			t.Fatal(err)
		}
	}
	cfgMgr := config.NewManager(dir)
	if _, err := cfgMgr.Load(); err != nil {
		t.Fatalf("load config: %v", err)
	}
	db := store.NewLazy(dir)
	t.Cleanup(func() { _ = db.Close() })
	authSvc := auth.NewService(cfgMgr, db)
	srv := NewServer(cfgMgr, db, authSvc, widgets.NewService(dir), audit.NewLogger(dir, db, "off"), NewSSEHub(), "test")
	return cfgMgr, db, srv.Handler()
}

func doForwardAuthReq(h http.Handler, user, groups, method, path, body string, withCSRF bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:44444"
	if user != "" {
		req.Header.Set("X-User", user)
	}
	if groups != "" {
		req.Header.Set("X-Groups", groups)
	}
	if withCSRF {
		req.Header.Set(auth.CSRFHeader, "tok123")
		req.AddCookie(&http.Cookie{Name: auth.CSRFCookieName, Value: "tok123"})
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHARoomAPIActionIDORTabsAllowViewersKioskAndCSRF(t *testing.T) {
	var mu sync.Mutex
	lightState := "off"
	fanState := "off"
	var postCount atomic.Int32

	haSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ha-room-tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost {
			postCount.Add(1)
			var payload struct {
				EntityID string `json:"entity_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&payload)
			mu.Lock()
			switch {
			case r.URL.Path == "/api/services/light/toggle" && payload.EntityID == "light.desk":
				if lightState == "off" {
					lightState = "on"
				} else {
					lightState = "off"
				}
			case r.URL.Path == "/api/services/fan/toggle" && payload.EntityID == "fan.office":
				if fanState == "off" {
					fanState = "on"
				} else {
					fanState = "off"
				}
			}
			mu.Unlock()
			_, _ = w.Write([]byte(`[]`))
			return
		}
		mu.Lock()
		ls, fs := lightState, fanState
		mu.Unlock()
		switch r.URL.Path {
		case "/api/states/light.desk":
			_ = json.NewEncoder(w).Encode(map[string]any{"entity_id": "light.desk", "state": ls})
		case "/api/states/sensor.temp":
			_ = json.NewEncoder(w).Encode(map[string]any{"entity_id": "sensor.temp", "state": "21.5"})
		case "/api/states/fan.office":
			_ = json.NewEncoder(w).Encode(map[string]any{"entity_id": "fan.office", "state": fs})
		default:
			http.NotFound(w, r)
		}
	}))
	defer haSrv.Close()

	kioskHash := "sha256:" + auth.HashKioskToken("kiosk-secret-1")
	deckYAML := `version: 1
auth:
  mode: edit-only
  trusted_proxies: ["127.0.0.1/32"]
  forward_auth_user_header: X-User
  forward_auth_groups_header: X-Groups
  groups:
    admins: ["admins"]
    editors: ["editors"]
integrations:
  home_assistant:
    url: ` + haSrv.URL + `
    token: "${secret:ha_tok}"
boards:
  main:
    title: Main
    kiosk_token: "` + kioskHash + `"
    access:
      view: ["public"]
      edit: ["group:editors"]
    groups:
      - name: Room
        items:
          - id: room-locked
            name: Locked Room
            widget:
              type: ha-room
              allow_viewers: false
              options:
                entities:
                  - entity_id: light.desk
                  - entity_id: sensor.temp
          - id: room-viewer
            name: Viewer Room
            widget:
              type: ha-room
              allow_viewers: true
              options:
                entities:
                  - entity_id: light.desk
                  - entity_id: sensor.temp
          - id: room-tabs
            name: Tabbed Room
            widget:
              type: tabs
              tabs:
                - label: Stats
                  widget:
                    type: server-stats
                - label: Office
                  widget:
                    type: ha-room
                    allow_viewers: true
                    options:
                      entities:
                        - entity_id: fan.office
                        - entity_id: sensor.temp
`
	_, _, h := setupTestServer(t, deckYAML, &config.Secrets{
		SessionKey: strings.Repeat("a", 64),
		Keys:       map[string]string{"ha_tok": "ha-room-tok"},
	})

	// 1. GET evaluates ha-room cleanly.
	getRec := doForwardAuthReq(h, "", "", "GET", "/api/boards/main/widgets/room-viewer", "", false)
	if getRec.Code != http.StatusOK || !strings.Contains(getRec.Body.String(), `"light.desk"`) {
		t.Fatalf("GET ha-room failed: %d %s", getRec.Code, getRec.Body.String())
	}

	// 2. CSRF enforcement: missing X-Deck-CSRF header -> 403.
	csrfRec := doForwardAuthReq(h, "ed1", "editors", "POST", "/api/boards/main/widgets/room-viewer/action", `{"entity_id":"light.desk"}`, false)
	if csrfRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF, got %d %s", csrfRec.Code, csrfRec.Body.String())
	}

	// 3. allow_viewers=false blocks viewer/anonymous, allows editor.
	denyViewer := doForwardAuthReq(h, "v1", "viewers", "POST", "/api/boards/main/widgets/room-locked/action", `{"entity_id":"light.desk"}`, true)
	if denyViewer.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for viewer when allow_viewers=false, got %d %s", denyViewer.Code, denyViewer.Body.String())
	}

	// 4. allow_viewers=true allows viewer to toggle listed light.desk.
	okViewer := doForwardAuthReq(h, "v1", "viewers", "POST", "/api/boards/main/widgets/room-viewer/action", `{"entity_id":"light.desk"}`, true)
	if okViewer.Code != http.StatusOK || !strings.Contains(okViewer.Body.String(), `"action":"light.toggle"`) {
		t.Fatalf("expected 200 on valid ha-room toggle, got %d %s", okViewer.Code, okViewer.Body.String())
	}

	// 5. ?tab=1 + body { tab: 0, entity_id: "fan.office" } -> ?tab=1 overrides body.Tab and passes entity_id.
	tabRec := doForwardAuthReq(h, "v1", "viewers", "POST", "/api/boards/main/widgets/room-tabs/action?tab=1", `{"tab":0,"entity_id":"fan.office"}`, true)
	if tabRec.Code != http.StatusOK || !strings.Contains(tabRec.Body.String(), `"action":"fan.toggle"`) {
		t.Fatalf("expected 200 on ?tab=1 + entity_id body combo, got %d %s", tabRec.Code, tabRec.Body.String())
	}

	// Verify tab cache refreshed on GET ?tab=1.
	tabGet := doForwardAuthReq(h, "", "", "GET", "/api/boards/main/widgets/room-tabs?tab=1", "", false)
	if tabGet.Code != http.StatusOK || !strings.Contains(tabGet.Body.String(), `"state":"on"`) {
		t.Fatalf("expected refreshed fan.office state=on in tab cache, got %d %s", tabGet.Code, tabGet.Body.String())
	}

	// 6. Kiosk token rejection -> 403.
	kioskRec := doForwardAuthReq(h, "", "", "POST", "/api/boards/main/widgets/room-viewer/action?token=kiosk-secret-1", `{"entity_id":"light.desk"}`, true)
	if kioskRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 in kiosk mode, got %d %s", kioskRec.Code, kioskRec.Body.String())
	}

	// 7. IDOR rejection: unlisted entity_id, sensor entity_id, invalid syntax -> 0 HA POST calls!
	beforeIDOR := postCount.Load()
	unlistedRec := doForwardAuthReq(h, "ed1", "editors", "POST", "/api/boards/main/widgets/room-viewer/action", `{"entity_id":"lock.front_door"}`, true)
	if unlistedRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unlisted entity_id IDOR, got %d %s", unlistedRec.Code, unlistedRec.Body.String())
	}
	sensorRec := doForwardAuthReq(h, "ed1", "editors", "POST", "/api/boards/main/widgets/room-viewer/action", `{"entity_id":"sensor.temp"}`, true)
	if sensorRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for sensor entity_id IDOR, got %d %s", sensorRec.Code, sensorRec.Body.String())
	}
	badSyntaxRec := doForwardAuthReq(h, "ed1", "editors", "POST", "/api/boards/main/widgets/room-viewer/action", `{"entity_id":"bad"}`, true)
	if badSyntaxRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid entity_id syntax, got %d %s", badSyntaxRec.Code, badSyntaxRec.Body.String())
	}
	if postCount.Load() != beforeIDOR {
		t.Fatalf("expected 0 HA POST calls for IDOR/validation rejections, got %d", postCount.Load()-beforeIDOR)
	}
}

func TestQuickNotesAPIIsolationKioskAuthLimitAndTabs(t *testing.T) {
	kioskHash := "sha256:" + auth.HashKioskToken("kiosk-note-tok")
	deckYAML := `version: 1
auth:
  mode: edit-only
  trusted_proxies: ["127.0.0.1/32"]
  forward_auth_user_header: X-User
  forward_auth_groups_header: X-Groups
  groups:
    admins: ["admins"]
boards:
  public-board:
    title: Public
    kiosk_token: "` + kioskHash + `"
    access:
      view: ["public"]
    groups:
      - name: Notes
        items:
          - id: n1
            name: Quick Notes
            widget:
              type: notes
          - id: s1
            name: Stats
            widget:
              type: server-stats
          - id: ntabs
            name: Tabbed Notes
            widget:
              type: tabs
              tabs:
                - label: Stats
                  widget:
                    type: server-stats
                - label: Notes A
                  widget:
                    type: notes
                - label: Notes B
                  widget:
                    type: notes
  kiosk-board:
    title: Kiosk
    kiosk: true
    access:
      view: ["public"]
    groups:
      - name: Notes
        items:
          - id: nk1
            name: Kiosk Note
            widget:
              type: notes
  private-board:
    title: Private
    access:
      view: ["role:admin"]
    groups:
      - name: Notes
        items:
          - id: np1
            name: Admin Note
            widget:
              type: notes
`
	_, db, h := setupTestServer(t, deckYAML, &config.Secrets{SessionKey: strings.Repeat("b", 64)})

	// 1. EvaluateWidget for notes returns { kind: "notes" }.
	evalRec := doForwardAuthReq(h, "", "", "GET", "/api/boards/public-board/widgets/n1", "", false)
	if evalRec.Code != http.StatusOK || !strings.Contains(evalRec.Body.String(), `"kind":"notes"`) {
		t.Fatalf("expected EvaluateWidget notes kind, got %d %s", evalRec.Code, evalRec.Body.String())
	}

	// 2. Anonymous GET returns 200 { authenticated: false } and does NOT create deck.db.
	anonGet := doForwardAuthReq(h, "", "", "GET", "/api/boards/public-board/widgets/n1/note", "", false)
	if anonGet.Code != http.StatusOK || !strings.Contains(anonGet.Body.String(), `"authenticated":false`) {
		t.Fatalf("expected 200 authenticated:false on anon GET, got %d %s", anonGet.Code, anonGet.Body.String())
	}
	if db.Exists() {
		t.Fatal("anonymous GET must not create deck.db")
	}

	// 3. Unauthenticated PUT returns 401.
	anonPut := doForwardAuthReq(h, "", "", "PUT", "/api/boards/public-board/widgets/n1/note", `{"content":"hello"}`, true)
	if anonPut.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on anon PUT, got %d %s", anonPut.Code, anonPut.Body.String())
	}

	// 4. Missing CSRF on PUT returns 403.
	noCSRF := doForwardAuthReq(h, "alice", "viewers", "PUT", "/api/boards/public-board/widgets/n1/note", `{"content":"hello"}`, false)
	if noCSRF.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF, got %d %s", noCSRF.Code, noCSRF.Body.String())
	}

	// 5. Kiosk GET returns 200 { kiosk: true }; Kiosk PUT returns 403 (both token and board kiosk=true).
	kioskGet := doForwardAuthReq(h, "", "", "GET", "/api/boards/public-board/widgets/n1/note?token=kiosk-note-tok", "", false)
	if kioskGet.Code != http.StatusOK || !strings.Contains(kioskGet.Body.String(), `"kiosk":true`) {
		t.Fatalf("expected 200 kiosk:true on kiosk token GET, got %d %s", kioskGet.Code, kioskGet.Body.String())
	}
	kioskPut := doForwardAuthReq(h, "", "", "PUT", "/api/boards/public-board/widgets/n1/note?token=kiosk-note-tok", `{"content":"x"}`, true)
	if kioskPut.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on kiosk token PUT, got %d %s", kioskPut.Code, kioskPut.Body.String())
	}
	kioskQueryPut := doForwardAuthReq(h, "alice", "viewers", "PUT", "/api/boards/public-board/widgets/n1/note?kiosk=1", `{"content":"x"}`, true)
	if kioskQueryPut.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on ?kiosk=1 PUT, got %d %s", kioskQueryPut.Code, kioskQueryPut.Body.String())
	}
	kioskBoardPut := doForwardAuthReq(h, "alice", "viewers", "PUT", "/api/boards/kiosk-board/widgets/nk1/note", `{"content":"x"}`, true)
	if kioskBoardPut.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on kiosk board PUT, got %d %s", kioskBoardPut.Code, kioskBoardPut.Body.String())
	}

	// 6. >16384 bytes rejected with 400; exactly 16384 bytes accepted.
	tooBigBody, _ := json.Marshal(map[string]string{"content": strings.Repeat("a", 16385)})
	bigRec := doForwardAuthReq(h, "alice", "viewers", "PUT", "/api/boards/public-board/widgets/n1/note", string(tooBigBody), true)
	if bigRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for >16384 byte note, got %d %s", bigRec.Code, bigRec.Body.String())
	}
	exactBody, _ := json.Marshal(map[string]string{"content": strings.Repeat("a", 16384)})
	exactRec := doForwardAuthReq(h, "alice", "viewers", "PUT", "/api/boards/public-board/widgets/n1/note", string(exactBody), true)
	if exactRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for exact 16384 byte note, got %d %s", exactRec.Code, exactRec.Body.String())
	}
	// A full note of line breaks and quotes doubles in size once JSON-escaped.
	escapedBody, _ := json.Marshal(map[string]string{"content": strings.Repeat("\n\"", 8192)})
	escRec := doForwardAuthReq(h, "alice", "viewers", "PUT", "/api/boards/public-board/widgets/n1/note", string(escapedBody), true)
	if escRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for an escaped 16384 byte note, got %d %s", escRec.Code, escRec.Body.String())
	}

	// 7. Cross-user isolation: Alice vs Bob on same board & widget.
	alicePut := doForwardAuthReq(h, "alice", "viewers", "PUT", "/api/boards/public-board/widgets/n1/note", `{"content":"Alice secret"}`, true)
	if alicePut.Code != http.StatusOK {
		t.Fatalf("alice PUT failed: %d %s", alicePut.Code, alicePut.Body.String())
	}
	bobGet := doForwardAuthReq(h, "bob", "viewers", "GET", "/api/boards/public-board/widgets/n1/note", "", false)
	if bobGet.Code != http.StatusOK || strings.Contains(bobGet.Body.String(), "Alice secret") || !strings.Contains(bobGet.Body.String(), `"content":""`) {
		t.Fatalf("cross-user isolation failed for bob: %d %s", bobGet.Code, bobGet.Body.String())
	}
	bobPut := doForwardAuthReq(h, "bob", "viewers", "PUT", "/api/boards/public-board/widgets/n1/note", `{"content":"Bob secret"}`, true)
	if bobPut.Code != http.StatusOK {
		t.Fatalf("bob PUT failed: %d %s", bobPut.Code, bobPut.Body.String())
	}
	aliceGet := doForwardAuthReq(h, "alice", "viewers", "GET", "/api/boards/public-board/widgets/n1/note", "", false)
	if aliceGet.Code != http.StatusOK || !strings.Contains(aliceGet.Body.String(), "Alice secret") {
		t.Fatalf("alice note overwritten by bob: %d %s", aliceGet.Code, aliceGet.Body.String())
	}

	// 8. ?tab= scoping: tab=1 vs tab=2 store independent notes, tab=0 (server-stats) returns 404/400.
	t1Put := doForwardAuthReq(h, "alice", "viewers", "PUT", "/api/boards/public-board/widgets/ntabs/note?tab=1", `{"content":"Tab 1 note"}`, true)
	t2Put := doForwardAuthReq(h, "alice", "viewers", "PUT", "/api/boards/public-board/widgets/ntabs/note?tab=2", `{"content":"Tab 2 note"}`, true)
	if t1Put.Code != http.StatusOK || t2Put.Code != http.StatusOK {
		t.Fatalf("tabbed notes PUT failed: %d / %d", t1Put.Code, t2Put.Code)
	}
	t1Get := doForwardAuthReq(h, "alice", "viewers", "GET", "/api/boards/public-board/widgets/ntabs/note?tab=1", "", false)
	t2Get := doForwardAuthReq(h, "alice", "viewers", "GET", "/api/boards/public-board/widgets/ntabs/note?tab=2", "", false)
	if !strings.Contains(t1Get.Body.String(), "Tab 1 note") || !strings.Contains(t2Get.Body.String(), "Tab 2 note") {
		t.Fatalf("tab scoping failed: t1=%s t2=%s", t1Get.Body.String(), t2Get.Body.String())
	}
	t0Get := doForwardAuthReq(h, "alice", "viewers", "GET", "/api/boards/public-board/widgets/ntabs/note?tab=0", "", false)
	t0Put := doForwardAuthReq(h, "alice", "viewers", "PUT", "/api/boards/public-board/widgets/ntabs/note?tab=0", `{"content":"nope"}`, true)
	if t0Get.Code != http.StatusNotFound || t0Put.Code != http.StatusBadRequest {
		t.Fatalf("expected 404/400 on non-notes tab, got GET=%d PUT=%d", t0Get.Code, t0Put.Code)
	}

	// 9. Wrong widget type & unauthorized board access.
	wrongGet := doForwardAuthReq(h, "alice", "viewers", "GET", "/api/boards/public-board/widgets/s1/note", "", false)
	wrongPut := doForwardAuthReq(h, "alice", "viewers", "PUT", "/api/boards/public-board/widgets/s1/note", `{"content":"nope"}`, true)
	if wrongGet.Code != http.StatusNotFound || wrongPut.Code != http.StatusBadRequest {
		t.Fatalf("expected 404/400 on wrong widget type, got GET=%d PUT=%d", wrongGet.Code, wrongPut.Code)
	}
	privGet := doForwardAuthReq(h, "alice", "viewers", "GET", "/api/boards/private-board/widgets/np1/note", "", false)
	privPut := doForwardAuthReq(h, "alice", "viewers", "PUT", "/api/boards/private-board/widgets/np1/note", `{"content":"nope"}`, true)
	if privGet.Code != http.StatusNotFound || privPut.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unauthorized board access, got GET=%d PUT=%d", privGet.Code, privPut.Code)
	}

	// 10. auth.mode=none still rejects unauthenticated PUT with 401 and returns 200 authenticated:false on GET.
	noneYAML := `version: 1
auth:
  mode: none
boards:
  main:
    title: Open
    groups:
      - name: Notes
        items:
          - id: nopen
            name: Note
            widget:
              type: notes
`
	_, _, hNone := setupTestServer(t, noneYAML, nil)
	noneGet := doForwardAuthReq(hNone, "", "", "GET", "/api/boards/main/widgets/nopen/note", "", false)
	if noneGet.Code != http.StatusOK || !strings.Contains(noneGet.Body.String(), `"auth_mode":"none"`) {
		t.Fatalf("expected 200 auth_mode:none on GET, got %d %s", noneGet.Code, noneGet.Body.String())
	}
	nonePut := doForwardAuthReq(hNone, "", "", "PUT", "/api/boards/main/widgets/nopen/note", `{"content":"anon"}`, true)
	if nonePut.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on auth.mode=none unauthenticated PUT, got %d %s", nonePut.Code, nonePut.Body.String())
	}
}

func TestCalendarAgendaAPISecretsPreviewNonAdminAndCredentialMatching(t *testing.T) {
	icsPayload := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:ev-1",
		"DTSTART;VALUE=DATE:20990102",
		"DTEND;VALUE=DATE:20990103",
		"SUMMARY:Future Event",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")

	calSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/work.ics":
			if r.URL.Query().Get("token") != "super-secret-ics-tok" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			_, _ = w.Write([]byte(icsPayload))
		case "/fail.ics":
			http.Error(w, "upstream exploded", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer calSrv.Close()

	workURL := calSrv.URL + "/work.ics?token=super-secret-ics-tok"
	failURL := calSrv.URL + "/fail.ics?secret=dont-leak-me"

	deckYAML := `version: 1
auth:
  mode: edit-only
  trusted_proxies: ["127.0.0.1/32"]
  forward_auth_user_header: X-User
  forward_auth_groups_header: X-Groups
  groups:
    admins: ["admins"]
    editors: ["editors"]
boards:
  main:
    title: Main
    access:
      view: ["public"]
      edit: ["group:editors"]
    groups:
      - name: Cal
        items:
          - id: cal-1
            name: Agenda
            widget:
              type: calendar
              options:
                label: Agenda
                days: 14
                feeds:
                  - id: f_work
                    name: Work
                    url: "${secret:work_ics}"
                    color: "#55b4ff"
                  - id: f_fail
                    name: Personal
                    url: "` + failURL + `"
                    color: "#ff8844"
`
	cfgMgr, _, h := setupTestServer(t, deckYAML, &config.Secrets{
		SessionKey: strings.Repeat("c", 64),
		Keys:       map[string]string{"work_ics": workURL},
	})

	// 1. GET /api/boards/main redacts calendar feed URLs (sets has_url: true, never exposes raw URL).
	boardRec := doForwardAuthReq(h, "ed1", "editors", "GET", "/api/boards/main", "", false)
	if boardRec.Code != http.StatusOK {
		t.Fatalf("GET board failed: %d", boardRec.Code)
	}
	if strings.Contains(boardRec.Body.String(), "super-secret-ics-tok") || strings.Contains(boardRec.Body.String(), "dont-leak-me") {
		t.Fatalf("GET board leaked raw ICS URL: %s", boardRec.Body.String())
	}
	if !strings.Contains(boardRec.Body.String(), `"has_url":true`) {
		t.Fatalf("expected has_url:true in redacted board response: %s", boardRec.Body.String())
	}

	// 2. Admin preview uses stored credentials & never leaks raw URLs (even from partial feed error).
	prevBody, _ := json.Marshal(map[string]any{
		"board": "main",
		"item": map[string]any{
			"id":   "cal-1",
			"name": "Agenda",
			"widget": map[string]any{
				"type": "calendar",
				"options": map[string]any{
					"label": "Agenda",
					"days":  14,
					"feeds": []map[string]any{
						{"id": "f_fail", "name": "Personal", "has_url": true, "color": "#ff8844"},
						{"id": "f_work", "name": "Work", "has_url": true, "color": "#55b4ff"},
					},
				},
			},
		},
	})
	prevRec := doForwardAuthReq(h, "adm1", "admins", "POST", "/api/admin/widgets/preview", string(prevBody), true)
	if prevRec.Code != http.StatusOK {
		t.Fatalf("admin preview failed: %d %s", prevRec.Code, prevRec.Body.String())
	}
	if strings.Contains(prevRec.Body.String(), "super-secret-ics-tok") || strings.Contains(prevRec.Body.String(), "dont-leak-me") || strings.Contains(prevRec.Body.String(), calSrv.URL) {
		t.Fatalf("preview leaked raw calendar URL: %s", prevRec.Body.String())
	}
	if !strings.Contains(prevRec.Body.String(), `"feed_errors"`) || !strings.Contains(prevRec.Body.String(), `"Work"`) {
		t.Fatalf("expected feed summary + sanitized error in preview: %s", prevRec.Body.String())
	}

	// 3. Non-admin editor preview cannot resolve ${secret:work_ics} and never leaks raw URLs in error.
	edPrevBody, _ := json.Marshal(map[string]any{
		"board": "main",
		"item": map[string]any{
			"id":   "cal-1",
			"name": "Agenda",
			"widget": map[string]any{
				"type": "calendar",
				"url":  "${secret:work_ics}",
			},
		},
	})
	edPrevRec := doForwardAuthReq(h, "ed1", "editors", "POST", "/api/admin/widgets/preview", string(edPrevBody), true)
	if edPrevRec.Code != http.StatusOK || strings.Contains(edPrevRec.Body.String(), "super-secret-ics-tok") || !strings.Contains(edPrevRec.Body.String(), "secret:work_ics") {
		t.Fatalf("unexpected non-admin preview response: %d %s", edPrevRec.Code, edPrevRec.Body.String())
	}

	// 4. Non-admin editor CAN resize calendar tile with redacted has_url:true, preserving stored feeds;
	//    and CANNOT modify feed URL or clear_url.
	rev := cfgMgr.Snapshot().Revision
	edOkLayout, _ := json.Marshal(map[string]any{
		"revision": rev,
		"groups": []map[string]any{{
			"name": "Cal",
			"items": []map[string]any{{
				"id":   "cal-1",
				"name": "Agenda",
				"w":    6,
				"h":    3,
				"widget": map[string]any{
					"type": "calendar",
					"options": map[string]any{
						"label": "Agenda",
						"days":  14,
						"feeds": []map[string]any{
							{"id": "f_fail", "name": "Personal", "has_url": true, "color": "#ff8844"},
							{"id": "f_work", "name": "Work", "has_url": true, "color": "#55b4ff"},
						},
					},
				},
			}},
		}},
	})
	edOkRec := doForwardAuthReq(h, "ed1", "editors", "PUT", "/api/boards/main/layout", string(edOkLayout), true)
	if edOkRec.Code != http.StatusOK {
		t.Fatalf("non-admin resize with has_url failed: %d %s", edOkRec.Code, edOkRec.Body.String())
	}
	savedFeeds := cfgMgr.Snapshot().Config.EffectiveBoards()[0].Groups[0].Items[0].Widget.Options["feeds"].([]any)
	f0 := savedFeeds[0].(map[string]any)
	f1 := savedFeeds[1].(map[string]any)
	if f0["url"] != failURL || f1["url"] != "${secret:work_ics}" {
		t.Fatalf("reordered feeds did not preserve URLs by id: f0=%#v f1=%#v", f0, f1)
	}

	edBadLayout, _ := json.Marshal(map[string]any{
		"revision": cfgMgr.Snapshot().Revision,
		"groups": []map[string]any{{
			"name": "Cal",
			"items": []map[string]any{{
				"id":   "cal-1",
				"name": "Agenda",
				"widget": map[string]any{
					"type": "calendar",
					"options": map[string]any{
						"feeds": []map[string]any{
							{"id": "f_work", "name": "Work", "url": "https://attacker.example/evil.ics"},
							{"id": "f_fail", "name": "Personal", "has_url": true},
						},
					},
				},
			}},
		}},
	})
	edBadRec := doForwardAuthReq(h, "ed1", "editors", "PUT", "/api/boards/main/layout", string(edBadLayout), true)
	if edBadRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when non-admin modifies feed URL, got %d %s", edBadRec.Code, edBadRec.Body.String())
	}

	// 5. Unit check for useStoredCredentials non-index feed copying & clear_url handling.
	stored := &config.WidgetConfig{
		Type:     "calendar",
		URL:      "https://top.ics",
		Username: "${secret:u}",
		Options: map[string]any{
			"feeds": []map[string]any{
				{"id": "f1", "name": "Work", "url": "https://work.ics"},
				{"id": "f2", "name": "Home", "url": "https://home.ics"},
				{"name": "Dup", "url": "https://dup1.ics"},
				{"name": "Dup", "url": "https://dup2.ics"},
				{"name": "UniqueByName", "url": "https://unique.ics"},
			},
		},
	}
	draft := &config.WidgetConfig{
		Type: "calendar",
		URL:  "", // redacted
		Options: map[string]any{
			"feeds": []map[string]any{
				{"id": "f2", "name": "Home"},                    // reordered, matched by id
				{"name": "UniqueByName"},                        // matched by unique name
				{"name": "Dup"},                                 // ambiguous name -> must NOT match by index!
				{"id": "f1", "name": "Work", "clear_url": true}, // cleared -> must NOT copy
			},
		},
	}
	useStoredCredentials(draft, stored)
	if draft.URL != "https://top.ics" || draft.Username != "${secret:u}" {
		t.Fatalf("expected top-level calendar URL & username filled, got url=%q user=%q", draft.URL, draft.Username)
	}
	gotFeeds := draft.Options["feeds"].([]map[string]any)
	if gotFeeds[0]["url"] != "https://home.ics" {
		t.Fatalf("expected f2 matched by id, got %#v", gotFeeds[0])
	}
	if gotFeeds[1]["url"] != "https://unique.ics" {
		t.Fatalf("expected UniqueByName matched by unique name, got %#v", gotFeeds[1])
	}
	if _, hasDupURL := gotFeeds[2]["url"]; hasDupURL {
		t.Fatalf("ambiguous Dup feed must NOT copy by index: %#v", gotFeeds[2])
	}
	if _, hasClearedURL := gotFeeds[3]["url"]; hasClearedURL {
		t.Fatalf("clear_url=true feed must NOT copy url: %#v", gotFeeds[3])
	}
}

func TestClockNotesAndAllNewWidgetsRegistryDispatch(t *testing.T) {
	deckYAML := `version: 1
auth:
  mode: none
boards:
  main:
    title: Main
    groups:
      - name: Utility
        items:
          - id: clk1
            name: World Clock
            widget:
              type: clock
              options:
                format: "12h"
                show_seconds: true
                zones:
                  - label: Prague
                    tz: Europe/Prague
                countdown:
                  label: Launch
                  target: "2030-01-01T00:00:00Z"
          - id: nt1
            name: Notes
            widget:
              type: notes
          - id: ce1
            name: Certs
            widget:
              type: certificate-expiry
          - id: sm1
            name: Matrix
            widget:
              type: status-matrix
          - id: nut1
            name: UPS
            widget:
              type: ups-nut
          - id: tn1
            name: TrueNAS
            widget:
              type: truenas
          - id: pbs1
            name: PBS
            widget:
              type: pbs
          - id: st1
            name: Syncthing
            widget:
              type: syncthing
          - id: cs1
            name: CrowdSec
            widget:
              type: crowdsec
          - id: ak1
            name: Authentik
            widget:
              type: authentik
          - id: es1
            name: Spot
            widget:
              type: energy-spot
              options:
                source: ha
`
	_, _, h := setupTestServer(t, deckYAML, nil)

	// Clock returns static config payload with no error.
	clkRec := doForwardAuthReq(h, "", "", "GET", "/api/boards/main/widgets/clk1", "", false)
	if clkRec.Code != http.StatusOK || !strings.Contains(clkRec.Body.String(), `"kind":"clock"`) || !strings.Contains(clkRec.Body.String(), `"show_seconds":true`) || !strings.Contains(clkRec.Body.String(), `"Europe/Prague"`) {
		t.Fatalf("unexpected clock widget response: %d %s", clkRec.Code, clkRec.Body.String())
	}

	// Notes returns static kind=notes.
	ntRec := doForwardAuthReq(h, "", "", "GET", "/api/boards/main/widgets/nt1", "", false)
	if ntRec.Code != http.StatusOK || !strings.Contains(ntRec.Body.String(), `"kind":"notes"`) {
		t.Fatalf("unexpected notes widget response: %d %s", ntRec.Code, ntRec.Body.String())
	}

	// All backend widget types dispatch to their evaluators (not "unsupported widget type").
	for _, id := range []string{"ce1", "sm1", "nut1", "tn1", "pbs1", "st1", "cs1", "ak1", "es1"} {
		rec := doForwardAuthReq(h, "", "", "GET", "/api/boards/main/widgets/"+id, "", false)
		if rec.Code != http.StatusOK {
			t.Fatalf("widget %s returned HTTP %d: %s", id, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "unsupported widget type") {
			t.Fatalf("widget %s was not wired in EvaluateWidget: %s", id, rec.Body.String())
		}
	}
}

func TestTabNotesFollowTheTabID(t *testing.T) {
	deckYAML := `version: 1
auth:
  mode: edit-only
  trusted_proxies: ["127.0.0.1/32"]
  forward_auth_user_header: X-User
  forward_auth_groups_header: X-Groups
  groups:
    admins: ["admins"]
groups:
  - name: Notes
    items:
      - id: t1
        name: Stack
        widget:
          type: tabs
          tabs:
            - label: A
              widget: {type: notes}
            - label: B
              widget: {type: notes}
`
	cfgMgr, _, h := setupTestServer(t, deckYAML, nil)
	note := func(tab string) string {
		return doForwardAuthReq(h, "ann", "admins", "GET", "/api/boards/main/widgets/t1/note?tab="+tab, "", false).Body.String()
	}
	if rec := doForwardAuthReq(h, "ann", "admins", "PUT", "/api/boards/main/widgets/t1/note?tab=1", `{"content":"belongs to B"}`, true); rec.Code != http.StatusOK {
		t.Fatalf("save note: %d %s", rec.Code, rec.Body.String())
	}
	save := func(tabs string) {
		body := `{"revision":"` + cfgMgr.Snapshot().Revision + `","groups":[{"name":"Notes","items":[{"id":"t1","name":"Stack","widget":{"type":"tabs","tabs":[` + tabs + `]}}]}]}`
		if rec := doForwardAuthReq(h, "ann", "admins", "PUT", "/api/boards/main/layout", body, true); rec.Code != http.StatusOK {
			t.Fatalf("layout save: %d %s", rec.Code, rec.Body.String())
		}
	}
	// What the editor sends after removing tab A: B keeps the id it got from its old position.
	save(`{"id":"1","label":"B","widget":{"type":"notes"}}`)
	if got := note("0"); !strings.Contains(got, "belongs to B") {
		t.Fatalf("note did not follow tab B: %s", got)
	}
	if rec := doForwardAuthReq(h, "ann", "admins", "GET", "/api/boards/main", "", false); !strings.Contains(rec.Body.String(), `"id":"1","label":"B"`) {
		t.Fatalf("tab id missing from the board payload: %s", rec.Body.String())
	}
	// A hand-written tab without id must not take over another tab's note.
	save(`{"id":"1","label":"B","widget":{"type":"notes"}},{"label":"C","widget":{"type":"notes"}}`)
	if got := note("1"); strings.Contains(got, "belongs to B") {
		t.Fatalf("tab C shows B's note: %s", got)
	}
}
