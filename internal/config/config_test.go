package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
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
