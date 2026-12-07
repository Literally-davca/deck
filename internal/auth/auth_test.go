package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"deck/internal/config"
	"deck/internal/store"
)

func TestRBACBoardIsolationAndKioskToken(t *testing.T) {
	cfg := &config.DeckConfig{
		Auth: config.AuthConfig{Mode: "edit-only", TrustedProxies: []string{"127.0.0.1/32"}},
		Boards: map[string]*config.BoardSpec{
			"main":   {Slug: "main", Access: config.BoardAccess{View: []string{"public"}, Edit: []string{"role:admin"}}},
			"family": {Slug: "family", KioskToken: "sha256:" + HashKioskToken("family-kiosk-secret"), Access: config.BoardAccess{View: []string{"group:family"}, Edit: []string{"role:editor"}}},
			"ops":    {Slug: "ops", Access: config.BoardAccess{View: []string{"role:admin"}}},
		},
	}

	anon := Actor{Role: "anonymous"}
	if !CanViewBoard(anon, cfg, cfg.Boards["main"]) {
		t.Fatal("anonymous should view public main board")
	}
	if CanViewBoard(anon, cfg, cfg.Boards["ops"]) || CanViewBoard(anon, cfg, cfg.Boards["family"]) {
		t.Fatal("anonymous must not view restricted boards")
	}

	familyViewer := Actor{Subject: "alice", Role: RoleViewer, Groups: []string{"family"}, Authenticated: true}
	if !CanViewBoard(familyViewer, cfg, cfg.Boards["family"]) {
		t.Fatal("family member should view family board")
	}
	if CanEditBoard(familyViewer, cfg, cfg.Boards["family"]) {
		t.Fatal("viewer must not edit family board")
	}

	// Kiosk actor is strictly scoped to family board and cannot edit.
	dir := t.TempDir()
	mgr := config.NewManager(dir)
	db := store.NewLazy(dir)
	svc := NewService(mgr, db)
	req := httptest.NewRequest("GET", "/b/family?token=family-kiosk-secret", nil)
	kiosk := svc.ResolveActor(req, cfg, &config.Secrets{})
	if kiosk.KioskBoard != "family" || !CanViewBoard(kiosk, cfg, cfg.Boards["family"]) {
		t.Fatalf("expected kiosk scoped to family, got %+v", kiosk)
	}
	if CanViewBoard(kiosk, cfg, cfg.Boards["main"]) || CanEditBoard(kiosk, cfg, cfg.Boards["family"]) {
		t.Fatal("kiosk token leaked access beyond scoped read-only board")
	}
}

func TestForwardAuthTrustedProxyAndSpoofBlocked(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.DeckConfig{
		Auth: config.AuthConfig{
			Mode:                    "edit-only",
			TrustedProxies:          []string{"10.0.0.0/8"},
			ForwardAuthUserHeader:   "X-Proxy-User",
			ForwardAuthGroupsHeader: "X-Proxy-Groups",
			Groups:                  map[string][]string{"admins": {"homelab-admins"}},
		},
	}
	svc := NewService(config.NewManager(dir), store.NewLazy(dir))

	// Spoofed identity from untrusted IP must be ignored.
	spoof := httptest.NewRequest("GET", "/", nil)
	spoof.RemoteAddr = "203.0.113.9:12345"
	spoof.Header.Set("X-Proxy-User", "admin")
	spoof.Header.Set("X-Proxy-Groups", "homelab-admins")
	if act := svc.ResolveActor(spoof, cfg, nil); act.Authenticated {
		t.Fatalf("expected spoofed forward-auth ignored, got %+v", act)
	}

	// Custom headers configured: X-Authentik-* fallback headers must NOT be honored, nor unconfigured literal "admin" group.
	fallbackAttempt := httptest.NewRequest("GET", "/", nil)
	fallbackAttempt.RemoteAddr = "10.0.0.5:44321"
	fallbackAttempt.Header.Set("X-Authentik-Username", "evil")
	fallbackAttempt.Header.Set("X-Authentik-Groups", "deck-admins")
	if act := svc.ResolveActor(fallbackAttempt, cfg, nil); act.Authenticated {
		t.Fatalf("expected unconfigured X-Authentik-* ignored, got %+v", act)
	}

	literalAdminGrp := httptest.NewRequest("GET", "/", nil)
	literalAdminGrp.RemoteAddr = "10.0.0.5:44321"
	literalAdminGrp.Header.Set("X-Proxy-User", "bob")
	literalAdminGrp.Header.Set("X-Proxy-Groups", "admin")
	if act := svc.ResolveActor(literalAdminGrp, cfg, nil); act.Role != RoleViewer {
		t.Fatalf("expected unconfigured literal admin group to yield viewer, got %+v", act)
	}

	// Explicitly configured group grants admin.
	trusted := httptest.NewRequest("GET", "/", nil)
	trusted.RemoteAddr = "10.0.0.5:44321"
	trusted.Header.Set("X-Proxy-User", "david")
	trusted.Header.Set("X-Proxy-Groups", "homelab-admins,family")
	act := svc.ResolveActor(trusted, cfg, nil)
	if !act.Authenticated || act.Role != RoleAdmin || act.Subject != "david" {
		t.Fatalf("expected configured forward-auth admin, got %+v", act)
	}
}

func TestOptInSQLiteUsersLastAdminGuardAndRateLimit(t *testing.T) {
	dir := t.TempDir()
	db := store.NewLazy(dir)
	defer db.Close()
	svc := NewService(config.NewManager(dir), db)
	ctx := context.Background()

	if db.Exists() {
		t.Fatal("zero-DB mode must not create deck.db prematurely")
	}
	if err := svc.CreateLocalUser(ctx, "rootadmin", "Root", RoleAdmin, "correcthorse1", []string{"ops"}); err != nil {
		t.Fatalf("CreateLocalUser: %v", err)
	}
	if !db.Exists() {
		t.Fatal("expected deck.db created on CreateLocalUser")
	}
	if err := svc.DeleteLocalUser(ctx, "rootadmin"); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("expected ErrLastAdmin, got %v", err)
	}

	// Rate limit triggers after 5 failures.
	for i := 0; i < 5; i++ {
		_, _ = svc.AuthenticatePassword(ctx, "rootadmin", "wrongpass", "192.0.2.10")
	}
	if _, err := svc.AuthenticatePassword(ctx, "rootadmin", "correcthorse1", "192.0.2.10"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited, got %v", err)
	}
}

func TestOIDCAllowlistFailClosed(t *testing.T) {
	oc := &config.OIDCConfig{
		AllowedGroups: []string{"homelab"},
		AdminGroups:   []string{"homelab-admins"},
	}
	if _, err := mapOIDCClaimsToActor(map[string]any{"sub": "u1", "groups": []any{"strangers"}}, oc); err == nil {
		t.Fatal("expected unapproved group denied")
	}
	act, err := mapOIDCClaimsToActor(map[string]any{"sub": "u2", "preferred_username": "david", "groups": []any{"homelab-admins"}}, oc)
	if err != nil || act.Role != RoleAdmin {
		t.Fatalf("expected admin JIT mapping, got %+v err=%v", act, err)
	}
	_ = http.StatusOK
}

func TestBootstrapAdminSurvivesSQLiteParallelRateLimitResetAndOIDCState(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "deck.yaml"), []byte("version: 1\nauth:\n  mode: edit-only\n"), 0o640)
	pwHash, err := HashPassword("adminsecret1")
	if err != nil {
		t.Fatal(err)
	}
	if err := config.SaveSecrets(dir, &config.Secrets{
		SessionKey:   strings.Repeat("b", 64),
		PasswordHash: pwHash,
	}); err != nil {
		t.Fatal(err)
	}

	mgr := config.NewManager(dir)
	snap, err := mgr.Load()
	if err != nil {
		t.Fatal(err)
	}
	db := store.NewLazy(dir)
	defer db.Close()
	svc := NewService(mgr, db)
	ctx := context.Background()

	// Create deck.db via a normal SQLite user; bootstrap admin session must STILL stay valid!
	if err := svc.CreateLocalUser(ctx, "bob", "Bob", RoleViewer, "bobpassword1", nil); err != nil {
		t.Fatal(err)
	}
	adminAct, err := svc.AuthenticatePassword(ctx, "admin", "adminsecret1", "10.1.2.3")
	if err != nil {
		t.Fatalf("bootstrap admin auth failed: %v", err)
	}
	rec := httptest.NewRecorder()
	reqLogin := httptest.NewRequest("POST", "/api/auth/login", nil)
	if err := svc.IssueSession(ctx, rec, reqLogin, adminAct); err != nil {
		t.Fatal(err)
	}
	checkReq := httptest.NewRequest("GET", "/api/auth/me", nil)
	for _, c := range rec.Result().Cookies() {
		checkReq.AddCookie(c)
	}
	resolved := svc.ResolveActor(checkReq, snap.Config, snap.Secrets)
	if !resolved.Authenticated || resolved.Role != RoleAdmin {
		t.Fatalf("C6 regression: bootstrap admin lost session after deck.db existed: %+v", resolved)
	}

	// C8: 20 parallel wrong logins must immediately trigger ErrRateLimited for attempts 6..20.
	const attempts = 20
	var wg sync.WaitGroup
	rateCount := make(chan bool, attempts)
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.AuthenticatePassword(ctx, "bob", "wrongpassword", "198.51.100.77")
			rateCount <- errors.Is(err, ErrRateLimited)
		}()
	}
	wg.Wait()
	close(rateCount)
	limited := 0
	for isLim := range rateCount {
		if isLim {
			limited++
		}
	}
	if limited != attempts-rateLimitMax {
		t.Fatalf("expected exactly %d rate-limited responses under concurrency, got %d", attempts-rateLimitMax, limited)
	}

	// C11: Clearing PasswordHash on an auth-enabled Deck with no SQLite admin triggers NeedsPasswordRecovery + bootstrap token.
	_ = os.Remove(filepath.Join(dir, "deck.db"))
	db2 := store.NewLazy(dir)
	defer db2.Close()
	_ = config.SaveSecrets(dir, &config.Secrets{SessionKey: strings.Repeat("b", 64)})
	svc2 := NewService(mgr, db2)
	if !svc2.NeedsPasswordRecovery() {
		t.Fatal("expected NeedsPasswordRecovery=true after clearing PasswordHash")
	}
	if tok := svc2.EnsureBootstrapToken(":8090"); tok == "" {
		t.Fatal("expected recovery bootstrap token issued for :8090")
	}

	// OIDC HMAC-signed state cookie rejects forged cookies and expires state cookie on callback.
	om := NewOIDCManager(mgr)
	signed, err := om.signStateCookie([]byte(`{"s":"st1","n":"n1","v":"v1","e":` + "4102444800" + `}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := om.verifyStateCookie(signed + "tamper"); ok {
		t.Fatal("expected tampered HMAC state cookie rejected")
	}
	if _, ok := om.verifyStateCookie("eyJzIjoiMSJ9"); ok {
		t.Fatal("expected unsigned state cookie rejected")
	}
	cbRec := httptest.NewRecorder()
	cbReq := httptest.NewRequest("GET", "/api/auth/oidc/callback?state=wrong", nil)
	cbReq.AddCookie(&http.Cookie{Name: oidcStateCookie, Value: signed})
	_, _ = om.HandleCallback(cbRec, cbReq, &config.DeckConfig{Auth: config.AuthConfig{OIDC: &config.OIDCConfig{}}}, snap.Secrets)
	var cleared bool
	for _, c := range cbRec.Result().Cookies() {
		if c.Name == oidcStateCookie && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("expected deck_oidc_state cookie cleared on callback")
	}
	_ = time.Second
}

func TestPasskeyRejectsIPHostAndUniformLoginError(t *testing.T) {
	dir := t.TempDir()
	db := store.NewLazy(dir)
	defer db.Close()
	cfgMgr := config.NewManager(dir)
	svc := NewService(cfgMgr, db)
	pm := NewPasskeyManager(db)

	ipReq := httptest.NewRequest("POST", "http://192.168.1.10:8090/api/auth/passkey/login/begin", nil)
	ipReq.Host = "192.168.1.10:8090"
	if _, _, err := pm.BeginLogin(context.Background(), ipReq, "admin"); err == nil || !strings.Contains(err.Error(), "raw IP") {
		t.Fatalf("expected IP host rejection for passkey, got %v", err)
	}

	hostReq1 := httptest.NewRequest("GET", "https://deck.lan/api/auth/passkey", nil)
	hostReq1.Host = "deck.lan"
	_, _, errMissing := pm.BeginLogin(context.Background(), hostReq1, "nonexistent-user")

	// Also create a user with zero passkeys: must return the exact same message (no enumeration).
	_ = svc.CreateLocalUser(context.Background(), "alice", "Alice", RoleViewer, "strongpass123", nil)
	_, _, errEmpty := pm.BeginLogin(context.Background(), hostReq1, "alice")
	if errMissing == nil || errEmpty == nil || errMissing.Error() != errEmpty.Error() {
		t.Fatalf("expected uniform passkey error for missing vs unenrolled user, got %v vs %v", errMissing, errEmpty)
	}

	// Bootstrap admin (absent from SQLite users table) can start passkey registration once ensureUserRow creates row.
	_ = svc.CreateLocalUser(context.Background(), "bob", "Bob", RoleEditor, "strongpass123", nil)
	opts, cid, err := pm.BeginRegistration(context.Background(), hostReq1, "bootstrapadmin")
	if err != nil || cid == "" || opts == nil {
		t.Fatalf("expected bootstrap admin BeginRegistration to succeed, got opts=%v cid=%q err=%v", opts != nil, cid, err)
	}
}

// A new account with a deleted account's name must start empty.
func TestDeletedUserDataDoesNotPassToNewAccount(t *testing.T) {
	dir := t.TempDir()
	db := store.NewLazy(dir)
	defer db.Close()
	svc := NewService(config.NewManager(dir), db)
	ctx := context.Background()

	if err := svc.CreateLocalUser(ctx, "carol", "Carol", RoleViewer, "correcthorse1", nil); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertUserNote(ctx, store.UserNote{UserID: "carol", BoardSlug: "main", ItemID: "n", Content: "private"}); err != nil {
		t.Fatal(err)
	}
	if err := db.AddPersonalBookmark(ctx, store.BookmarkRecord{ID: "b1", Username: "carol", Title: "x", Href: "https://example.test"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteLocalUser(ctx, "carol"); err != nil {
		t.Fatal(err)
	}
	if _, found, err := db.GetUserNote(ctx, "carol", "main", "n"); err != nil || found {
		t.Fatalf("note survived account deletion (found=%v err=%v)", found, err)
	}
	if list, err := db.ListPersonalBookmarks(ctx, "carol"); err != nil || len(list) != 0 {
		t.Fatalf("bookmarks survived account deletion: %v %v", list, err)
	}
}
