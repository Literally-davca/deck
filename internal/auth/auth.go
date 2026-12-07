package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"

	"deck/internal/config"
	"deck/internal/store"
)

const (
	SessionCookieName = "deck_session"
	CSRFCookieName    = "deck_csrf"
	CSRFHeader        = "X-Deck-CSRF"
	MinPasswordLen    = 8

	argonMemory  = 46 * 1024
	argonTime    = 1
	argonThreads = 1
	argonKeyLen  = 32
	saltLen      = 16

	rateLimitMax    = 5
	rateLimitWindow = 5 * time.Minute
)

var (
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrRateLimited        = errors.New("too many failed sign-in attempts, please wait 5 minutes")
	ErrLastAdmin          = errors.New("cannot remove or demote the last admin user")
	ErrUserExists         = errors.New("user already exists")
)

type statelessTokenPayload struct {
	Subject     string   `json:"sub"`
	DisplayName string   `json:"dn,omitempty"`
	Role        string   `json:"role"`
	Groups      []string `json:"grp,omitempty"`
	Source      string   `json:"src"`
	SessionID   string   `json:"sid,omitempty"`
	ExpiresAt   int64    `json:"exp"`
}

type failBucket struct {
	attempts []time.Time
}

// Service manages authentication, stateless/SQLite sessions, forward-auth, and onboarding lock.
type Service struct {
	cfgMgr *config.Manager
	db     *store.DB

	mu             sync.Mutex
	bootstrapToken string
	fails          map[string]*failBucket
	sessionTTL     time.Duration
	argonSem       chan struct{}
}

// NewService initializes the auth service.
func NewService(cfgMgr *config.Manager, db *store.DB) *Service {
	return &Service{
		cfgMgr:     cfgMgr,
		db:         db,
		fails:      map[string]*failBucket{},
		sessionTTL: 7 * 24 * time.Hour,
		argonSem:   make(chan struct{}, 4),
	}
}

// NeedsPasswordRecovery reports true when deck.yaml exists with auth enabled,
// secrets.yaml has no password_hash (e.g. after DECK_RESET_AUTH=true), and no SQLite admin exists.
func (s *Service) NeedsPasswordRecovery() bool {
	if s.cfgMgr == nil || !s.cfgMgr.Exists() {
		return false
	}
	snap := s.cfgMgr.Snapshot()
	if snap == nil || snap.Config == nil || strings.EqualFold(snap.Config.Auth.Mode, "none") {
		return false
	}
	sec, err := config.LoadSecrets(s.cfgMgr.DataDir())
	if err == nil && sec.PasswordHash != "" {
		return false
	}
	if s.db != nil && s.db.Exists() {
		if db, err := s.db.Open(); err == nil {
			var count int
			if err := db.QueryRow(`SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&count); err == nil && count > 0 {
				return false
			}
		}
	}
	return true
}

// EnsureBootstrapToken generates a one-time setup or password-recovery token when needed.
func (s *Service) EnsureBootstrapToken(listenAddr string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfgMgr.Exists() && !s.NeedsPasswordRecovery() {
		s.bootstrapToken = ""
		return ""
	}
	if !isNonLoopbackListen(listenAddr) {
		return ""
	}
	if s.bootstrapToken == "" {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		s.bootstrapToken = hex.EncodeToString(b)
	}
	return s.bootstrapToken
}

// VerifyBootstrapToken checks the setup token in constant time (always true when loopback-only).
func (s *Service) VerifyBootstrapToken(presented string) bool {
	s.mu.Lock()
	want := s.bootstrapToken
	s.mu.Unlock()
	if want == "" {
		return true
	}
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(presented)), []byte(want)) == 1
}

// ClearBootstrapToken permanently disables the setup token once onboarding completes.
func (s *Service) ClearBootstrapToken() {
	s.mu.Lock()
	s.bootstrapToken = ""
	s.mu.Unlock()
}

func isNonLoopbackListen(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return true
	}
	host = strings.Trim(host, "[]")
	if host == "" || host == "0.0.0.0" || host == "::" {
		return true
	}
	ip := net.ParseIP(host)
	if ip != nil {
		return !ip.IsLoopback()
	}
	return !strings.EqualFold(host, "localhost")
}

// HashPassword encodes password using OWASP Argon2id parameters.
func HashPassword(password string) (string, error) {
	if len(password) < MinPasswordLen {
		return "", fmt.Errorf("password must be at least %d characters", MinPasswordLen)
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// VerifyPassword checks password against an Argon2id PHC hash in constant time.
func VerifyPassword(password, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("unsupported password hash")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errors.New("unsupported argon2 version")
	}
	var mem, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &t, &p); err != nil {
		return false, err
	}
	b64 := base64.RawStdEncoding
	salt, err := b64.DecodeString(parts[4])
	if err != nil {
		return false, err
	}
	want, err := b64.DecodeString(parts[5])
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(password), salt, t, mem, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// CheckRateLimit returns ErrRateLimited if clientIP has exceeded 5 failed attempts in 5 minutes.
func (s *Service) CheckRateLimit(clientIP string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	b := s.fails[clientIP]
	if b == nil {
		return nil
	}
	var kept []time.Time
	for _, ts := range b.attempts {
		if now.Sub(ts) < rateLimitWindow {
			kept = append(kept, ts)
		}
	}
	b.attempts = kept
	if len(kept) >= rateLimitMax {
		return ErrRateLimited
	}
	return nil
}

// RecordFailure records a failed login attempt for clientIP.
func (s *Service) RecordFailure(clientIP string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.fails[clientIP]
	if b == nil {
		b = &failBucket{}
		s.fails[clientIP] = b
	}
	b.attempts = append(b.attempts, time.Now())
}

// ClearFailures resets rate-limit history on successful sign-in.
func (s *Service) ClearFailures(clientIP string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.fails, clientIP)
}

// consumeLoginAttempt atomically checks and records an attempt before running Argon2 so parallel bursts cannot bypass rate limiting or exhaust RAM.
func (s *Service) consumeLoginAttempt(clientIP string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	b := s.fails[clientIP]
	if b == nil {
		b = &failBucket{}
		s.fails[clientIP] = b
	}
	var kept []time.Time
	for _, ts := range b.attempts {
		if now.Sub(ts) < rateLimitWindow {
			kept = append(kept, ts)
		}
	}
	b.attempts = kept
	if len(kept) >= rateLimitMax {
		return ErrRateLimited
	}
	b.attempts = append(b.attempts, now)
	return nil
}

func (s *Service) verifyPasswordBounded(ctx context.Context, password, hash string) (bool, error) {
	if s.argonSem != nil {
		select {
		case s.argonSem <- struct{}{}:
			defer func() { <-s.argonSem }()
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	return VerifyPassword(password, hash)
}

// AuthenticatePassword verifies either single-admin secrets.yaml password or opt-in SQLite user password.
func (s *Service) AuthenticatePassword(ctx context.Context, username, password, clientIP string) (Actor, error) {
	if err := s.consumeLoginAttempt(clientIP); err != nil {
		return Actor{}, err
	}
	username = strings.TrimSpace(username)
	if username == "" {
		username = "admin"
	}

	// Check opt-in SQLite multi-user table first when DB exists.
	if s.db != nil && s.db.Exists() {
		if actor, found, ok := s.verifySQLiteUser(ctx, username, password); found {
			if ok {
				s.ClearFailures(clientIP)
				return actor, nil
			}
			return Actor{}, ErrInvalidCredentials
		}
	}

	// Fallback to single-admin hash in secrets.yaml.
	sec, err := config.LoadSecrets(s.cfgMgr.DataDir())
	if err == nil && sec.PasswordHash != "" && strings.EqualFold(username, "admin") {
		ok, vErr := s.verifyPasswordBounded(ctx, password, sec.PasswordHash)
		if vErr == nil && ok {
			s.ClearFailures(clientIP)
			return Actor{
				Subject:       "admin",
				DisplayName:   "Admin",
				Role:          RoleAdmin,
				Authenticated: true,
				AuthSource:    "local-bootstrap",
			}, nil
		}
	}

	return Actor{}, ErrInvalidCredentials
}

func (s *Service) verifySQLiteUser(ctx context.Context, username, password string) (Actor, bool, bool) {
	db, err := s.db.Open()
	if err != nil {
		return Actor{}, false, false
	}
	var displayName, role, groupsJSON, hash string
	err = db.QueryRowContext(ctx, `SELECT display_name, role, groups_json, password_hash FROM users WHERE username = ?`, username).
		Scan(&displayName, &role, &groupsJSON, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return Actor{}, false, false
	}
	if err != nil || hash == "" {
		return Actor{}, true, false
	}
	ok, err := s.verifyPasswordBounded(ctx, password, hash)
	if err != nil || !ok {
		return Actor{}, true, false
	}
	var groups []string
	_ = json.Unmarshal([]byte(groupsJSON), &groups)
	return Actor{
		Subject:       username,
		DisplayName:   displayName,
		Role:          role,
		Groups:        groups,
		Authenticated: true,
		AuthSource:    "local",
	}, true, true
}

// IssueSession creates a stateless AES-GCM cookie (or SQLite-backed session ID when backing user exists in SQLite).
func (s *Service) IssueSession(ctx context.Context, w http.ResponseWriter, r *http.Request, actor Actor) error {
	keyHex, err := config.EnsureSessionKey(s.cfgMgr.DataDir())
	if err != nil {
		return err
	}
	key, err := hex.DecodeString(keyHex)
	if err != nil || len(key) < 32 {
		return errors.New("invalid session key")
	}
	key = key[:32]

	exp := time.Now().Add(s.sessionTTL)
	var sid string
	if s.db != nil && s.db.Exists() && actor.Subject != "" && actor.AuthSource == "local" {
		sidBuf := make([]byte, 16)
		_, _ = rand.Read(sidBuf)
		candidate := hex.EncodeToString(sidBuf)
		if db, err := s.db.Open(); err == nil {
			if _, execErr := db.ExecContext(ctx, `INSERT INTO sessions (id, username, expires_at, created_at) VALUES (?, ?, ?, ?)`,
				candidate, actor.Subject, exp.UTC().Format(time.RFC3339), time.Now().UTC().Format(time.RFC3339)); execErr == nil {
				sid = candidate
			}
		}
	}

	payload := statelessTokenPayload{
		Subject:     actor.Subject,
		DisplayName: actor.DisplayName,
		Role:        actor.Role,
		Groups:      actor.Groups,
		Source:      actor.AuthSource,
		SessionID:   sid,
		ExpiresAt:   exp.Unix(),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	sealed, err := sealAESGCM(key, raw)
	if err != nil {
		return err
	}
	secure := isHTTPSRequest(r)
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    sealed,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		Expires:  exp,
	})
	// Set readable double-submit CSRF cookie.
	csrfBuf := make([]byte, 16)
	_, _ = rand.Read(csrfBuf)
	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookieName,
		Value:    hex.EncodeToString(csrfBuf),
		Path:     "/",
		HttpOnly: false,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		Expires:  exp,
	})
	return nil
}

// ClearSession deletes the session cookie (and SQLite session row if present).
func (s *Service) ClearSession(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(SessionCookieName); err == nil && c.Value != "" {
		if p, ok := s.decodeCookie(c.Value); ok && p.SessionID != "" && s.db != nil && s.db.Exists() {
			if db, err := s.db.Open(); err == nil {
				_, _ = db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, p.SessionID)
			}
		}
	}
	http.SetCookie(w, &http.Cookie{Name: SessionCookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	http.SetCookie(w, &http.Cookie{Name: CSRFCookieName, Value: "", Path: "/", MaxAge: -1})
}

// RotateSessionKey invalidates all zero-DB stateless cookies and clears SQLite sessions.
func (s *Service) RotateSessionKey(ctx context.Context) error {
	sec, err := config.LoadSecrets(s.cfgMgr.DataDir())
	if err != nil {
		return err
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return err
	}
	sec.SessionKey = hex.EncodeToString(buf)
	if err := config.SaveSecrets(s.cfgMgr.DataDir(), sec); err != nil {
		return err
	}
	if s.db != nil && s.db.Exists() {
		if db, err := s.db.Open(); err == nil {
			_, _ = db.ExecContext(ctx, `DELETE FROM sessions`)
		}
	}
	return nil
}

// ResolveActor determines the caller Actor from Kiosk token, trusted forward-auth headers, or session cookie.
func (s *Service) ResolveActor(r *http.Request, cfg *config.DeckConfig, secrets *config.Secrets) Actor {
	// 1. Check forward-auth strictly from configured headers on trusted proxy CIDRs.
	if cfg != nil && len(cfg.Auth.TrustedProxies) > 0 && isTrustedProxy(r.RemoteAddr, cfg.Auth.TrustedProxies) {
		userHdr := cfg.Auth.ForwardAuthUserHeader
		if userHdr == "" {
			userHdr = "Remote-User"
		}
		user := strings.TrimSpace(r.Header.Get(userHdr))
		if user != "" {
			grpHdr := cfg.Auth.ForwardAuthGroupsHeader
			if grpHdr == "" {
				grpHdr = "Remote-Groups"
			}
			rawGroups := r.Header.Get(grpHdr)
			groups := splitCSV(rawGroups)
			role := deriveForwardAuthRole(user, groups, cfg)
			return Actor{
				Subject:       user,
				DisplayName:   user,
				Role:          role,
				Groups:        groups,
				Authenticated: true,
				AuthSource:    "forward-auth",
			}
		}
	}

	// 2. Check encrypted session cookie.
	if c, err := r.Cookie(SessionCookieName); err == nil && c.Value != "" {
		if p, ok := s.decodeCookie(c.Value); ok {
			if p.SessionID != "" && s.db != nil && s.db.Exists() {
				if db, err := s.db.Open(); err == nil {
					var exists int
					if err := db.QueryRowContext(r.Context(), `SELECT 1 FROM sessions WHERE id = ?`, p.SessionID).Scan(&exists); err != nil {
						return Actor{Role: "anonymous"}
					}
				}
			}
			return Actor{
				Subject:       p.Subject,
				DisplayName:   p.DisplayName,
				Role:          p.Role,
				Groups:        p.Groups,
				Authenticated: true,
				AuthSource:    p.Source,
			}
		}
	}

	// 3. Check scoped Kiosk token (?token=...) only on board routes.
	if tok := strings.TrimSpace(r.URL.Query().Get("token")); tok != "" && cfg != nil {
		for _, b := range cfg.EffectiveBoards() {
			if b.KioskToken != "" && VerifyKioskToken(tok, b.KioskToken, secrets) {
				return Actor{
					Subject:       "kiosk:" + b.Slug,
					DisplayName:   "Kiosk",
					Role:          RoleViewer,
					Authenticated: false,
					AuthSource:    "kiosk",
					KioskBoard:    b.Slug,
				}
			}
		}
	}

	return Actor{Role: "anonymous"}
}

func (s *Service) decodeCookie(val string) (statelessTokenPayload, bool) {
	sec, err := config.LoadSecrets(s.cfgMgr.DataDir())
	if err != nil || len(sec.SessionKey) < 64 {
		return statelessTokenPayload{}, false
	}
	key, err := hex.DecodeString(sec.SessionKey[:64])
	if err != nil {
		return statelessTokenPayload{}, false
	}
	raw, err := openAESGCM(key, val)
	if err != nil {
		return statelessTokenPayload{}, false
	}
	var p statelessTokenPayload
	if err := json.Unmarshal(raw, &p); err != nil || time.Now().Unix() > p.ExpiresAt {
		return statelessTokenPayload{}, false
	}
	return p, true
}

// CheckCSRF enforces double-submit CSRF token validation on cookie-authenticated mutations.
func CheckCSRF(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return true
	}
	// If no session cookie is present (e.g. unauthenticated setup or auth=none), require custom header or same-site Sec-Fetch-Site.
	hdr := strings.TrimSpace(r.Header.Get(CSRFHeader))
	c, err := r.Cookie(CSRFCookieName)
	if err == nil && c.Value != "" {
		return hdr != "" && subtle.ConstantTimeCompare([]byte(hdr), []byte(c.Value)) == 1
	}
	return hdr != "" || strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "same-origin")
}

// CreateLocalUser creates a new local user in opt-in SQLite (returning ErrUserExists on duplicate username).
func (s *Service) CreateLocalUser(ctx context.Context, username, displayName, role, password string, groups []string) error {
	return s.upsertLocalUser(ctx, username, displayName, role, password, groups, false)
}

// UpsertLocalUser updates an existing user or creates one when allowOverwrite is true.
func (s *Service) UpsertLocalUser(ctx context.Context, username, displayName, role, password string, groups []string, allowOverwrite bool) error {
	return s.upsertLocalUser(ctx, username, displayName, role, password, groups, allowOverwrite)
}

func (s *Service) upsertLocalUser(ctx context.Context, username, displayName, role, password string, groups []string, allowOverwrite bool) error {
	username = strings.TrimSpace(username)
	if username == "" {
		return errors.New("username required")
	}
	if role != RoleAdmin && role != RoleEditor && role != RoleViewer {
		return fmt.Errorf("invalid role %q", role)
	}
	var hash string
	if password != "" {
		var err error
		hash, err = HashPassword(password)
		if err != nil {
			return err
		}
	}
	db, err := s.db.Open()
	if err != nil {
		return err
	}
	gb, _ := json.Marshal(groups)
	now := time.Now().UTC().Format(time.RFC3339)
	if !allowOverwrite {
		res, err := db.ExecContext(ctx,
			`INSERT INTO users (username, display_name, role, groups_json, password_hash, created_at) VALUES (?, ?, ?, ?, ?, ?)
			 ON CONFLICT(username) DO NOTHING`,
			username, displayName, role, string(gb), hash, now)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrUserExists
		}
		s.db.TightenPermissions()
		return nil
	}
	_, err = db.ExecContext(ctx,
		`INSERT INTO users (username, display_name, role, groups_json, password_hash, created_at) VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(username) DO UPDATE SET display_name=excluded.display_name, role=excluded.role, groups_json=excluded.groups_json,
		 password_hash=CASE WHEN excluded.password_hash != '' THEN excluded.password_hash ELSE users.password_hash END`,
		username, displayName, role, string(gb), hash, now)
	s.db.TightenPermissions()
	return err
}

// ListLocalUsers lists users when opt-in SQLite exists.
func (s *Service) ListLocalUsers(ctx context.Context) ([]store.UserRecord, error) {
	if s.db == nil || !s.db.Exists() {
		return nil, nil
	}
	db, err := s.db.Open()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT username, display_name, role, groups_json, created_at FROM users ORDER BY username ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.UserRecord
	for rows.Next() {
		var u store.UserRecord
		var gJSON string
		if err := rows.Scan(&u.Username, &u.DisplayName, &u.Role, &gJSON, &u.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(gJSON), &u.Groups)
		out = append(out, u)
	}
	return out, rows.Err()
}

// DeleteLocalUser removes a local user while blocking deletion of the final admin account.
func (s *Service) DeleteLocalUser(ctx context.Context, username string) error {
	if s.db == nil || !s.db.Exists() {
		return sql.ErrNoRows
	}
	db, err := s.db.Open()
	if err != nil {
		return err
	}
	var role string
	if err := db.QueryRowContext(ctx, `SELECT role FROM users WHERE username = ?`, username).Scan(&role); err != nil {
		return err
	}
	if role == RoleAdmin {
		var count int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&count); err != nil {
			return err
		}
		if count <= 1 {
			return ErrLastAdmin
		}
	}
	// Sessions and passkeys cascade; notes and bookmarks are keyed by name only, so a new account
	// with the same name would inherit them.
	for _, q := range []string{
		`DELETE FROM user_notes WHERE user_id = ?`,
		`DELETE FROM personal_bookmarks WHERE username = ?`,
		`DELETE FROM users WHERE username = ?`,
	} {
		if _, err := db.ExecContext(ctx, q, username); err != nil {
			return err
		}
	}
	return nil
}

func deriveForwardAuthRole(user string, groups []string, cfg *config.DeckConfig) string {
	matchRuleList := func(candidates []string) bool {
		for _, cand := range candidates {
			cand = strings.TrimSpace(cand)
			if cand == "" {
				continue
			}
			if cand == user || cand == "user:"+user {
				return true
			}
			for _, g := range groups {
				if g == cand || "group:"+g == cand {
					return true
				}
			}
		}
		return false
	}

	if cfg != nil && cfg.Auth.Groups != nil {
		if matchRuleList(cfg.Auth.Groups["admin"]) || matchRuleList(cfg.Auth.Groups["admins"]) {
			return RoleAdmin
		}
		if matchRuleList(cfg.Auth.Groups["editor"]) || matchRuleList(cfg.Auth.Groups["editors"]) {
			return RoleEditor
		}
	}
	if cfg != nil && cfg.Auth.OIDC != nil {
		if matchRuleList(cfg.Auth.OIDC.AdminGroups) {
			return RoleAdmin
		}
		if matchRuleList(cfg.Auth.OIDC.EditorGroups) {
			return RoleEditor
		}
	}
	return RoleViewer
}

func isTrustedProxy(remoteAddr string, cidrs []string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.TrimSpace(host))
	if ip == nil {
		return false
	}
	for _, c := range cidrs {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if strings.Contains(c, "/") {
			if _, netw, err := net.ParseCIDR(c); err == nil && netw.Contains(ip) {
				return true
			}
		} else if tip := net.ParseIP(c); tip != nil && tip.Equal(ip) {
			return true
		}
	}
	return false
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func isHTTPSRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func sealAESGCM(key, plaintext []byte) (string, error) {
	blk, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := gcm.Seal(nonce, nonce, plaintext, nil)
	return base64.RawURLEncoding.EncodeToString(ct), nil
}

func openAESGCM(key []byte, token string) ([]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, err
	}
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	ns := gcm.NonceSize()
	if len(raw) < ns {
		return nil, errors.New("token too short")
	}
	return gcm.Open(nil, raw[:ns], raw[ns:], nil)
}
