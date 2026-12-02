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
}
