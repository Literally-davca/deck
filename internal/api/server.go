package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"deck/internal/audit"
	"deck/internal/auth"
	"deck/internal/backup"
	"deck/internal/config"
	"deck/internal/discovery"
	"deck/internal/importer"
	"deck/internal/store"
	"deck/internal/web"
	"deck/internal/widgets"
)

// Server wires all HTTP endpoints, embedded SPA serving, auth/RBAC enforcement, and SSE events.
type Server struct {
	cfgMgr   *config.Manager
	db       *store.DB
	auth     *auth.Service
	oidc     *auth.OIDCManager
	passkeys *auth.PasskeyManager
	widgets  *widgets.Service
	audit    *audit.Logger
	sse      *SSEHub
	webFS    fs.FS
	version  string
}

// NewServer constructs the Deck HTTP server.
func NewServer(cfgMgr *config.Manager, db *store.DB, authSvc *auth.Service, widgetSvc *widgets.Service, auditLog *audit.Logger, sse *SSEHub, version string) *Server {
	return &Server{
		cfgMgr:   cfgMgr,
		db:       db,
		auth:     authSvc,
		oidc:     auth.NewOIDCManager(),
		passkeys: auth.NewPasskeyManager(db),
		widgets:  widgetSvc,
		audit:    auditLog,
		sse:      sse,
		webFS:    web.FS(),
		version:  version,
	}
}

// Handler returns the root http.Handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Health & Bootstrap
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/bootstrap", s.handleBootstrap)
	mux.HandleFunc("POST /api/setup", s.handleSetup)

	// Auth, OIDC & Passkeys
	mux.HandleFunc("GET /api/auth/me", s.handleMe)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", s.withCSRF(s.handleLogout))
	mux.HandleFunc("GET /api/auth/oidc/start", s.handleOIDCStart)
	mux.HandleFunc("GET /api/auth/oidc/callback", s.handleOIDCCallback)
	mux.HandleFunc("POST /api/auth/passkey/login/begin", s.handlePasskeyLoginBegin)
	mux.HandleFunc("POST /api/auth/passkey/login/finish", s.handlePasskeyLoginFinish)
	mux.HandleFunc("GET /api/auth/passkey", s.requireAuth(s.handlePasskeyList))
	mux.HandleFunc("POST /api/auth/passkey/register/begin", s.requireAuth(s.withCSRF(s.handlePasskeyRegisterBegin)))
	mux.HandleFunc("POST /api/auth/passkey/register/finish", s.requireAuth(s.withCSRF(s.handlePasskeyRegisterFinish)))
	mux.HandleFunc("DELETE /api/auth/passkey/{id}", s.requireAuth(s.withCSRF(s.handlePasskeyDelete)))

	// Boards, AST Layout & YAML Drawer
	mux.HandleFunc("GET /api/boards", s.handleListBoards)
	mux.HandleFunc("GET /api/boards/{slug}", s.handleGetBoard)
	mux.HandleFunc("PUT /api/boards/{slug}/layout", s.withCSRF(s.handleUpdateBoardLayout))
	mux.HandleFunc("GET /api/boards/{slug}/yaml", s.handleGetBoardYAML)
	mux.HandleFunc("PUT /api/boards/{slug}/yaml", s.withCSRF(s.handlePutBoardYAML))
	mux.HandleFunc("POST /api/boards/{slug}/undo", s.withCSRF(s.handleBoardUndo))
	mux.HandleFunc("POST /api/boards/{slug}/kiosk-token", s.withCSRF(s.handleRotateKioskToken))

	// Theme & Custom CSS
	mux.HandleFunc("GET /api/custom.css", s.handleGetCustomCSS)
	mux.HandleFunc("PUT /api/custom.css", s.requireAdmin(s.withCSRF(s.handlePutCustomCSS)))
	mux.HandleFunc("PUT /api/theme", s.requireAdmin(s.withCSRF(s.handleUpdateTheme)))

	// Widgets, Meme Cadence & Icons
	mux.HandleFunc("GET /api/boards/{slug}/widgets/{id}", s.handleGetWidget)
	mux.HandleFunc("GET /api/boards/{slug}/items/{id}/proxy/{endpoint}", s.handleProxyEndpoint)
	mux.HandleFunc("POST /api/boards/{slug}/widgets/{id}/next", s.withCSRF(s.handleMemeNext))
	mux.HandleFunc("GET /api/boards/{slug}/widgets/{id}/image", s.handleMemeImage)
	mux.HandleFunc("GET /api/icons/{name}", s.handleIcon)

	// Per-User Personal Bookmarks
	mux.HandleFunc("GET /api/me/bookmarks", s.requireAuth(s.handleListMyBookmarks))
	mux.HandleFunc("POST /api/me/bookmarks", s.requireAuth(s.withCSRF(s.handleAddMyBookmark)))
	mux.HandleFunc("DELETE /api/me/bookmarks/{id}", s.requireAuth(s.withCSRF(s.handleDeleteMyBookmark)))

	// Admin Import, Backup, Users, Secrets & Audit
	mux.HandleFunc("POST /api/admin/import/preview", s.withCSRF(s.handleImportPreview))
	mux.HandleFunc("POST /api/admin/import/apply", s.withCSRF(s.handleImportApply))
	mux.HandleFunc("POST /api/admin/backup/export", s.requireAdmin(s.withCSRF(s.handleBackupExport)))
	mux.HandleFunc("POST /api/admin/backup/preview", s.requireAdmin(s.withCSRF(s.handleBackupPreview)))
	mux.HandleFunc("POST /api/admin/backup/restore", s.requireAdmin(s.withCSRF(s.handleBackupRestore)))
	mux.HandleFunc("GET /api/admin/users", s.requireAdmin(s.handleListUsers))
	mux.HandleFunc("POST /api/admin/users", s.requireAdmin(s.withCSRF(s.handleCreateUser)))
	mux.HandleFunc("DELETE /api/admin/users/{username}", s.requireAdmin(s.withCSRF(s.handleDeleteUser)))
	mux.HandleFunc("POST /api/admin/sessions/rotate", s.requireAdmin(s.withCSRF(s.handleRotateSessions)))
	mux.HandleFunc("POST /api/admin/secrets", s.requireAdmin(s.withCSRF(s.handleSetSecret)))
	mux.HandleFunc("GET /api/admin/audit", s.requireAdmin(s.handleGetAudit))
	mux.Handle("GET /api/events", s.sse)

	// Embedded Svelte 5 SPA fallback
	mux.HandleFunc("/", s.handleSPA)

	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) actorAndConfig(r *http.Request) (auth.Actor, *config.Snapshot) {
	snap := s.cfgMgr.Snapshot()
	if snap == nil {
		return auth.Actor{Role: "anonymous"}, nil
	}
	return s.auth.ResolveActor(r, snap.Config, snap.Secrets), snap
}

func (s *Server) withCSRF(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !auth.CheckCSRF(r) {
			writeErr(w, http.StatusForbidden, "CSRF validation failed")
			return
		}
		next(w, r)
	}
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		act, _ := s.actorAndConfig(r)
		if !act.Authenticated {
			writeErr(w, http.StatusUnauthorized, "Authentication required")
			return
		}
		next(w, r)
	}
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		act, snap := s.actorAndConfig(r)
		if snap != nil && snap.Config != nil && strings.EqualFold(snap.Config.Auth.Mode, "none") {
			next(w, r)
			return
		}
		if !auth.CanAdmin(act) {
			writeErr(w, http.StatusForbidden, "Administrator access required")
			return
		}
		next(w, r)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": s.version})
}

func (s *Server) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	snap := s.cfgMgr.Snapshot()
	initialized := s.cfgMgr.Exists()
	resp := map[string]any{
		"initialized": initialized,
		"version":     s.version,
	}
	if !initialized {
		resp["needs_setup_token"] = !s.auth.VerifyBootstrapToken("")
		writeJSON(w, http.StatusOK, resp)
		return
	}
	act, _ := s.actorAndConfig(r)
	clean := config.CleanConfigForClient(snap.Config)
	resp["actor"] = act
	resp["auth_mode"] = clean.Auth.Mode
	resp["oidc_enabled"] = clean.Auth.OIDC != nil && clean.Auth.OIDC.Enabled
	resp["passkeys_enabled"] = clean.Auth.PasskeysEnabled
	resp["theme"] = clean.Theme
	resp["revision"] = snap.Revision
	resp["read_only"] = snap.ReadOnly
	if auth.CanAdmin(act) && snap.LastError != nil {
		resp["config_error"] = snap.LastError
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	if s.cfgMgr.Exists() {
		writeErr(w, http.StatusConflict, "Deck is already initialized")
		return
	}
	var req struct {
		SetupToken string             `json:"setup_token"`
		Title      string             `json:"title"`
		AuthMode   string             `json:"auth_mode"` // none | edit-only | required
		Password   string             `json:"password"`
		Theme      config.ThemeConfig `json:"theme"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	if !s.auth.VerifyBootstrapToken(req.SetupToken) {
		writeErr(w, http.StatusForbidden, "Invalid one-time setup token (check server stdout)")
		return
	}
	if req.AuthMode == "" {
		req.AuthMode = "edit-only"
	}
	if req.Theme.Preset == "" {
		req.Theme.Preset = "calm"
	}
	if req.Theme.Mode == "" {
		req.Theme.Mode = "dark"
	}
	if req.AuthMode != "none" {
		hash, err := auth.HashPassword(req.Password)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		sec, err := config.LoadSecrets(s.cfgMgr.DataDir())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		sec.PasswordHash = hash
		if err := config.SaveSecrets(s.cfgMgr.DataDir(), sec); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	cfg := &config.DeckConfig{
		Version: 1,
		Title:   fallback(req.Title, "Deck"),
		Theme:   req.Theme,
		Auth: config.AuthConfig{
			Mode:           req.AuthMode,
			RequireForView: req.AuthMode == "required",
		},
		Groups: []config.GroupConfig{{
			Name: "Services",
			Items: []config.ItemConfig{{
				ID:          "host-stats",
				Name:        "Host System",
				W:           4,
				H:           2,
				Widget:      &config.WidgetConfig{Type: "server-stats", Refresh: "15s"},
				Description: "Local host CPU, RAM, and disk metrics",
			}},
		}},
	}
	snap, err := s.cfgMgr.InitNew(cfg)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.auth.ClearBootstrapToken()
	if req.AuthMode != "none" {
		_ = s.auth.IssueSession(r.Context(), w, r, auth.Actor{
			Subject: "admin", DisplayName: "Admin", Role: auth.RoleAdmin, Authenticated: true, AuthSource: "local",
		})
	}
	s.recordAudit(r, authActorOr("admin", auth.Actor{Subject: "setup"}), "setup.complete", "deck.yaml", req.AuthMode)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "revision": snap.Revision})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	act, _ := s.actorAndConfig(r)
	writeJSON(w, http.StatusOK, act)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid credentials payload")
		return
	}
	ip := clientIP(r)
	act, err := s.auth.AuthenticatePassword(r.Context(), req.Username, req.Password, ip)
	if err != nil {
		s.recordAudit(r, req.Username, "auth.login.failed", "", err.Error())
		if errors.Is(err, auth.ErrRateLimited) {
			writeErr(w, http.StatusTooManyRequests, err.Error())
			return
		}
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	if err := s.auth.IssueSession(r.Context(), w, r, act); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, act.Subject, "auth.login", "", "local")
	writeJSON(w, http.StatusOK, act)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	act, _ := s.actorAndConfig(r)
	s.auth.ClearSession(r.Context(), w, r)
	if act.Subject != "" {
		s.recordAudit(r, act.Subject, "auth.logout", "", "")
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleOIDCStart(w http.ResponseWriter, r *http.Request) {
	snap := s.cfgMgr.Snapshot()
	if snap == nil || snap.Config == nil {
		writeErr(w, http.StatusServiceUnavailable, "Deck not initialized")
		return
	}
	if err := s.oidc.StartLogin(w, r, snap.Config, snap.Secrets); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
	}
}

func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	snap := s.cfgMgr.Snapshot()
	if snap == nil || snap.Config == nil {
		writeErr(w, http.StatusServiceUnavailable, "Deck not initialized")
		return
	}
	act, err := s.oidc.HandleCallback(r, snap.Config, snap.Secrets)
	if err != nil {
		s.recordAudit(r, "oidc", "auth.oidc.failed", "", err.Error())
		http.Redirect(w, r, "/login?error=oidc_denied", http.StatusFound)
		return
	}
	if err := s.auth.IssueSession(r.Context(), w, r, act); err != nil {
		http.Redirect(w, r, "/login?error=session", http.StatusFound)
		return
	}
	s.recordAudit(r, act.Subject, "auth.login", "", "oidc")
	http.Redirect(w, r, "/", http.StatusFound)
}

func (s *Server) handlePasskeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req); err != nil || req.Username == "" {
		writeErr(w, http.StatusBadRequest, "username is required")
		return
	}
	opts, cid, err := s.passkeys.BeginLogin(r.Context(), r, req.Username)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"challenge_id": cid, "options": opts})
}

func (s *Server) handlePasskeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	cid := r.URL.Query().Get("challenge_id")
	act, err := s.passkeys.FinishLogin(r.Context(), r, cid)
	if err != nil {
		s.recordAudit(r, "passkey", "auth.passkey.failed", "", err.Error())
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	if err := s.auth.IssueSession(r.Context(), w, r, act); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, act.Subject, "auth.login", "", "passkey")
	writeJSON(w, http.StatusOK, act)
}

func (s *Server) handlePasskeyList(w http.ResponseWriter, r *http.Request) {
	act, _ := s.actorAndConfig(r)
	list, err := s.passkeys.ListPasskeys(r.Context(), act.Subject)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handlePasskeyRegisterBegin(w http.ResponseWriter, r *http.Request) {
	act, _ := s.actorAndConfig(r)
	opts, cid, err := s.passkeys.BeginRegistration(r.Context(), r, act.Subject)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"challenge_id": cid, "options": opts})
}

func (s *Server) handlePasskeyRegisterFinish(w http.ResponseWriter, r *http.Request) {
	cid := r.URL.Query().Get("challenge_id")
	name := r.URL.Query().Get("name")
	if err := s.passkeys.FinishRegistration(r.Context(), r, cid, name); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	act, _ := s.actorAndConfig(r)
	s.recordAudit(r, act.Subject, "passkey.register", name, "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePasskeyDelete(w http.ResponseWriter, r *http.Request) {
	act, _ := s.actorAndConfig(r)
	id := r.PathValue("id")
	if err := s.passkeys.DeletePasskey(r.Context(), act.Subject, id); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, act.Subject, "passkey.delete", id, "")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListBoards(w http.ResponseWriter, r *http.Request) {
	act, snap := s.actorAndConfig(r)
	if snap == nil || snap.Config == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	clean := config.CleanConfigForClient(snap.Config)
	type boardSummary struct {
		Slug    string `json:"slug"`
		Title   string `json:"title"`
		CanEdit bool   `json:"can_edit"`
		Kiosk   bool   `json:"kiosk,omitempty"`
	}
	var out []boardSummary
	for _, b := range clean.EffectiveBoards() {
		if !auth.CanViewBoard(act, clean, b) {
			continue
		}
		out = append(out, boardSummary{
			Slug:    b.Slug,
			Title:   b.Title,
			CanEdit: auth.CanEditBoard(act, clean, b),
			Kiosk:   b.Kiosk || act.KioskBoard != "",
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) findAuthorizedBoard(r *http.Request, needEdit bool) (auth.Actor, *config.Snapshot, *config.BoardSpec, bool) {
	act, snap := s.actorAndConfig(r)
	if snap == nil || snap.Config == nil {
		return act, snap, nil, false
	}
	slug := r.PathValue("slug")
	var found *config.BoardSpec
	for _, b := range snap.Config.EffectiveBoards() {
		if b.Slug == slug {
			found = b
			break
		}
	}
	if found == nil || !auth.CanViewBoard(act, snap.Config, found) {
		return act, snap, nil, false
	}
	if needEdit && !auth.CanEditBoard(act, snap.Config, found) {
		return act, snap, found, false
	}
	return act, snap, found, true
}

func (s *Server) handleGetBoard(w http.ResponseWriter, r *http.Request) {
	act, snap, b, ok := s.findAuthorizedBoard(r, false)
	if !ok {
		writeErr(w, http.StatusNotFound, "Board not found")
		return
	}
	clean := config.CleanConfigForClient(snap.Config)
	var cleanBoard *config.BoardSpec
	for _, cb := range clean.EffectiveBoards() {
		if cb.Slug == b.Slug {
			cleanBoard = cb
			break
		}
	}
	groups := cleanBoard.Groups
	var discWarn string
	if len(snap.Config.Discovery.Docker) > 0 && (b.Slug == "main" || b.Slug == snap.Config.DefaultBoard) {
		discGroups, dw := discovery.DiscoverGroups(r.Context(), snap.Config, snap.Secrets)
		discWarn = dw
		groups = discovery.MergeBoardWithDiscovery(groups, discGroups)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"slug":              cleanBoard.Slug,
		"title":             cleanBoard.Title,
		"groups":            groups,
		"can_edit":          auth.CanEditBoard(act, clean, b),
		"kiosk":             cleanBoard.Kiosk || act.KioskBoard != "" || r.URL.Query().Get("kiosk") == "1",
		"revision":          snap.Revision,
		"read_only":         snap.ReadOnly,
		"source_file":       cleanBoard.SourceFile,
		"discovery_warning": discWarn,
	})
}

func (s *Server) handleUpdateBoardLayout(w http.ResponseWriter, r *http.Request) {
	act, snap, b, ok := s.findAuthorizedBoard(r, true)
	if !ok {
		if b != nil {
			writeErr(w, http.StatusForbidden, "Edit access required")
			return
		}
		writeErr(w, http.StatusNotFound, "Board not found")
		return
	}
	var req struct {
		Revision string               `json:"revision"`
		Groups   []config.GroupConfig `json:"groups"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid layout JSON")
		return
	}
	newSnap, err := s.cfgMgr.ApplyBoardGroups(b.Slug, req.Revision, req.Groups)
	if err != nil {
		if errors.Is(err, config.ErrRevisionConflict) {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		if errors.Is(err, config.ErrReadOnlyConfig) {
			writeErr(w, http.StatusForbidden, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, fallback(act.Subject, "editor"), "board.layout.save", b.Slug, "")
	_ = snap
	s.sse.Broadcast("config", newSnap.Revision)
	writeJSON(w, http.StatusOK, map[string]any{"revision": newSnap.Revision})
}

func (s *Server) handleGetBoardYAML(w http.ResponseWriter, r *http.Request) {
	_, _, b, ok := s.findAuthorizedBoard(r, true)
	if !ok {
		if b != nil {
			writeErr(w, http.StatusForbidden, "Edit access required")
			return
		}
		writeErr(w, http.StatusNotFound, "Board not found")
		return
	}
	raw, file, err := s.cfgMgr.ReadBoardRawYAML(b.Slug)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	snap := s.cfgMgr.Snapshot()
	writeJSON(w, http.StatusOK, map[string]any{"file": file, "yaml": raw, "revision": snap.Revision})
}

func (s *Server) handlePutBoardYAML(w http.ResponseWriter, r *http.Request) {
	act, _, b, ok := s.findAuthorizedBoard(r, true)
	if !ok {
		if b != nil {
			writeErr(w, http.StatusForbidden, "Edit access required")
			return
		}
		writeErr(w, http.StatusNotFound, "Board not found")
		return
	}
	var req struct {
		Revision string `json:"revision"`
		YAML     string `json:"yaml"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid request")
		return
	}
	newSnap, err := s.cfgMgr.SaveRawYAML(b.Slug, req.Revision, req.YAML)
	if err != nil {
		if errors.Is(err, config.ErrRevisionConflict) {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, fallback(act.Subject, "editor"), "board.yaml.save", b.Slug, "")
	s.sse.Broadcast("config", newSnap.Revision)
	writeJSON(w, http.StatusOK, map[string]any{"revision": newSnap.Revision})
}

func (s *Server) handleBoardUndo(w http.ResponseWriter, r *http.Request) {
	act, _, b, ok := s.findAuthorizedBoard(r, true)
	if !ok {
		writeErr(w, http.StatusForbidden, "Edit access required")
		return
	}
	newSnap, err := s.cfgMgr.UndoLastSave()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, fallback(act.Subject, "editor"), "board.undo", b.Slug, "")
	s.sse.Broadcast("config", newSnap.Revision)
	writeJSON(w, http.StatusOK, map[string]any{"revision": newSnap.Revision})
}

func (s *Server) handleRotateKioskToken(w http.ResponseWriter, r *http.Request) {
	act, snap, b, ok := s.findAuthorizedBoard(r, true)
	if !ok || !auth.CanAdmin(act) && snap != nil && !strings.EqualFold(snap.Config.Auth.Mode, "none") {
		writeErr(w, http.StatusForbidden, "Admin access required")
		return
	}
	buf := make([]byte, 20)
	_, _ = rand.Read(buf)
	plain := "dkk_" + hex.EncodeToString(buf)
	secKey := "kiosk_" + b.Slug
	if err := config.SetSecretKey(s.cfgMgr.DataDir(), secKey, "sha256:"+auth.HashKioskToken(plain)); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_, _ = s.cfgMgr.Load()
	s.recordAudit(r, fallback(act.Subject, "admin"), "kiosk.token.rotate", b.Slug, "")
	writeJSON(w, http.StatusOK, map[string]any{
		"token": plain,
		"url":   fmt.Sprintf("/b/%s?token=%s", b.Slug, plain),
	})
}

func (s *Server) handleGetCustomCSS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Query().Get("nocss") == "1" {
		_, _ = w.Write([]byte("/* custom.css disabled via ?nocss=1 safe mode */\n"))
		return
	}
	b, err := os.ReadFile(filepath.Join(s.cfgMgr.DataDir(), "custom.css"))
	if err != nil {
		_, _ = w.Write([]byte("/* Add custom CSS overrides here */\n"))
		return
	}
	_, _ = w.Write(b)
}

func (s *Server) handlePutCustomCSS(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CSS string `json:"css"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	if err := os.MkdirAll(s.cfgMgr.DataDir(), 0o750); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.WriteFile(filepath.Join(s.cfgMgr.DataDir(), "custom.css"), []byte(req.CSS), 0o640); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	act, _ := s.actorAndConfig(r)
	s.recordAudit(r, fallback(act.Subject, "admin"), "theme.css.save", "custom.css", "")
	s.sse.Broadcast("css", fmt.Sprintf("%d", time.Now().UnixMilli()))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleUpdateTheme(w http.ResponseWriter, r *http.Request) {
	snap := s.cfgMgr.Snapshot()
	if snap == nil {
		writeErr(w, http.StatusConflict, "Deck not initialized")
		return
	}
	var req struct {
		Revision string             `json:"revision"`
		Theme    config.ThemeConfig `json:"theme"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid theme payload")
		return
	}
	newSnap, err := s.cfgMgr.UpdateTheme(req.Revision, req.Theme)
	if err != nil {
		if errors.Is(err, config.ErrRevisionConflict) {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	act, _ := s.actorAndConfig(r)
	s.recordAudit(r, fallback(act.Subject, "admin"), "theme.update", "deck.yaml", req.Theme.Preset)
	s.sse.Broadcast("config", newSnap.Revision)
	writeJSON(w, http.StatusOK, map[string]any{"revision": newSnap.Revision, "theme": newSnap.Config.Theme})
}

func (s *Server) findItemInBoard(b *config.BoardSpec, id string) *config.ItemConfig {
	for gi := range b.Groups {
		for ii := range b.Groups[gi].Items {
			if b.Groups[gi].Items[ii].ID == id {
				return &b.Groups[gi].Items[ii]
			}
		}
	}
	return nil
}

func (s *Server) handleGetWidget(w http.ResponseWriter, r *http.Request) {
	_, snap, b, ok := s.findAuthorizedBoard(r, false)
	if !ok {
		writeErr(w, http.StatusNotFound, "Board not found")
		return
	}
	it := s.findItemInBoard(b, r.PathValue("id"))
	if it == nil {
		writeErr(w, http.StatusNotFound, "Widget not found")
		return
	}
	force := r.URL.Query().Get("refresh") == "1"
	res := s.widgets.EvaluateWidget(r.Context(), snap.Config, snap.Secrets, b, it, force)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleProxyEndpoint(w http.ResponseWriter, r *http.Request) {
	_, snap, b, ok := s.findAuthorizedBoard(r, false)
	if !ok {
		writeErr(w, http.StatusNotFound, "Board not found")
		return
	}
	it := s.findItemInBoard(b, r.PathValue("id"))
	if it == nil {
		writeErr(w, http.StatusNotFound, "Item not found")
		return
	}
	res := s.widgets.ProxyAllowedEndpoint(r.Context(), snap.Secrets, b.Slug, it, r.PathValue("endpoint"))
	if res.Error != "" && res.Data == nil {
		writeErr(w, http.StatusBadGateway, res.Error)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMemeNext(w http.ResponseWriter, r *http.Request) {
	act, _, b, ok := s.findAuthorizedBoard(r, false)
	if !ok {
		writeErr(w, http.StatusNotFound, "Board not found")
		return
	}
	if b.Kiosk || act.KioskBoard != "" {
		writeErr(w, http.StatusForbidden, "Next meme disabled in Kiosk mode")
		return
	}
	it := s.findItemInBoard(b, r.PathValue("id"))
	if it == nil || it.Widget == nil || it.Widget.Type != "meme" {
		writeErr(w, http.StatusNotFound, "Meme widget not found")
		return
	}
	res, cooled := s.widgets.Meme().Next(r.Context(), b.Slug, it.ID, it.Widget)
	if cooled {
		writeErr(w, http.StatusTooManyRequests, res.Error)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMemeImage(w http.ResponseWriter, r *http.Request) {
	_, _, b, ok := s.findAuthorizedBoard(r, false)
	if !ok {
		writeErr(w, http.StatusNotFound, "Board not found")
		return
	}
	img, mime, found := s.widgets.Meme().ActiveImage(b.Slug, r.PathValue("id"))
	if !found {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(img)
}

func (s *Server) handleIcon(w http.ResponseWriter, r *http.Request) {
	b, ct := s.widgets.ResolveIcon(r.Context(), r.PathValue("name"))
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(b)
}

func (s *Server) handleListMyBookmarks(w http.ResponseWriter, r *http.Request) {
	act, _ := s.actorAndConfig(r)
	list, err := s.db.ListPersonalBookmarks(r.Context(), act.Subject)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleAddMyBookmark(w http.ResponseWriter, r *http.Request) {
	act, _ := s.actorAndConfig(r)
	var req struct {
		Title string `json:"title"`
		Href  string `json:"href"`
		Icon  string `json:"icon"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil || req.Title == "" || req.Href == "" {
		writeErr(w, http.StatusBadRequest, "title and href are required")
		return
	}
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	rec := store.BookmarkRecord{
		ID:       hex.EncodeToString(b),
		Username: act.Subject,
		Title:    req.Title,
		Href:     req.Href,
		Icon:     req.Icon,
	}
	if err := s.db.AddPersonalBookmark(r.Context(), rec); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, rec)
}

func (s *Server) handleDeleteMyBookmark(w http.ResponseWriter, r *http.Request) {
	act, _ := s.actorAndConfig(r)
	if err := s.db.DeletePersonalBookmark(r.Context(), act.Subject, r.PathValue("id")); err != nil {
		writeErr(w, http.StatusNotFound, "Bookmark not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) authorizeImport(r *http.Request) bool {
	if !s.cfgMgr.Exists() {
		return s.auth.VerifyBootstrapToken(r.Header.Get("X-Deck-Setup-Token"))
	}
	act, snap := s.actorAndConfig(r)
	if snap != nil && snap.Config != nil && strings.EqualFold(snap.Config.Auth.Mode, "none") {
		return true
	}
	return auth.CanAdmin(act)
}

func (s *Server) handleImportPreview(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeImport(r) {
		writeErr(w, http.StatusForbidden, "Admin or setup token required")
		return
	}
	res, err := s.parseImportMultipart(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res.Report)
}

func (s *Server) handleImportApply(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeImport(r) {
		writeErr(w, http.StatusForbidden, "Admin or setup token required")
		return
	}
	res, err := s.parseImportMultipart(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	mode := r.FormValue("mode")
	if mode == "" {
		mode = "merge"
	}
	snap, err := importer.ApplyResult(s.cfgMgr, res, mode)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.auth.ClearBootstrapToken()
	act, _ := s.actorAndConfig(r)
	s.recordAudit(r, fallback(act.Subject, "admin"), "import.apply", res.Report.Source, mode)
	s.sse.Broadcast("config", snap.Revision)
	writeJSON(w, http.StatusOK, map[string]any{"revision": snap.Revision, "report": res.Report})
}

func (s *Server) parseImportMultipart(r *http.Request) (*importer.Result, error) {
	r.Body = http.MaxBytesReader(wMaxDummy{}, r.Body, importer.MaxUploadBytes+1024*64)
	if err := r.ParseMultipartForm(importer.MaxUploadBytes); err != nil {
		return nil, err
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		return nil, errors.New("file field is required")
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, importer.MaxUploadBytes+1))
	if err != nil {
		return nil, err
	}
	return importer.ParseUpload(r.FormValue("source"), hdr.Filename, raw)
}

type wMaxDummy struct{}

func (wMaxDummy) Header() http.Header         { return http.Header{} }
func (wMaxDummy) Write(p []byte) (int, error) { return len(p), nil }
func (wMaxDummy) WriteHeader(int)             {}

func (s *Server) handleBackupExport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Passphrase string `json:"passphrase"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req)
	bundle, err := backup.ExportBundle(s.cfgMgr.DataDir(), req.Passphrase)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	act, _ := s.actorAndConfig(r)
	s.recordAudit(r, fallback(act.Subject, "admin"), "backup.export", "deck-backup.tar.gz", "")
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="deck-backup.tar.gz"`)
	_, _ = w.Write(bundle)
}

func (s *Server) handleBackupPreview(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(backup.MaxBundleBytes); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "file is required")
		return
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, backup.MaxBundleBytes+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	prev, err := backup.PreviewBundle(raw)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, prev)
}

func (s *Server) handleBackupRestore(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(backup.MaxBundleBytes); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "file is required")
		return
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, backup.MaxBundleBytes+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	snap, err := backup.RestoreBundle(s.cfgMgr, raw, r.FormValue("passphrase"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	act, _ := s.actorAndConfig(r)
	s.recordAudit(r, fallback(act.Subject, "admin"), "backup.restore", "deck.yaml", "")
	s.sse.Broadcast("config", snap.Revision)
	writeJSON(w, http.StatusOK, map[string]any{"revision": snap.Revision})
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.auth.ListLocalUsers(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, users)
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username    string   `json:"username"`
		DisplayName string   `json:"display_name"`
		Role        string   `json:"role"`
		Password    string   `json:"password"`
		Groups      []string `json:"groups"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	if err := s.auth.CreateLocalUser(r.Context(), req.Username, req.DisplayName, req.Role, req.Password, req.Groups); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	act, _ := s.actorAndConfig(r)
	s.recordAudit(r, fallback(act.Subject, "admin"), "user.upsert", req.Username, req.Role)
	writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	target := r.PathValue("username")
	if err := s.auth.DeleteLocalUser(r.Context(), target); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	act, _ := s.actorAndConfig(r)
	s.recordAudit(r, fallback(act.Subject, "admin"), "user.delete", target, "")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRotateSessions(w http.ResponseWriter, r *http.Request) {
	if err := s.auth.RotateSessionKey(r.Context()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	act, _ := s.actorAndConfig(r)
	s.recordAudit(r, fallback(act.Subject, "admin"), "sessions.rotate", "", "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleSetSecret(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil || req.Key == "" {
		writeErr(w, http.StatusBadRequest, "key is required")
		return
	}
	if err := config.SetSecretKey(s.cfgMgr.DataDir(), req.Key, req.Value); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_, _ = s.cfgMgr.Load()
	act, _ := s.actorAndConfig(r)
	s.recordAudit(r, fallback(act.Subject, "admin"), "secret.set", req.Key, "")
	writeJSON(w, http.StatusOK, map[string]string{"ref": "${secret:" + req.Key + "}"})
}

func (s *Server) handleGetAudit(w http.ResponseWriter, r *http.Request) {
	events, err := s.audit.Recent(r.Context(), 100)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, events)
}

func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	reqPath := strings.TrimPrefix(filepath.ToSlash(r.URL.Path), "/")
	if reqPath == "" {
		reqPath = "index.html"
	}
	if strings.HasPrefix(reqPath, "api/") {
		http.NotFound(w, r)
		return
	}
	if data, err := fs.ReadFile(s.webFS, reqPath); err == nil {
		switch filepath.Ext(reqPath) {
		case ".js":
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		case ".css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
		case ".woff2":
			w.Header().Set("Content-Type", "font/woff2")
		case ".svg":
			w.Header().Set("Content-Type", "image/svg+xml")
		}
		if strings.HasPrefix(reqPath, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		_, _ = w.Write(data)
		return
	}
	idx, err := fs.ReadFile(s.webFS, "index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(idx)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func fallback(v, d string) string {
	if strings.TrimSpace(v) == "" {
		return d
	}
	return v
}

func authActorOr(def string, a auth.Actor) string {
	if a.Subject != "" {
		return a.Subject
	}
	return def
}

func (s *Server) recordAudit(r *http.Request, actor, action, target, detail string) {
	s.audit.Record(r.Context(), audit.Event{Actor: actor, Action: action, Target: target, IP: clientIP(r), Detail: detail})
}
