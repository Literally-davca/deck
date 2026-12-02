package audit

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"deck/internal/store"
)

const maxAuditFileBytes = 2 * 1024 * 1024 // 2 MiB bounded JSONL rotation

// Event describes one security or configuration audit entry (never contains secret values).
type Event struct {
	TS     string `json:"ts"`
	Actor  string `json:"actor"`
	Action string `json:"action"`
	Target string `json:"target,omitempty"`
	IP     string `json:"ip,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Logger writes audit entries either to bounded JSONL (zero-DB) or opt-in SQLite.
type Logger struct {
	mu      sync.Mutex
	dataDir string
	db      *store.DB
	mode    string // jsonl | sqlite | off
}

// NewLogger creates an audit logger. Defaults to bounded JSONL when mode is empty.
func NewLogger(dataDir string, db *store.DB, mode string) *Logger {
	if mode == "" {
		mode = "jsonl"
	}
	return &Logger{dataDir: dataDir, db: db, mode: mode}
}

// SetMode switches audit storage mode at runtime on config reload.
func (l *Logger) SetMode(mode string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if mode == "" {
		mode = "jsonl"
	}
	l.mode = mode
}

// Record persists one audit event safely.
func (l *Logger) Record(ctx context.Context, ev Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.mode == "off" {
		return
	}
	if ev.TS == "" {
		ev.TS = time.Now().UTC().Format(time.RFC3339)
	}
	if ev.Actor == "" {
		ev.Actor = "anonymous"
	}
	if l.mode == "sqlite" && l.db != nil {
		if sqldb, err := l.db.Open(); err == nil {
			_, _ = sqldb.ExecContext(ctx,
				`INSERT INTO audit_log (ts, actor, action, target, ip, detail) VALUES (?, ?, ?, ?, ?, ?)`,
				ev.TS, ev.Actor, ev.Action, ev.Target, ev.IP, ev.Detail)
			return
		}
	}
	_ = l.appendJSONL(ev)
}

func (l *Logger) appendJSONL(ev Event) error {
	if err := os.MkdirAll(l.dataDir, 0o750); err != nil {
		return err
	}
	p := filepath.Join(l.dataDir, "audit.jsonl")
	if fi, err := os.Stat(p); err == nil && fi.Size() >= maxAuditFileBytes {
		_ = os.Rename(p, p+".1")
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	line, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	return err
}

// Recent returns up to limit most recent audit events (newest first).
func (l *Logger) Recent(ctx context.Context, limit int) ([]Event, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if l.mode == "sqlite" && l.db != nil && l.db.Exists() {
		sqldb, err := l.db.Open()
		if err == nil {
			rows, err := sqldb.QueryContext(ctx, `SELECT ts, actor, action, target, ip, detail FROM audit_log ORDER BY id DESC LIMIT ?`, limit)
			if err == nil {
				defer rows.Close()
				var out []Event
				for rows.Next() {
					var e Event
					if err := rows.Scan(&e.TS, &e.Actor, &e.Action, &e.Target, &e.IP, &e.Detail); err == nil {
						out = append(out, e)
					}
				}
				return out, rows.Err()
			}
		}
	}
	p := filepath.Join(l.dataDir, "audit.jsonl")
	f, err := os.Open(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	var all []Event
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e Event
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			all = append(all, e)
		}
	}
	// Reverse to newest-first and cap at limit.
	for i, j := 0, len(all)-1; i < j; i, j = i+1, j-1 {
		all[i], all[j] = all[j], all[i]
	}
	if len(all) > limit {
		all = all[:limit]
	}
	return all, sc.Err()
}
