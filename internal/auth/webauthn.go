package auth

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"deck/internal/store"
)

// PasskeySummary describes a stored WebAuthn credential without exposing key material.
type PasskeySummary struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	SignCount uint32 `json:"sign_count"`
	CreatedAt string `json:"created_at"`
}

type waUser struct {
	username    string
	displayName string
	creds       []webauthn.Credential
}

func (u waUser) WebAuthnID() []byte                         { return []byte("deck:" + u.username) }
func (u waUser) WebAuthnName() string                       { return u.username }
func (u waUser) WebAuthnDisplayName() string                { return u.displayName }
func (u waUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

type ceremonyEntry struct {
	username string
	session  *webauthn.SessionData
	expires  time.Time
}

// PasskeyManager manages opt-in SQLite-backed WebAuthn Passkeys with signCount clone detection.
type PasskeyManager struct {
	db         *store.DB
	mu         sync.Mutex
	ceremonies map[string]ceremonyEntry
}

// NewPasskeyManager creates a PasskeyManager backed by opt-in SQLite.
func NewPasskeyManager(db *store.DB) *PasskeyManager {
	return &PasskeyManager{
		db:         db,
		ceremonies: map[string]ceremonyEntry{},
	}
}

func webauthnForRequest(r *http.Request) (*webauthn.WebAuthn, error) {
	host := r.Host
	if i := strings.IndexByte(host, ':'); i >= 0 {
		host = host[:i]
	}
	if host == "" {
		host = "localhost"
	}
	if net.ParseIP(host) != nil {
		return nil, errors.New("passkeys require a domain name or localhost (WebAuthn does not allow raw IP hosts)")
	}
	scheme := "http"
	if isHTTPSRequest(r) {
		scheme = "https"
	}
	origin := scheme + "://" + r.Host
	return webauthn.New(&webauthn.Config{
		RPDisplayName: "Deck",
		RPID:          host,
		RPOrigins:     []string{origin},
	})
}

// BeginRegistration starts passkey creation for an authenticated local user (creating a user record if bootstrap admin).
func (p *PasskeyManager) BeginRegistration(ctx context.Context, r *http.Request, username string) (*protocol.CredentialCreation, string, error) {
	wa, err := webauthnForRequest(r)
	if err != nil {
		return nil, "", err
	}
	if err := p.ensureUserRow(ctx, username); err != nil {
		return nil, "", err
	}
	u, err := p.loadUser(ctx, username)
	if err != nil {
		return nil, "", err
	}
	opts, session, err := wa.BeginRegistration(u)
	if err != nil {
		return nil, "", err
	}
	cid := randB64(18)
	p.saveCeremony(cid, username, session)
	return opts, cid, nil
}

func (p *PasskeyManager) ensureUserRow(ctx context.Context, username string) error {
	db, err := p.db.Open()
	if err != nil {
		return err
	}
	var exists int
	if err := db.QueryRowContext(ctx, `SELECT 1 FROM users WHERE username = ?`, username).Scan(&exists); err == nil {
		return nil
	}
	_, err = db.ExecContext(ctx,
		`INSERT OR IGNORE INTO users (username, display_name, role, groups_json, password_hash, created_at) VALUES (?, ?, ?, ?, '', ?)`,
		username, "Admin", RoleAdmin, "[]", time.Now().UTC().Format(time.RFC3339))
	return err
}

// FinishRegistration verifies attestation and stores the credential in SQLite.
func (p *PasskeyManager) FinishRegistration(ctx context.Context, r *http.Request, cid, name string) error {
	entry, ok := p.popCeremony(cid)
	if !ok {
		return errors.New("passkey challenge expired")
	}
	wa, err := webauthnForRequest(r)
	if err != nil {
		return err
	}
	u, err := p.loadUser(ctx, entry.username)
	if err != nil {
		return err
	}
	cred, err := wa.FinishRegistration(u, *entry.session, r)
	if err != nil {
		return err
	}
	return p.saveCredential(ctx, entry.username, name, cred)
}

// BeginLogin starts a passwordless/passkey sign-in ceremony with a uniform error to prevent user enumeration.
func (p *PasskeyManager) BeginLogin(ctx context.Context, r *http.Request, username string) (*protocol.CredentialAssertion, string, error) {
	wa, err := webauthnForRequest(r)
	if err != nil {
		return nil, "", err
	}
	u, err := p.loadUser(ctx, username)
	if err != nil || len(u.creds) == 0 {
		return nil, "", errors.New("passkey sign-in unavailable for this account")
	}
	opts, session, err := wa.BeginLogin(u)
	if err != nil {
		return nil, "", err
	}
	cid := randB64(18)
	p.saveCeremony(cid, username, session)
	return opts, cid, nil
}

// FinishLogin verifies WebAuthn assertion and enforces monotonic signCount clone detection.
func (p *PasskeyManager) FinishLogin(ctx context.Context, r *http.Request, cid string) (Actor, error) {
	entry, ok := p.popCeremony(cid)
	if !ok {
		return Actor{}, errors.New("passkey challenge expired")
	}
	wa, err := webauthnForRequest(r)
	if err != nil {
		return Actor{}, err
	}
	u, err := p.loadUser(ctx, entry.username)
	if err != nil {
		return Actor{}, err
	}
	cred, err := wa.FinishLogin(u, *entry.session, r)
	if err != nil {
		return Actor{}, err
	}
	if cred.Authenticator.CloneWarning {
		return Actor{}, errors.New("passkey clone warning: authenticator signCount regressed")
	}
	if err := p.updateSignCount(ctx, cred.ID, cred.Authenticator.SignCount); err != nil {
		return Actor{}, err
	}
	db, err := p.db.Open()
	if err != nil {
		return Actor{}, err
	}
	var role, gJSON string
	if err := db.QueryRowContext(ctx, `SELECT role, groups_json FROM users WHERE username = ?`, u.username).Scan(&role, &gJSON); err != nil {
		return Actor{}, err
	}
	var groups []string
	_ = json.Unmarshal([]byte(gJSON), &groups)
	return Actor{
		Subject:       u.username,
		DisplayName:   u.displayName,
		Role:          role,
		Groups:        groups,
		Authenticated: true,
		AuthSource:    "passkey",
	}, nil
}

// ListPasskeys returns passkeys owned by username.
func (p *PasskeyManager) ListPasskeys(ctx context.Context, username string) ([]PasskeySummary, error) {
	if !p.db.Exists() {
		return nil, nil
	}
	db, err := p.db.Open()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id, name, sign_count, created_at FROM passkeys WHERE username = ? ORDER BY created_at DESC`, username)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PasskeySummary
	for rows.Next() {
		var s PasskeySummary
		if err := rows.Scan(&s.ID, &s.Name, &s.SignCount, &s.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// DeletePasskey removes a passkey while guarding against deleting a user's only auth factor.
func (p *PasskeyManager) DeletePasskey(ctx context.Context, username, id string) error {
	if !p.db.Exists() {
		return sql.ErrNoRows
	}
	db, err := p.db.Open()
	if err != nil {
		return err
	}
	var hash string
	if err := db.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE username = ?`, username).Scan(&hash); err != nil {
		return err
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM passkeys WHERE username = ?`, username).Scan(&count); err != nil {
		return err
	}
	if count <= 1 && hash == "" {
		return errors.New("cannot delete your last passkey when no password is set")
	}
	_, err = db.ExecContext(ctx, `DELETE FROM passkeys WHERE id = ? AND username = ?`, id, username)
	return err
}

func (p *PasskeyManager) loadUser(ctx context.Context, username string) (waUser, error) {
	db, err := p.db.Open()
	if err != nil {
		return waUser{}, err
	}
	var dn string
	if err := db.QueryRowContext(ctx, `SELECT display_name FROM users WHERE username = ?`, username).Scan(&dn); err != nil {
		return waUser{}, err
	}
	if dn == "" {
		dn = username
	}
	rows, err := db.QueryContext(ctx, `SELECT credential_json FROM passkeys WHERE username = ?`, username)
	if err != nil {
		return waUser{}, err
	}
	defer rows.Close()
	var creds []webauthn.Credential
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err == nil {
			var c webauthn.Credential
			if json.Unmarshal([]byte(raw), &c) == nil {
				creds = append(creds, c)
			}
		}
	}
	return waUser{username: username, displayName: dn, creds: creds}, rows.Err()
}

func (p *PasskeyManager) saveCredential(ctx context.Context, username, name string, cred *webauthn.Credential) error {
	db, err := p.db.Open()
	if err != nil {
		return err
	}
	if strings.TrimSpace(name) == "" {
		name = "Passkey"
	}
	id := base64.RawURLEncoding.EncodeToString(cred.ID)
	raw, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx,
		`INSERT INTO passkeys (id, username, name, credential_json, sign_count, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, username, name, string(raw), cred.Authenticator.SignCount, time.Now().UTC().Format(time.RFC3339))
	return err
}

func (p *PasskeyManager) updateSignCount(ctx context.Context, credID []byte, newCount uint32) error {
	db, err := p.db.Open()
	if err != nil {
		return err
	}
	id := base64.RawURLEncoding.EncodeToString(credID)
	var oldCount uint32
	var raw string
	if err := db.QueryRowContext(ctx, `SELECT sign_count, credential_json FROM passkeys WHERE id = ?`, id).Scan(&oldCount, &raw); err != nil {
		return err
	}
	if oldCount > 0 && newCount <= oldCount {
		return errors.New("passkey signCount did not advance (possible cloned authenticator)")
	}
	var c webauthn.Credential
	if json.Unmarshal([]byte(raw), &c) == nil {
		c.Authenticator.SignCount = newCount
		if updated, err := json.Marshal(c); err == nil {
			raw = string(updated)
		}
	}
	_, err = db.ExecContext(ctx, `UPDATE passkeys SET sign_count = ?, credential_json = ? WHERE id = ?`, newCount, raw, id)
	return err
}

func (p *PasskeyManager) saveCeremony(cid, username string, sess *webauthn.SessionData) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	for k, v := range p.ceremonies {
		if now.After(v.expires) {
			delete(p.ceremonies, k)
		}
	}
	p.ceremonies[cid] = ceremonyEntry{username: username, session: sess, expires: now.Add(5 * time.Minute)}
}

func (p *PasskeyManager) popCeremony(cid string) (ceremonyEntry, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.ceremonies[cid]
	if ok {
		delete(p.ceremonies, cid)
	}
	if !ok || time.Now().After(e.expires) {
		return ceremonyEntry{}, false
	}
	return e, true
}
