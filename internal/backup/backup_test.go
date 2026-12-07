package backup

import (
	"os"
	"path/filepath"
	"testing"

	"deck/internal/config"
)

func TestEncryptedBackupExportAndRestore(t *testing.T) {
	srcDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(srcDir, "deck.yaml"), []byte("version: 1\ntitle: Original\ngroups:\n  - name: Core\n    items:\n      - id: svc\n        name: Svc\n        href: https://svc.lan\n"), 0o640)
	_ = os.WriteFile(filepath.Join(srcDir, "custom.css"), []byte("/* custom */\n"), 0o640)
	_ = config.SetSecretKey(srcDir, "api_tok", "top-secret-token")

	bundle, err := ExportBundle(srcDir, "passphrase-123")
	if err != nil {
		t.Fatalf("ExportBundle: %v", err)
	}
	prev, err := PreviewBundle(bundle)
	if err != nil || !prev.HasEncryptedSec {
		t.Fatalf("PreviewBundle: err=%v prev=%+v", err, prev)
	}

	dstDir := t.TempDir()
	mgr := config.NewManager(dstDir)
	if _, err := RestoreBundle(mgr, bundle, "wrong-pass"); err == nil {
		t.Fatal("expected wrong passphrase to fail")
	}
	snap, err := RestoreBundle(mgr, bundle, "passphrase-123")
	if err != nil {
		t.Fatalf("RestoreBundle: %v", err)
	}
	if snap.Config.Title != "Original" {
		t.Fatalf("unexpected restored title: %q", snap.Config.Title)
	}
	sec, err := config.LoadSecrets(dstDir)
	if err != nil || sec.Keys["api_tok"] != "top-secret-token" {
		t.Fatalf("expected decrypted secret restored, got %+v err=%v", sec, err)
	}

	// C10: Invalid bundle restore MUST leave existing live deck.yaml and custom.css untouched.
	badSrc := t.TempDir()
	_ = os.WriteFile(filepath.Join(badSrc, "deck.yaml"), []byte("version: 1\ncols: 999\ngroups: []\n"), 0o640)
	_ = os.WriteFile(filepath.Join(badSrc, "custom.css"), []byte("/* tampered css */\n"), 0o640)
	badBundle, err := ExportBundle(badSrc, "")
	if err != nil {
		t.Fatalf("ExportBundle bad: %v", err)
	}
	if _, err := RestoreBundle(mgr, badBundle, ""); err == nil {
		t.Fatal("expected invalid backup bundle restore to fail")
	}
	afterDeck, _ := os.ReadFile(filepath.Join(dstDir, "deck.yaml"))
	afterCSS, _ := os.ReadFile(filepath.Join(dstDir, "custom.css"))
	if !stringsContains(string(afterDeck), "Original") {
		t.Fatalf("C10 regression: existing deck.yaml overwritten by invalid restore: %s", string(afterDeck))
	}
	if string(afterCSS) != "/* custom */\n" {
		t.Fatalf("C10 regression: existing custom.css overwritten by invalid restore: %q", string(afterCSS))
	}
}

func stringsContains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || indexStr(s, sub) >= 0)
}

func indexStr(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
