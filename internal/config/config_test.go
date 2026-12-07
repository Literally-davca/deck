package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestLosslessASTLayoutAndSecretsIsolation(t *testing.T) {
	dir := t.TempDir()
	initial := `# Homelab main config
version: 1
theme:
  preset: calm
  mode: dark
groups:
  - name: Media
    items:
      # Keep this comment above Jellyfin
      - id: jellyfin
        name: Jellyfin
        href: https://jelly.local
        w: 4
        h: 2
        widget:
          type: jellyfin
          url: https://jelly.local
          api_key: ${secret:jelly_key}
      - id: sonarr
        name: Sonarr
        href: https://sonarr.local
        w: 4
        h: 2
`
	if err := os.WriteFile(filepath.Join(dir, "deck.yaml"), []byte(initial), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := SetSecretKey(dir, "jelly_key", "super-secret-value"); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(dir)
	snap, err := mgr.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	// Verify interpolation resolves in memory without touching disk.
	resolved, missing := InterpolateString(snap.Config.Groups[0].Items[0].Widget.APIKey, snap.Secrets, nil)
	if resolved != "super-secret-value" || len(missing) != 0 {
		t.Fatalf("InterpolateString got %q missing=%v", resolved, missing)
	}

	// Verify CleanConfigForClient strips secrets.
	clean := CleanConfigForClient(snap.Config)
	if clean.Groups[0].Items[0].Widget.APIKey != "" || !clean.Groups[0].Items[0].Widget.HasSecrets {
		t.Fatalf("expected APIKey stripped and HasSecrets=true")
	}

	// Simulate UI drag-and-drop reorder (Sonarr before Jellyfin) with cleaned item payloads.
	reordered := []GroupConfig{{
		Name: "Media",
		Items: []ItemConfig{
			clean.Groups[0].Items[1],
			clean.Groups[0].Items[0],
		},
	}}
	reordered[0].Items[0].W = 6

	if _, err := mgr.ApplyBoardGroups("main", "wrong-rev", reordered); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("expected ErrRevisionConflict, got %v", err)
	}
	snap2, err := mgr.ApplyBoardGroups("main", snap.Revision, reordered)
	if err != nil {
		t.Fatalf("ApplyBoardGroups: %v", err)
	}

	diskBytes, err := os.ReadFile(filepath.Join(dir, "deck.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	disk := string(diskBytes)
	if !strings.Contains(disk, "# Homelab main config") {
		t.Fatalf("expected top comment preserved, got:\n%s", disk)
	}
	if !strings.Contains(disk, "${secret:jelly_key}") || strings.Contains(disk, "super-secret-value") {
		t.Fatalf("expected ${secret:jelly_key} preserved without plaintext leak, got:\n%s", disk)
	}
	if snap2.Config.Groups[0].Items[0].ID != "sonarr" || snap2.Config.Groups[0].Items[0].W != 6 {
		t.Fatalf("expected reordered sonarr w=6, got %+v", snap2.Config.Groups[0].Items[0])
	}
}

func TestIncludeExpansionAndTraversalBlocked(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "boards"), 0o750)
	_ = os.WriteFile(filepath.Join(dir, "boards", "family.yaml"), []byte("title: Family\naccess:\n  view: [public]\ngroups:\n  - name: Links\n    items:\n      - id: plex\n        name: Plex\n"), 0o640)
	mainYAML := "version: 1\nboards:\n  family: !include: boards/family.yaml\n"
	_ = os.WriteFile(filepath.Join(dir, "deck.yaml"), []byte(mainYAML), 0o640)

	mgr := NewManager(dir)
	snap, err := mgr.Load()
	if err != nil {
		t.Fatalf("Load with include: %v", err)
	}
	if snap.Config.Boards["family"] == nil || snap.Config.Boards["family"].SourceFile != "boards/family.yaml" {
		t.Fatalf("expected family board loaded with SourceFile")
	}

	// Path traversal outside DataDir must fail.
	badYAML := "version: 1\nboards:\n  evil: !include: ../outside.yaml\n"
	_ = os.WriteFile(filepath.Join(dir, "deck.yaml"), []byte(badYAML), 0o640)
	if _, err := mgr.Load(); err == nil {
		t.Fatal("expected traversal include to fail")
	}
	// Last valid config must stay active on reload failure.
	if mgr.Snapshot().Config.Boards["family"] == nil || mgr.Snapshot().LastError == nil {
		t.Fatal("expected last good snapshot preserved with LastError")
	}
}

func TestSingleToMultiBoardMigrationAnd2DGroupValidation(t *testing.T) {
	dir := t.TempDir()
	initial := "version: 1\ntitle: Lab\ngroups:\n  - name: Core\n    w: 6\n    h: 2\n    items:\n      - id: gw\n        name: Gateway\n        w: 3\n        h: 1\n"
	if err := os.WriteFile(filepath.Join(dir, "deck.yaml"), []byte(initial), 0o640); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(dir)
	snap, err := mgr.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	// Create second board "family" -> must migrate legacy groups into boards.main without data loss.
	snap2, err := mgr.CreateBoard(snap.Revision, "family", "Family", false, []string{"public"})
	if err != nil {
		t.Fatalf("CreateBoard: %v", err)
	}
	if snap2.Config.Boards["main"] == nil || snap2.Config.Boards["family"] == nil {
		t.Fatalf("expected both main and family boards, got %+v", snap2.Config.Boards)
	}
	if len(snap2.Config.Boards["main"].Groups) != 1 || snap2.Config.Boards["main"].Groups[0].W != 6 || snap2.Config.Boards["main"].Groups[0].H != 2 {
		t.Fatalf("expected migrated main group 6x2, got %+v", snap2.Config.Boards["main"].Groups)
	}

	// ListSecretKeys returns names only.
	if err := SetSecretKey(dir, "ha_tok", "super-secret"); err != nil {
		t.Fatal(err)
	}
	keys, err := ListSecretKeys(dir)
	if err != nil || len(keys) != 1 || keys[0] != "ha_tok" {
		t.Fatalf("ListSecretKeys got %v err=%v", keys, err)
	}
}

func TestBoardMetaStandaloneItemsAndTabsAST(t *testing.T) {
	dir := t.TempDir()
	initial := "version: 1\nboards:\n  main:\n    title: Main\n    access:\n      view: [public]\n    groups:\n      - name: Apps\n        items: []\n"
	if err := os.WriteFile(filepath.Join(dir, "deck.yaml"), []byte(initial), 0o640); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(dir)
	snap, err := mgr.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	// Create board with custom canvas metadata.
	snap, err = mgr.CreateBoardWithMeta(snap.Revision, "studio", BoardMetaUpdate{
		Title:       "Studio Grid",
		Cols:        16,
		MaxWidth:    "1440px",
		RowHeightPx: 110,
		ViewAccess:  []string{"public"},
	})
	if err != nil {
		t.Fatalf("CreateBoardWithMeta: %v", err)
	}
	b := snap.Config.Boards["studio"]
	if b == nil || b.Cols != 16 || b.MaxWidth != "1440px" || b.RowHeightPx != 110 {
		t.Fatalf("unexpected board metadata: %+v", b)
	}

	// Update metadata via UpdateBoardMeta partial patch (including private view access).
	proTitle := "Studio Pro"
	proCols := 24
	proMW := "full"
	proRH := 96
	privView := []string{"role:admin"}
	snap, err = mgr.UpdateBoardMeta(snap.Revision, "studio", BoardMetaPatch{
		Title:       &proTitle,
		Cols:        &proCols,
		MaxWidth:    &proMW,
		RowHeightPx: &proRH,
		ViewAccess:  &privView,
	})
	if err != nil {
		t.Fatalf("UpdateBoardMeta: %v", err)
	}
	if snap.Config.Boards["studio"].Cols != 24 || snap.Config.Boards["studio"].MaxWidth != "full" {
		t.Fatalf("UpdateBoardMeta did not persist cols/max_width: %+v", snap.Config.Boards["studio"])
	}
	// Partial update with ONLY Title must preserve Cols, MaxWidth, RowHeightPx and private ViewAccess!
	renamed := "Studio Renamed"
	snap, err = mgr.UpdateBoardMeta(snap.Revision, "studio", BoardMetaPatch{Title: &renamed})
	if err != nil {
		t.Fatalf("partial UpdateBoardMeta: %v", err)
	}
	st := snap.Config.Boards["studio"]
	if st.Title != "Studio Renamed" || st.Cols != 24 || st.MaxWidth != "full" || st.RowHeightPx != 96 ||
		len(st.Access.View) != 1 || st.Access.View[0] != "role:admin" {
		t.Fatalf("partial patch wiped fields: %+v", st)
	}

	// Save standalone ungrouped item + stacked tabs widget with secret ref, then verify secret cleaning.
	px, py := 2, 1
	standalone := []ItemConfig{
		{
			ID:           "stack1",
			Name:         "Cluster Stack",
			Container:    "beszel-hub",
			HideOnMobile: true,
			MinW:         3,
			MaxW:         12,
			W:            6,
			H:            2,
			X:            &px,
			Y:            &py,
			Widget: &WidgetConfig{
				Type: "tabs",
				Tabs: []TabWidgetConfig{
					{Label: "Stats", Widget: WidgetConfig{Type: "server-stats"}},
					{Label: "Proxmox", Widget: WidgetConfig{Type: "proxmox", URL: "https://pve.lan:8006", Token: "${secret:pve_tok}"}},
				},
			},
		},
	}
	snap, err = mgr.ApplyBoardLayoutWithClears("studio", snap.Revision, standalone, []GroupConfig{{Name: "Empty"}}, nil)
	if err != nil {
		t.Fatalf("ApplyBoardLayoutWithClears: %v", err)
	}
	loaded := snap.Config.Boards["studio"]
	if len(loaded.Items) != 1 || loaded.Items[0].X == nil || *loaded.Items[0].X != 2 || !loaded.Items[0].HideOnMobile {
		t.Fatalf("expected persisted standalone pinned item, got %+v", loaded.Items)
	}
	cleaned := CleanConfigForClient(snap.Config)
	ct := cleaned.Boards["studio"].Items[0].Widget
	if ct == nil || len(ct.Tabs) != 2 || ct.Tabs[1].Widget.Token != "" || !ct.Tabs[1].Widget.HasSecrets {
		t.Fatalf("expected nested tab secret stripped cleanly, got %+v", ct)
	}

	// Clearing standalone items removes `items:` cleanly.
	snap, err = mgr.ApplyBoardLayoutWithClears("studio", snap.Revision, nil, []GroupConfig{{Name: "Empty"}}, nil)
	if err != nil {
		t.Fatalf("clear standalone items: %v", err)
	}
	if len(snap.Config.Boards["studio"].Items) != 0 {
		t.Fatalf("expected empty standalone items after clear, got %+v", snap.Config.Boards["studio"].Items)
	}
}

func TestSecurityHardeningIncludesSubtreeValidationAndConcurrency(t *testing.T) {
	dir := t.TempDir()
	_ = SaveSecrets(dir, &Secrets{SessionKey: strings.Repeat("a", 64), Keys: map[string]string{"k": "v"}})
	initial := `version: 1
auth:
  mode: edit-only
boards:
  main:
    title: Main
    cols: 12
    access:
      view: [role:admin]
    groups:
      - name: Apps
        items: []
`
	if err := os.WriteFile(filepath.Join(dir, "deck.yaml"), []byte(initial), 0o640); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(dir)
	snap, err := mgr.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	// 1. C1: !include: secrets.yaml must be blocked in Load() and SaveRawYAML().
	if _, err := mgr.SaveRawYAML("main", snap.Revision, initial+"\nextra: !include: secrets.yaml\n"); err == nil {
		t.Fatal("expected SaveRawYAML adding !include secrets.yaml to fail")
	}
	rawCheck, _ := os.ReadFile(mgr.MainPath())
	if strings.Contains(string(rawCheck), "secrets.yaml") {
		t.Fatal("disk file modified despite rejected SaveRawYAML")
	}

	// 2. C9: Invalid UpdateBoardMeta (cols=100) must fail WITHOUT writing invalid value to disk.
	badCols := 100
	if _, err := mgr.UpdateBoardMeta(snap.Revision, "main", BoardMetaPatch{Cols: &badCols}); err == nil {
		t.Fatal("expected invalid cols=100 to fail")
	}
	rawAfterBad, _ := os.ReadFile(mgr.MainPath())
	if strings.Contains(string(rawAfterBad), "100") {
		t.Fatal("invalid cols=100 was written to disk!")
	}

	// 3. C2: Read/SaveBoardSubtreeYAML excludes auth/access and rejects auth or !include injection.
	subYAML, _, err := mgr.ReadBoardSubtreeYAML("main")
	if err != nil || strings.Contains(subYAML, "auth:") || strings.Contains(subYAML, "role:admin") {
		t.Fatalf("ReadBoardSubtreeYAML leaked restricted keys: err=%v yaml=%s", err, subYAML)
	}
	if _, err := mgr.SaveBoardSubtreeYAML("main", snap.Revision, subYAML+"\nauth:\n  mode: none\n"); err == nil {
		t.Fatal("expected SaveBoardSubtreeYAML to reject auth escalation")
	}
	if _, err := mgr.SaveBoardSubtreeYAML("main", snap.Revision, "title: Safe\ngroups: !include: secrets.yaml\n"); err == nil {
		t.Fatal("expected SaveBoardSubtreeYAML to reject !include")
	}
	snap, err = mgr.SaveBoardSubtreeYAML("main", snap.Revision, "title: Editor Renamed\ncols: 16\ngroups:\n  - name: Core\n    items: []\n")
	if err != nil {
		t.Fatalf("valid SaveBoardSubtreeYAML failed: %v", err)
	}
	if snap.Config.Boards["main"].Title != "Editor Renamed" || snap.Config.Auth.Mode != "edit-only" || len(snap.Config.Boards["main"].Access.View) != 1 || snap.Config.Boards["main"].Access.View[0] != "role:admin" {
		t.Fatalf("subtree save altered restricted config: %+v", snap.Config)
	}

	// 4. Concurrent AddPinnedLink calls must persist all writes without losing updates.
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := mgr.AddPinnedLink(PinnedLinkConfig{
				ID:    fmt.Sprintf("pl_%d", idx),
				Title: fmt.Sprintf("Link %d", idx),
				Href:  "https://example.lan",
			})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent AddPinnedLink err: %v", err)
		}
	}
	if got := len(mgr.Snapshot().Config.PinnedLinks); got != workers {
		t.Fatalf("expected all %d concurrent pinned links saved, got %d", workers, got)
	}

	// 5. Direct disk !include: secrets.yaml fails Load().
	badDisk := "version: 1\noptions: !include: secrets.yaml\n"
	_ = os.WriteFile(filepath.Join(dir, "bad.yaml"), []byte("x: !include: secrets.yaml\n"), 0o640)
	_ = os.WriteFile(mgr.MainPath(), []byte(badDisk), 0o640)
	if _, err := mgr.Load(); err == nil {
		t.Fatal("expected !include secrets.yaml on disk Load() to fail")
	}
}

func TestWave2SafeHrefASTPreserveAndKioskToken(t *testing.T) {
	// IsSafeHref rejects javascript/data/control chars and accepts http/https/mailto/relative/${VAR}.
	for _, unsafe := range []string{"javascript:alert(1)", "JAVA\tSCRIPT:alert(1)", "data:text/html,<script>", "vbscript:x"} {
		if IsSafeHref(unsafe) {
			t.Fatalf("expected unsafe href rejected: %q", unsafe)
		}
	}
	for _, safe := range []string{"", "https://app.lan", "http://10.0.0.1:8080", "mailto:ops@lan", "/b/main", "https://${DOMAIN}/app"} {
		if !IsSafeHref(safe) {
			t.Fatalf("expected safe href allowed: %q", safe)
		}
	}

	dir := t.TempDir()
	initial := `# Board header comment
version: 1
auth:
  mode: none
boards:
  main:
    title: Main
    groups:
      - # Keep group comment
        name: Core
        items:
          - # Keep item comment
            id: svc1
            name: Custom Service
            href: https://svc.lan
            custom_tile_flag: true
            widget:
              type: http-json
              url: https://svc.lan/status
              options:
                body_token: keep-me
                secret_sauce: xyz
`
	if err := os.WriteFile(filepath.Join(dir, "deck.yaml"), []byte(initial), 0o640); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(dir)
	snap, err := mgr.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	// Apply layout saving svc1 without resending custom unknown keys -> AST merge must preserve comments & unknown keys.
	updatedGroups := []GroupConfig{{
		Name: "Core",
		Items: []ItemConfig{{
			ID:   "svc1",
			Name: "Custom Service Renamed",
			Href: "https://svc.lan",
			Widget: &WidgetConfig{
				Type:    "http-json",
				URL:     "https://svc.lan/status",
				Options: map[string]any{"body_token": "keep-me"},
			},
		}},
	}}
	if _, err := mgr.ApplyBoardLayoutWithClears("main", snap.Revision, nil, updatedGroups, nil); err != nil {
		t.Fatalf("ApplyBoardLayoutWithClears: %v", err)
	}
	if _, err := mgr.SetBoardKioskToken("main", "${secret:kiosk_main}"); err != nil {
		t.Fatalf("SetBoardKioskToken: %v", err)
	}
	rawBytes, _ := os.ReadFile(mgr.MainPath())
	raw := string(rawBytes)
	for _, want := range []string{"# Keep group comment", "# Keep item comment", "custom_tile_flag: true", "secret_sauce: xyz", "kiosk_token: ${secret:kiosk_main}"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("expected %q preserved in deck.yaml, got:\n%s", want, raw)
		}
	}
}

func TestSecondBoardKeepsMainAccessAndKiosk(t *testing.T) {
	for _, tc := range []struct{ name, yaml, wantView, wantEdit string }{
		{"admins only", "version: 1\naccess:\n  view: [role:admin]\nkiosk: true\nkiosk_token: ${secret:kiosk_main}\ngroups: []\n", "role:admin", "role:admin"},
		{"defaults keep editors", "version: 1\nkiosk: true\nkiosk_token: ${secret:kiosk_main}\ngroups: []\n", "public", "role:admin,role:editor"},
		{"no tiles", "version: 1\naccess:\n  view: [role:admin]\nkiosk: true\nkiosk_token: ${secret:kiosk_main}\n", "role:admin", "role:admin"},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "deck.yaml"), []byte(tc.yaml), 0o640); err != nil {
			t.Fatal(err)
		}
		mgr := NewManager(dir)
		snap, err := mgr.Load()
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		snap, err = mgr.CreateBoard(snap.Revision, "second", "Second", false, nil)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		main := snap.Config.Boards["main"]
		if main == nil || !main.Kiosk || main.KioskToken != "${secret:kiosk_main}" {
			t.Fatalf("%s: kiosk lost: %+v", tc.name, main)
		}
		for _, b := range snap.Config.EffectiveBoards() {
			if b.Slug != "main" {
				continue
			}
			view, edit := strings.Join(b.Access.View, ","), strings.Join(b.Access.Edit, ",")
			if view != tc.wantView || edit != tc.wantEdit {
				t.Fatalf("%s: view=%s edit=%s", tc.name, view, edit)
			}
		}
		if snap.Config.Kiosk || snap.Config.KioskToken != "" || len(snap.Config.Access.View) != 0 {
			t.Fatalf("%s: orphaned top-level keys remain", tc.name)
		}
	}
}

func TestTabSecretsFollowTheirTabNotItsPosition(t *testing.T) {
	tab := func(label, url, key string) TabWidgetConfig {
		return TabWidgetConfig{Label: label, Widget: WidgetConfig{Type: "http-json", URL: url, APIKey: key}}
	}
	a, b := tab("A", "https://a.lan", "${secret:ka}"), tab("B", "https://b.lan", "${secret:kb}")
	redacted := func(label, url string) TabWidgetConfig { return tab(label, url, "") }
	for _, tc := range []struct {
		name string
		next []TabWidgetConfig
		want []string
	}{
		{"remove first", []TabWidgetConfig{redacted("B", "https://b.lan")}, []string{"${secret:kb}"}},
		{"reorder", []TabWidgetConfig{redacted("B", "https://b.lan"), redacted("A", "https://a.lan")}, []string{"${secret:kb}", "${secret:ka}"}},
		{"rename", []TabWidgetConfig{redacted("A2", "https://a.lan"), redacted("B", "https://b.lan")}, []string{"${secret:ka}", "${secret:kb}"}},
		{"url edited in place", []TabWidgetConfig{redacted("A", "https://a2.lan"), redacted("B", "https://b.lan")}, []string{"${secret:ka}", "${secret:kb}"}},
		{"new tab first", []TabWidgetConfig{redacted("N", "https://n.lan"), redacted("A", "https://a.lan"), redacted("B", "https://b.lan")}, []string{"", "${secret:ka}", "${secret:kb}"}},
		{"replaced by another", []TabWidgetConfig{redacted("N", "https://n.lan"), redacted("B", "https://b.lan")}, []string{"", "${secret:kb}"}},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "deck.yaml"), []byte("version: 1\ngroups:\n  - name: G\n    items: []\n"), 0o640); err != nil {
			t.Fatal(err)
		}
		mgr := NewManager(dir)
		snap, err := mgr.Load()
		if err != nil {
			t.Fatal(err)
		}
		save := func(tabs []TabWidgetConfig) {
			g := []GroupConfig{{Name: "G", Items: []ItemConfig{{ID: "t", Name: "T", W: 4, H: 2, Widget: &WidgetConfig{Type: "tabs", Tabs: tabs}}}}}
			if snap, err = mgr.ApplyBoardLayoutWithClears("main", snap.Revision, nil, g, nil); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
		}
		save([]TabWidgetConfig{a, b})
		save(tc.next)
		got := snap.Config.Groups[0].Items[0].Widget.Tabs
		for i, want := range tc.want {
			if got[i].Widget.APIKey != want {
				t.Fatalf("%s: tab %d api_key=%q want %q", tc.name, i, got[i].Widget.APIKey, want)
			}
		}
	}
}
