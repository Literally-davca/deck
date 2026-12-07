package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// DB wraps an opt-in pure-Go SQLite database (deck.db) opened lazily only when features
// requiring mutable per-user state (local multi-user accounts, Passkeys, SQLite audit, personal bookmarks) are enabled.
type DB struct {
	mu      sync.Mutex
	dataDir string
	db      *sql.DB
}

// NewLazy creates a lazy SQLite handle without creating deck.db on disk until Open() is called.
func NewLazy(dataDir string) *DB {
	return &DB{dataDir: dataDir}
}

// Exists reports whether deck.db already exists on disk.
func (d *DB) Exists() bool {
	_, err := os.Stat(filepath.Join(d.dataDir, "deck.db"))
	return err == nil
}

// Open opens (or creates) deck.db with WAL mode and 0600 permissions, running idempotent migrations.
func (d *DB) Open() (*sql.DB, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.db != nil {
		return d.db, nil
	}
	if err := os.MkdirAll(d.dataDir, 0o750); err != nil {
		return nil, err
	}
	dbPath := filepath.Join(d.dataDir, "deck.db")
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)", filepath.ToSlash(dbPath))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	_ = dbPath
	d.db = db
	d.TightenPermissions()
	return d.db, nil
}

// TightenPermissions enforces 0600 mode on deck.db and its -wal/-shm sidecar files.
func (d *DB) TightenPermissions() {
	if d == nil || d.dataDir == "" {
		return
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		p := filepath.Join(d.dataDir, "deck.db"+suffix)
		_ = os.Chmod(p, 0o600)
	}
}

// Close closes the underlying SQLite handle if opened.
func (d *DB) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.db == nil {
		d.TightenPermissions()
		return nil
	}
	err := d.db.Close()
	d.db = nil
	d.TightenPermissions()
	return err
}

func migrate(db *sql.DB) error {
	const schema = `
CREATE TABLE IF NOT EXISTS users (
	username TEXT PRIMARY KEY,
	display_name TEXT NOT NULL DEFAULT '',
	role TEXT NOT NULL DEFAULT 'viewer',
	groups_json TEXT NOT NULL DEFAULT '[]',
	password_hash TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
	id TEXT PRIMARY KEY,
	username TEXT NOT NULL REFERENCES users(username) ON DELETE CASCADE,
	expires_at TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(username);
CREATE TABLE IF NOT EXISTS passkeys (
	id TEXT PRIMARY KEY,
	username TEXT NOT NULL REFERENCES users(username) ON DELETE CASCADE,
	name TEXT NOT NULL DEFAULT 'Passkey',
	credential_json TEXT NOT NULL,
	sign_count INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_passkeys_user ON passkeys(username);
CREATE TABLE IF NOT EXISTS audit_log (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	ts TEXT NOT NULL,
	actor TEXT NOT NULL,
	action TEXT NOT NULL,
	target TEXT NOT NULL DEFAULT '',
	ip TEXT NOT NULL DEFAULT '',
	detail TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_audit_ts ON audit_log(ts DESC);
CREATE TABLE IF NOT EXISTS personal_bookmarks (
	id TEXT PRIMARY KEY,
	username TEXT NOT NULL,
	title TEXT NOT NULL,
	href TEXT NOT NULL,
	icon TEXT NOT NULL DEFAULT '',
	sort_order INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_bookmarks_user ON personal_bookmarks(username, sort_order);
`
	_, err := db.Exec(schema)
	return err
}

// UserRecord stores minimal local user identity without superfluous PII.
type UserRecord struct {
	Username     string   `json:"username"`
	DisplayName  string   `json:"display_name"`
	Role         string   `json:"role"`
	Groups       []string `json:"groups"`
	PasswordHash string   `json:"-"`
	CreatedAt    string   `json:"created_at"`
}

// BookmarkRecord stores a viewer's private pinned bookmark on shared boards.
type BookmarkRecord struct {
	ID        string `json:"id"`
	Username  string `json:"username"`
	Title     string `json:"title"`
	Href      string `json:"href"`
	Icon      string `json:"icon,omitempty"`
	SortOrder int    `json:"sort_order"`
	CreatedAt string `json:"created_at"`
}

// ListPersonalBookmarks returns personal pinned links for username.
func (d *DB) ListPersonalBookmarks(ctx context.Context, username string) ([]BookmarkRecord, error) {
	if !d.Exists() {
		return nil, nil
	}
	db, err := d.Open()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id, username, title, href, icon, sort_order, created_at FROM personal_bookmarks WHERE username = ? ORDER BY sort_order ASC, created_at ASC`, username)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BookmarkRecord
	for rows.Next() {
		var r BookmarkRecord
		if err := rows.Scan(&r.ID, &r.Username, &r.Title, &r.Href, &r.Icon, &r.SortOrder, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AddPersonalBookmark inserts a private pinned link for username.
func (d *DB) AddPersonalBookmark(ctx context.Context, b BookmarkRecord) error {
	db, err := d.Open()
	if err != nil {
		return err
	}
	if b.CreatedAt == "" {
		b.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO personal_bookmarks (id, username, title, href, icon, sort_order, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		b.ID, b.Username, b.Title, b.Href, b.Icon, b.SortOrder, b.CreatedAt)
	d.TightenPermissions()
	return err
}

// DeletePersonalBookmark removes a personal bookmark owned by username.
func (d *DB) DeletePersonalBookmark(ctx context.Context, username, id string) error {
	if !d.Exists() {
		return errors.New("not found")
	}
	db, err := d.Open()
	if err != nil {
		return err
	}
	res, err := db.ExecContext(ctx, `DELETE FROM personal_bookmarks WHERE id = ? AND username = ?`, id, username)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
