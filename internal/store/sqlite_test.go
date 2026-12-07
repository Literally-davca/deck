package store

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestGetUserNotePreservesZeroDB(t *testing.T) {
	dir := t.TempDir()
	db := NewLazy(dir)
	t.Cleanup(func() { _ = db.Close() })

	if db.Exists() {
		t.Fatalf("expected Exists() == false before any write")
	}

	note, ok, err := db.GetUserNote(context.Background(), "alice", "home", "notes-1")
	if err != nil {
		t.Fatalf("GetUserNote returned unexpected error: %v", err)
	}
	if ok {
		t.Fatalf("expected ok == false when deck.db does not exist, got true (%+v)", note)
	}
	if note != (UserNote{}) {
		t.Fatalf("expected zero UserNote, got %+v", note)
	}
	if db.Exists() {
		t.Fatalf("expected Exists() == false after read on missing DB")
	}
	if _, statErr := os.Stat(filepath.Join(dir, "deck.db")); !os.IsNotExist(statErr) {
		t.Fatalf("expected deck.db not to be created on disk, stat err = %v", statErr)
	}
}

func TestUpsertUserNoteCreatesDBWithPermissionsAndUpdates(t *testing.T) {
	dir := t.TempDir()
	db := NewLazy(dir)
	t.Cleanup(func() { _ = db.Close() })

	ctx := context.Background()
	first := UserNote{
		UserID:    "alice",
		BoardSlug: "homelab",
		ItemID:    "quick-notes",
		Content:   "# Checklist\n- [ ] Check UPS",
		UpdatedAt: 1700000100,
	}
	if err := db.UpsertUserNote(ctx, first); err != nil {
		t.Fatalf("UpsertUserNote failed: %v", err)
	}
	if !db.Exists() {
		t.Fatalf("expected deck.db to exist after UpsertUserNote")
	}

	// Verify 0600 permissions on POSIX systems where mode bits are enforced.
	if runtime.GOOS != "windows" {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			p := filepath.Join(dir, "deck.db"+suffix)
			info, err := os.Stat(p)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				t.Fatalf("stat %s: %v", p, err)
			}
			if perm := info.Mode().Perm(); perm != 0o600 {
				t.Fatalf("expected %s mode 0600, got %#o", p, perm)
			}
		}
	}

	got, ok, err := db.GetUserNote(ctx, "alice", "homelab", "quick-notes")
	if err != nil {
		t.Fatalf("GetUserNote failed: %v", err)
	}
	if !ok {
		t.Fatalf("expected ok == true after UpsertUserNote")
	}
	if got != first {
		t.Fatalf("GetUserNote mismatch: got %+v, want %+v", got, first)
	}

	// Update existing note and verify UPSERT replaces content & updated_at cleanly.
	updated := UserNote{
		UserID:    "alice",
		BoardSlug: "homelab",
		ItemID:    "quick-notes",
		Content:   "# Checklist\n- [x] Check UPS",
		UpdatedAt: 1700000200,
	}
	if err := db.UpsertUserNote(ctx, updated); err != nil {
		t.Fatalf("UpsertUserNote update failed: %v", err)
	}
	got, ok, err = db.GetUserNote(ctx, "alice", "homelab", "quick-notes")
	if err != nil || !ok {
		t.Fatalf("GetUserNote after update failed: ok=%v err=%v", ok, err)
	}
	if got != updated {
		t.Fatalf("updated note mismatch: got %+v, want %+v", got, updated)
	}

	// Verify default UpdatedAt population when omitted (0) and empty content persistence.
	cleared := UserNote{
		UserID:    "alice",
		BoardSlug: "homelab",
		ItemID:    "quick-notes",
		Content:   "",
	}
	if err := db.UpsertUserNote(ctx, cleared); err != nil {
		t.Fatalf("UpsertUserNote clear failed: %v", err)
	}
	got, ok, err = db.GetUserNote(ctx, "alice", "homelab", "quick-notes")
	if err != nil || !ok {
		t.Fatalf("GetUserNote after clear failed: ok=%v err=%v", ok, err)
	}
	if got.Content != "" {
		t.Fatalf("expected empty content, got %q", got.Content)
	}
	if got.UpdatedAt <= 0 {
		t.Fatalf("expected auto-populated UpdatedAt > 0, got %d", got.UpdatedAt)
	}

	// Verify persistence across reopening a fresh handle.
	if err := db.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	reopened := NewLazy(dir)
	t.Cleanup(func() { _ = reopened.Close() })
	got2, ok2, err2 := reopened.GetUserNote(ctx, "alice", "homelab", "quick-notes")
	if err2 != nil || !ok2 {
		t.Fatalf("GetUserNote after reopen failed: ok=%v err=%v", ok2, err2)
	}
	if got2 != got {
		t.Fatalf("reopened note mismatch: got %+v, want %+v", got2, got)
	}
}

func TestUserNoteStrictScoping(t *testing.T) {
	dir := t.TempDir()
	db := NewLazy(dir)
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()

	noteA := UserNote{
		UserID:    "userA",
		BoardSlug: "shared-board",
		ItemID:    "tile-1",
		Content:   "userA secret note",
		UpdatedAt: 1700001000,
	}
	if err := db.UpsertUserNote(ctx, noteA); err != nil {
		t.Fatalf("UpsertUserNote userA failed: %v", err)
	}

	// userB cannot read userA's note on the exact same board & item.
	if got, ok, err := db.GetUserNote(ctx, "userB", "shared-board", "tile-1"); err != nil || ok || got != (UserNote{}) {
		t.Fatalf("expected userB not to see userA note, got (%+v, %v, %v)", got, ok, err)
	}

	// userB saving on the same board & item does not overwrite userA's note.
	noteB := UserNote{
		UserID:    "userB",
		BoardSlug: "shared-board",
		ItemID:    "tile-1",
		Content:   "userB private note",
		UpdatedAt: 1700002000,
	}
	if err := db.UpsertUserNote(ctx, noteB); err != nil {
		t.Fatalf("UpsertUserNote userB failed: %v", err)
	}

	// Same user on different boardSlug or different itemID (including tab-scoped itemID) is isolated.
	noteOtherBoard := UserNote{
		UserID:    "userA",
		BoardSlug: "other-board",
		ItemID:    "tile-1",
		Content:   "other board note",
		UpdatedAt: 1700003000,
	}
	noteOtherTab := UserNote{
		UserID:    "userA",
		BoardSlug: "shared-board",
		ItemID:    "tile-1:tab:0",
		Content:   "tab 0 note",
		UpdatedAt: 1700004000,
	}
	if err := db.UpsertUserNote(ctx, noteOtherBoard); err != nil {
		t.Fatalf("UpsertUserNote other board failed: %v", err)
	}
	if err := db.UpsertUserNote(ctx, noteOtherTab); err != nil {
		t.Fatalf("UpsertUserNote other tab failed: %v", err)
	}

	for _, tc := range []struct {
		name string
		want UserNote
	}{
		{"userA shared-board tile-1", noteA},
		{"userB shared-board tile-1", noteB},
		{"userA other-board tile-1", noteOtherBoard},
		{"userA shared-board tile-1:tab:0", noteOtherTab},
	} {
		got, ok, err := db.GetUserNote(ctx, tc.want.UserID, tc.want.BoardSlug, tc.want.ItemID)
		if err != nil || !ok {
			t.Fatalf("%s: GetUserNote failed: ok=%v err=%v", tc.name, ok, err)
		}
		if got != tc.want {
			t.Fatalf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}

	// Missing key dimensions must not read or write cross-scope rows.
	if _, ok, err := db.GetUserNote(ctx, "", "shared-board", "tile-1"); err != nil || ok {
		t.Fatalf("expected empty userID read to return false/nil, got ok=%v err=%v", ok, err)
	}
	for _, invalid := range []UserNote{
		{UserID: "", BoardSlug: "shared-board", ItemID: "tile-1", Content: "bad"},
		{UserID: "userA", BoardSlug: "", ItemID: "tile-1", Content: "bad"},
		{UserID: "userA", BoardSlug: "shared-board", ItemID: "", Content: "bad"},
	} {
		if err := db.UpsertUserNote(ctx, invalid); err == nil {
			t.Fatalf("expected error for invalid note %+v", invalid)
		}
	}
}
