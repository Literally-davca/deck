package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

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
			Mode:           "edit-only",
			TrustedProxies: []string{"10.0.0.0/8"},
		},
	}
	svc := NewService(config.NewManager(dir), store.NewLazy(dir))

	// Spoofed Remote-User from untrusted IP must be ignored.
	spoof := httptest.NewRequest("GET", "/", nil)
	spoof.RemoteAddr = "203.0.113.9:12345"
	spoof.Header.Set("Remote-User", "admin")
	spoof.Header.Set("Remote-Groups", "admins")
	if act := svc.ResolveActor(spoof, cfg, nil); act.Authenticated {
		t.Fatalf("expected spoofed forward-auth ignored, got %+v", act)
	}

	// Trusted proxy IP resolves actor cleanly.
	trusted := httptest.NewRequest("GET", "/", nil)
	trusted.RemoteAddr = "10.0.0.5:44321"
	trusted.Header.Set("Remote-User", "david")
	trusted.Header.Set("Remote-Groups", "admins,family")
	act := svc.ResolveActor(trusted, cfg, nil)
	if !act.Authenticated || act.Role != RoleAdmin || act.Subject != "david" {
		t.Fatalf("expected trusted forward-auth admin, got %+v", act)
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
