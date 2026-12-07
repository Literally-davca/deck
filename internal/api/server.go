package api

import (
	"context"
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
	"sort"
	"strconv"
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
		oidc:     auth.NewOIDCManager(cfgMgr),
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
	mux.HandleFunc("POST /api/auth/recover", s.handleRecoverPassword)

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
	mux.HandleFunc("POST /api/boards", s.requireEditor(s.withCSRF(s.handleCreateBoard)))
	mux.HandleFunc("GET /api/boards/{slug}", s.handleGetBoard)
	mux.HandleFunc("PUT /api/boards/{slug}", s.withCSRF(s.handleUpdateBoardSettings))
	mux.HandleFunc("DELETE /api/boards/{slug}", s.requireAdmin(s.withCSRF(s.handleDeleteBoard)))
	mux.HandleFunc("PUT /api/boards/{slug}/layout", s.withCSRF(s.handleUpdateBoardLayout))
	mux.HandleFunc("GET /api/boards/{slug}/containers", s.handleGetBoardContainers)
	mux.HandleFunc("GET /api/boards/{slug}/yaml", s.handleGetBoardYAML)
	mux.HandleFunc("PUT /api/boards/{slug}/yaml", s.withCSRF(s.handlePutBoardYAML))
	mux.HandleFunc("POST /api/boards/{slug}/undo", s.withCSRF(s.handleBoardUndo))
	mux.HandleFunc("POST /api/boards/{slug}/kiosk-token", s.withCSRF(s.handleRotateKioskToken))

	// Global Pinned Links
	mux.HandleFunc("GET /api/pinned-links", s.handleListPinnedLinks)
	mux.HandleFunc("POST /api/pinned-links", s.requireEditor(s.withCSRF(s.handleAddPinnedLink)))
	mux.HandleFunc("DELETE /api/pinned-links/{id}", s.requireEditor(s.withCSRF(s.handleDeletePinnedLink)))

	// Theme & Custom CSS
	mux.HandleFunc("GET /api/custom.css", s.handleGetCustomCSS)
	mux.HandleFunc("PUT /api/custom.css", s.requireAdmin(s.withCSRF(s.handlePutCustomCSS)))
	mux.HandleFunc("PUT /api/theme", s.requireAdmin(s.withCSRF(s.handleUpdateTheme)))

	// Widgets, Actions, Preview, Meme Cadence & Icons
	mux.HandleFunc("GET /api/boards/{slug}/widgets/{id}", s.handleGetWidget)
	mux.HandleFunc("POST /api/boards/{slug}/widgets/{id}/action", s.withCSRF(s.handleWidgetAction))
	mux.HandleFunc("GET /api/boards/{slug}/widgets/{id}/note", s.handleGetWidgetNote)
	mux.HandleFunc("PUT /api/boards/{slug}/widgets/{id}/note", s.withCSRF(s.handlePutWidgetNote))
	mux.HandleFunc("GET /api/boards/{slug}/items/{id}/proxy/{endpoint}", s.handleProxyEndpoint)
	mux.HandleFunc("POST /api/boards/{slug}/widgets/{id}/next", s.withCSRF(s.handleMemeNext))
	mux.HandleFunc("GET /api/boards/{slug}/widgets/{id}/image", s.handleMemeImage)
	mux.HandleFunc("GET /api/admin/discovery/containers", s.requireEditor(s.handleListDiscoverableContainers))
	mux.HandleFunc("POST /api/admin/widgets/preview", s.requireEditor(s.withCSRF(s.handlePreviewWidget)))
	mux.HandleFunc("GET /api/icons/{name}", s.handleIcon)
	mux.HandleFunc("GET /api/admin/icons", s.requireEditor(s.handleListIcons))
	mux.HandleFunc("POST /api/admin/icons", s.requireEditor(s.withCSRF(s.handleUploadIcon)))
	mux.HandleFunc("DELETE /api/admin/icons/{name}", s.requireAdmin(s.withCSRF(s.handleDeleteIcon)))

	// OIDC & Integrations Config
	mux.HandleFunc("GET /api/admin/auth/oidc", s.requireAdmin(s.handleGetOIDC))
	mux.HandleFunc("PUT /api/admin/auth/oidc", s.requireAdmin(s.withCSRF(s.handlePutOIDC)))
	mux.HandleFunc("POST /api/admin/auth/oidc/test", s.requireAdmin(s.withCSRF(s.handleTestOIDC)))
	mux.HandleFunc("GET /api/admin/integrations/home-assistant", s.requireAdmin(s.handleGetHomeAssistant))
	mux.HandleFunc("PUT /api/admin/integrations/home-assistant", s.requireAdmin(s.withCSRF(s.handlePutHomeAssistant)))
	mux.HandleFunc("POST /api/admin/integrations/home-assistant/test", s.requireAdmin(s.withCSRF(s.handleTestHomeAssistant)))
	mux.HandleFunc("GET /api/admin/integrations/home-assistant/entities", s.requireEditor(s.handleListHomeAssistantEntities))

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
	mux.HandleFunc("PUT /api/admin/users/{username}", s.requireAdmin(s.withCSRF(s.handleUpdateUser)))
	mux.HandleFunc("DELETE /api/admin/users/{username}", s.requireAdmin(s.withCSRF(s.handleDeleteUser)))
	mux.HandleFunc("POST /api/admin/sessions/rotate", s.requireAdmin(s.withCSRF(s.handleRotateSessions)))
	mux.HandleFunc("GET /api/admin/secrets", s.requireEditor(s.handleListSecrets))
	mux.HandleFunc("GET /api/admin/credentials", s.requireAdmin(s.handleListSignIns))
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
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https: http:; font-src 'self' data:; connect-src 'self'; frame-src 'self' http: https:; object-src 'none'; base-uri 'self'")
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

func (s *Server) requireEditor(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		act, snap := s.actorAndConfig(r)
		if snap != nil && snap.Config != nil && strings.EqualFold(snap.Config.Auth.Mode, "none") {
			next(w, r)
			return
		}
		if !act.Authenticated || (act.Role != auth.RoleAdmin && act.Role != auth.RoleEditor) {
			writeErr(w, http.StatusForbidden, "Editor or administrator access required")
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
	if snap == nil || snap.Config == nil {
		resp["actor"] = auth.Actor{Role: "anonymous"}
		resp["read_only"] = snap != nil && snap.ReadOnly
		if snap != nil && snap.LastError != nil {
			resp["config_error"] = snap.LastError
		} else {
			resp["config_error"] = &config.ParseError{File: "deck.yaml", Message: "Configuration failed to load; check deck.yaml on disk."}
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	act, _ := s.actorAndConfig(r)
	clean := config.CleanConfigForClient(snap.Config)
	resp["actor"] = act
	resp["auth_mode"] = clean.Auth.Mode
	if s.auth.NeedsPasswordRecovery() {
		resp["needs_password_reset"] = true
		resp["needs_setup_token"] = !s.auth.VerifyBootstrapToken("")
	}
	resp["oidc_enabled"] = clean.Auth.OIDC != nil && clean.Auth.OIDC.Enabled
	if clean.Auth.OIDC != nil {
		resp["oidc_display_name"] = clean.Auth.OIDC.DisplayName
		resp["oidc_auto_redirect"] = clean.Auth.OIDC.AutoRedirect
		resp["oidc_hide_local"] = clean.Auth.OIDC.HideLocal
	}
	resp["passkeys_enabled"] = clean.Auth.PasskeysEnabled
	resp["local_users_enabled"] = clean.Auth.LocalUsersEnabled
	resp["theme"] = clean.Theme
	resp["revision"] = snap.Revision
	resp["read_only"] = snap.ReadOnly
	if (strings.EqualFold(clean.Auth.Mode, "required") || clean.Auth.RequireForView) && !act.Authenticated {
		resp["pinned_links"] = []config.PinnedLinkConfig{}
	} else {
		resp["pinned_links"] = clean.PinnedLinks
	}
	resp["ha_configured"] = clean.Integrations.HomeAssistant != nil && strings.TrimSpace(clean.Integrations.HomeAssistant.URL) != ""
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
			Subject: "admin", DisplayName: "Admin", Role: auth.RoleAdmin, Authenticated: true, AuthSource: "local-bootstrap",
		})
	}
	s.recordAudit(r, authActorOr("admin", auth.Actor{Subject: "setup"}), "setup.complete", "deck.yaml", req.AuthMode)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "revision": snap.Revision})
}

func (s *Server) handleRecoverPassword(w http.ResponseWriter, r *http.Request) {
	if !s.auth.NeedsPasswordRecovery() {
		writeErr(w, http.StatusConflict, "Password recovery is not active")
		return
	}
	var req struct {
		SetupToken string `json:"setup_token"`
		Password   string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	if !s.auth.VerifyBootstrapToken(req.SetupToken) {
		writeErr(w, http.StatusForbidden, "Invalid recovery token (check server stdout)")
		return
	}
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
	s.auth.ClearBootstrapToken()
	_ = s.auth.IssueSession(r.Context(), w, r, auth.Actor{
		Subject: "admin", DisplayName: "Admin", Role: auth.RoleAdmin, Authenticated: true, AuthSource: "local-bootstrap",
	})
	s.recordAudit(r, "admin", "auth.recover", "secrets.yaml", "password reset")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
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
	act, err := s.oidc.HandleCallback(w, r, snap.Config, snap.Secrets)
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

func (s *Server) passkeysEnabled() bool {
	snap := s.cfgMgr.Snapshot()
	return snap != nil && snap.Config != nil && snap.Config.Auth.PasskeysEnabled
}

func (s *Server) handlePasskeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	if !s.passkeysEnabled() {
		writeErr(w, http.StatusForbidden, "Passkeys are disabled")
		return
	}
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
	if !s.passkeysEnabled() {
		writeErr(w, http.StatusForbidden, "Passkeys are disabled")
		return
	}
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
	if !s.passkeysEnabled() {
		writeErr(w, http.StatusForbidden, "Passkeys are disabled")
		return
	}
	act, _ := s.actorAndConfig(r)
	list, err := s.passkeys.ListPasskeys(r.Context(), act.Subject)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handlePasskeyRegisterBegin(w http.ResponseWriter, r *http.Request) {
	if !s.passkeysEnabled() {
		writeErr(w, http.StatusForbidden, "Passkeys are disabled")
		return
	}
	act, _ := s.actorAndConfig(r)
	opts, cid, err := s.passkeys.BeginRegistration(r.Context(), r, act.Subject)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"challenge_id": cid, "options": opts})
}

func (s *Server) handlePasskeyRegisterFinish(w http.ResponseWriter, r *http.Request) {
	if !s.passkeysEnabled() {
		writeErr(w, http.StatusForbidden, "Passkeys are disabled")
		return
	}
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
	if !s.passkeysEnabled() {
		writeErr(w, http.StatusForbidden, "Passkeys are disabled")
		return
	}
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
		Slug       string   `json:"slug"`
		Title      string   `json:"title"`
		CanEdit    bool     `json:"can_edit"`
		Kiosk      bool     `json:"kiosk,omitempty"`
		ViewAccess []string `json:"view_access,omitempty"`
	}
	var out []boardSummary
	for _, b := range clean.EffectiveBoards() {
		if !auth.CanViewBoard(act, clean, b) {
			continue
		}
		sum := boardSummary{
			Slug:    b.Slug,
			Title:   b.Title,
			CanEdit: auth.CanEditBoard(act, clean, b),
			Kiosk:   b.Kiosk || act.KioskBoard != "",
		}
		if sum.CanEdit {
			sum.ViewAccess = b.Access.View
		}
		out = append(out, sum)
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
	var discWarns []string
	if b.Slug == "main" || b.Slug == snap.Config.DefaultBoard {
		if len(snap.Config.Discovery.Docker) > 0 {
			discGroups, dw := discovery.DiscoverGroups(r.Context(), snap.Config, snap.Secrets)
			if dw != "" {
				discWarns = append(discWarns, dw)
			}
			groups = discovery.MergeBoardWithDiscovery(groups, discGroups)
		}
		if len(snap.Config.Discovery.Kubernetes) > 0 {
			k8sGroups, kw := discovery.DiscoverKubernetesGroups(r.Context(), snap.Config, snap.Secrets)
			if kw != "" {
				discWarns = append(discWarns, kw)
			}
			groups = discovery.MergeBoardWithDiscovery(groups, k8sGroups)
		}
	}
	discWarn := strings.Join(discWarns, "; ")
	canEdit := auth.CanEditBoard(act, clean, b)
	var editAccess []string
	if canEdit {
		editAccess = cleanBoard.Access.Edit
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"slug":              cleanBoard.Slug,
		"title":             cleanBoard.Title,
		"cols":              cleanBoard.Cols,
		"max_width":         cleanBoard.MaxWidth,
		"row_height_px":     cleanBoard.RowHeightPx,
		"rows":              cleanBoard.Rows,
		"view_access":       cleanBoard.Access.View,
		"edit_access":       editAccess,
		"items":             cleanBoard.Items,
		"groups":            groups,
		"can_edit":          canEdit,
		"kiosk":             cleanBoard.Kiosk || act.KioskBoard != "" || r.URL.Query().Get("kiosk") == "1",
		"revision":          snap.Revision,
		"read_only":         snap.ReadOnly,
		"source_file":       cleanBoard.SourceFile,
		"discovery_warning": discWarn,
	})
}

type layoutTabInput struct {
	ID     string            `json:"id"`
	Label  string            `json:"label"`
	Widget layoutWidgetInput `json:"widget"`
}

type layoutWidgetInput struct {
	Type         string                   `json:"type"`
	URL          string                   `json:"url"`
	Socket       string                   `json:"socket"`
	APIKey       string                   `json:"api_key"`
	Username     string                   `json:"username"`
	Password     string                   `json:"password"`
	Token        string                   `json:"token"`
	Headers      map[string]string        `json:"headers"`
	Method       string                   `json:"method"`
	Body         string                   `json:"body"`
	Refresh      string                   `json:"refresh"`
	Cadence      string                   `json:"cadence"`
	Source       string                   `json:"source"`
	Subreddits   []string                 `json:"subreddits"`
	AllowNSFW    bool                     `json:"allow_nsfw"`
	AllowViewers bool                     `json:"allow_viewers"`
	Confirm      bool                     `json:"confirm"`
	ConfirmText  string                   `json:"confirm_text"`
	ClearSecrets []string                 `json:"clear_secrets"`
	ClearURL     bool                     `json:"clear_url"`
	Fields       []config.WidgetFieldSpec `json:"fields"`
	Tabs         []layoutTabInput         `json:"tabs"`
	Options      map[string]any           `json:"options"`
}

type layoutItemInput struct {
	ID           string             `json:"id"`
	Name         string             `json:"name"`
	Href         string             `json:"href"`
	Icon         string             `json:"icon"`
	IconColor    string             `json:"icon_color"`
	Style        string             `json:"style"`
	Color        string             `json:"color"`
	Description  string             `json:"description"`
	Container    string             `json:"container"`
	Ping         string             `json:"ping"`
	HideOnMobile bool               `json:"hide_on_mobile"`
	W            int                `json:"w"`
	H            int                `json:"h"`
	Fit          bool               `json:"fit"`
	MinW         int                `json:"min_w"`
	MaxW         int                `json:"max_w"`
	MinH         int                `json:"min_h"`
	MaxH         int                `json:"max_h"`
	X            *int               `json:"x"`
	Y            *int               `json:"y"`
	Discovered   bool               `json:"discovered"`
	CopyFrom     string             `json:"copy_from"`
	Widget       *layoutWidgetInput `json:"widget"`
}

type layoutGroupInput struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Collapsed bool              `json:"collapsed"`
	W         int               `json:"w"`
	H         int               `json:"h"`
	Cols      int               `json:"cols"`
	Items     []layoutItemInput `json:"items"`
}

func convertWidgetInput(w *layoutWidgetInput, itemName string, validateSecretRefs bool) (*config.WidgetConfig, error) {
	return convertWidgetInputMode(w, itemName, validateSecretRefs, false)
}

func convertWidgetInputMode(w *layoutWidgetInput, itemName string, validateSecretRefs, inTab bool) (*config.WidgetConfig, error) {
	if validateSecretRefs {
		for _, pair := range []struct {
			field string
			val   string
		}{
			{"api_key", w.APIKey},
			{"username", w.Username},
			{"password", w.Password},
			{"token", w.Token},
		} {
			if strings.TrimSpace(pair.val) != "" && !config.IsValidSecretRef(pair.val) {
				return nil, fmt.Errorf("%s on %q must use ${secret:key} or ${ENV_VAR} reference (never store plaintext credentials in deck.yaml)", pair.field, itemName)
			}
		}
		for hk, hv := range w.Headers {
			low := strings.ToLower(strings.TrimSpace(hk))
			isSensitive := low == "authorization" || low == "cookie" || strings.Contains(low, "token") || strings.Contains(low, "secret") || strings.Contains(low, "key") || strings.Contains(low, "auth")
			if isSensitive && strings.TrimSpace(hv) != "" && !config.IsValidSecretRef(hv) && !strings.Contains(hv, "${secret:") && !strings.Contains(hv, "${") {
				return nil, fmt.Errorf("sensitive header %q on %q must reference ${secret:key} or ${ENV_VAR}", hk, itemName)
			}
		}
	}
	var tabs []config.TabWidgetConfig
	if len(w.Tabs) > 0 {
		tabs = make([]config.TabWidgetConfig, len(w.Tabs))
		for ti, tb := range w.Tabs {
			tw, err := convertWidgetInputMode(&tb.Widget, fmt.Sprintf("%s/%s", itemName, tb.Label), validateSecretRefs, true)
			if err != nil {
				return nil, err
			}
			tabs[ti] = config.TabWidgetConfig{ID: tb.ID, Label: tb.Label, Widget: *tw}
		}
	}
	opts := sanitizeWidgetOptionsInput(w, inTab)
	return &config.WidgetConfig{
		Type:         w.Type,
		URL:          w.URL,
		Socket:       w.Socket,
		APIKey:       strings.TrimSpace(w.APIKey),
		Username:     strings.TrimSpace(w.Username),
		Password:     strings.TrimSpace(w.Password),
		Token:        strings.TrimSpace(w.Token),
		Headers:      w.Headers,
		Method:       w.Method,
		Body:         w.Body,
		Refresh:      w.Refresh,
		Cadence:      w.Cadence,
		Source:       w.Source,
		Subreddits:   w.Subreddits,
		AllowNSFW:    w.AllowNSFW,
		AllowViewers: w.AllowViewers,
		Confirm:      w.Confirm,
		ConfirmText:  w.ConfirmText,
		Fields:       w.Fields,
		Tabs:         tabs,
		Options:      opts,
	}, nil
}

func sanitizeWidgetOptionsInput(w *layoutWidgetInput, inTab bool) map[string]any {
	if w == nil {
		return nil
	}
	isCal := strings.EqualFold(strings.TrimSpace(w.Type), "calendar")
	urlCleared := w.ClearURL
	for _, cf := range w.ClearSecrets {
		if cf == "url" {
			urlCleared = true
			break
		}
	}
	if len(w.Options) == 0 {
		if isCal && inTab && urlCleared {
			return map[string]any{"clear_url": true}
		}
		return w.Options
	}
	opts := make(map[string]any, len(w.Options))
	for k, v := range w.Options {
		if isCal && k == "has_url" {
			continue
		}
		if isCal && k == "feeds" && v != nil {
			if cleaned, ok := sanitizeCalendarFeedsOption(v); ok {
				opts[k] = cleaned
				continue
			}
		}
		opts[k] = v
	}
	if isCal && inTab && urlCleared {
		opts["clear_url"] = true
	}
	return opts
}

func sanitizeCalendarFeedsOption(raw any) ([]map[string]any, bool) {
	feeds, ok := extractCalendarFeedMaps(raw)
	if !ok {
		return nil, false
	}
	out := make([]map[string]any, 0, len(feeds))
	for _, f := range feeds {
		cf := make(map[string]any, len(f))
		for k, v := range f {
			if k == "has_url" {
				continue
			}
			cf[k] = v
		}
		out = append(out, cf)
	}
	return out, true
}

func convertLayoutItem(it layoutItemInput, cleared map[string]map[string]bool, validateSecretRefs bool) (config.ItemConfig, error) {
	if it.Href != "" && !config.IsSafeHref(it.Href) {
		return config.ItemConfig{}, fmt.Errorf("unsafe href scheme on %q (only http, https, mailto, or relative paths are allowed)", it.Name)
	}
	ic := config.ItemConfig{
		ID:           it.ID,
		Name:         it.Name,
		Href:         it.Href,
		Icon:         it.Icon,
		IconColor:    it.IconColor,
		Style:        it.Style,
		Color:        it.Color,
		Description:  it.Description,
		Container:    it.Container,
		Ping:         it.Ping,
		HideOnMobile: it.HideOnMobile,
		W:            it.W,
		H:            it.H,
		Fit:          it.Fit,
		MinW:         it.MinW,
		MaxW:         it.MaxW,
		MinH:         it.MinH,
		MaxH:         it.MaxH,
		X:            it.X,
		Y:            it.Y,
		CopyFrom:     it.CopyFrom,
	}
	if it.Widget != nil {
		if cleared != nil && it.ID != "" && (len(it.Widget.ClearSecrets) > 0 || it.Widget.ClearURL) {
			if cleared[it.ID] == nil {
				cleared[it.ID] = map[string]bool{}
			}
			for _, cf := range it.Widget.ClearSecrets {
				cleared[it.ID][cf] = true
			}
			if it.Widget.ClearURL {
				cleared[it.ID]["url"] = true
			}
		}
		wc, err := convertWidgetInput(it.Widget, it.Name, validateSecretRefs)
		if err != nil {
			return ic, err
		}
		ic.Widget = wc
	}
	return ic, nil
}

func convertLayoutPayload(inItems []layoutItemInput, inGroups []layoutGroupInput) ([]config.ItemConfig, []config.GroupConfig, map[string]map[string]bool, error) {
	cleared := map[string]map[string]bool{}
	items := make([]config.ItemConfig, 0, len(inItems))
	for _, it := range inItems {
		if it.Discovered {
			continue
		}
		ic, err := convertLayoutItem(it, cleared, true)
		if err != nil {
			return nil, nil, nil, err
		}
		items = append(items, ic)
	}
	groups := make([]config.GroupConfig, 0, len(inGroups))
	for _, g := range inGroups {
		gc := config.GroupConfig{
			ID:        g.ID,
			Name:      g.Name,
			Collapsed: g.Collapsed,
			W:         g.W,
			H:         g.H,
			Cols:      g.Cols,
			Items:     make([]config.ItemConfig, 0, len(g.Items)),
		}
		sawDiscovered := false
		for _, it := range g.Items {
			if it.Discovered {
				sawDiscovered = true
				continue
			}
			ic, err := convertLayoutItem(it, cleared, true)
			if err != nil {
				return nil, nil, nil, err
			}
			gc.Items = append(gc.Items, ic)
		}
		if len(gc.Items) == 0 && sawDiscovered {
			continue
		}
		groups = append(groups, gc)
	}
	return items, groups, cleared, nil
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
		Revision string             `json:"revision"`
		Items    []layoutItemInput  `json:"items"`
		Groups   []layoutGroupInput `json:"groups"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid layout JSON")
		return
	}
	items, groups, cleared, err := convertLayoutPayload(req.Items, req.Groups)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	isAdmin := auth.CanAdmin(act) || (snap != nil && strings.EqualFold(snap.Config.Auth.Mode, "none"))
	if isAdmin {
		s.fillCopies(b, items, cleared)
		for gi := range groups {
			s.fillCopies(b, groups[gi].Items, cleared)
		}
	} else {
		if len(cleared) > 0 {
			writeErr(w, http.StatusForbidden, "Admin access required to clear widget secrets")
			return
		}
		if err := config.ValidateNonAdminBoardWidgetChanges(b, items, groups, true); err != nil {
			writeErr(w, http.StatusForbidden, err.Error())
			return
		}
	}
	newSnap, err := s.cfgMgr.ApplyBoardLayoutWithClears(b.Slug, req.Revision, items, groups, cleared)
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
	if !isAdmin {
		s.cfgMgr.MarkLastSaveByEditor(act.Subject, b.Slug, newSnap.Revision)
	}
	s.recordAudit(r, fallback(act.Subject, "editor"), "board.layout.save", b.Slug, "")
	s.sse.Broadcast("config", newSnap.Revision)
	writeJSON(w, http.StatusOK, map[string]any{"revision": newSnap.Revision})
}

func (s *Server) handleCreateBoard(w http.ResponseWriter, r *http.Request) {
	act, snap := s.actorAndConfig(r)
	if snap == nil || snap.Config == nil {
		writeErr(w, http.StatusConflict, "Deck not initialized")
		return
	}
	var req struct {
		Revision    string   `json:"revision"`
		Slug        string   `json:"slug"`
		Title       string   `json:"title"`
		Cols        int      `json:"cols"`
		MaxWidth    string   `json:"max_width"`
		RowHeightPx int      `json:"row_height_px"`
		Rows        int      `json:"rows"`
		Kiosk       bool     `json:"kiosk"`
		ViewAccess  []string `json:"view_access"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid board payload")
		return
	}
	if req.Kiosk && !auth.CanAdmin(act) && !strings.EqualFold(snap.Config.Auth.Mode, "none") {
		writeErr(w, http.StatusForbidden, "Admin access required to change kiosk mode")
		return
	}
	newSnap, err := s.cfgMgr.CreateBoardWithMeta(req.Revision, req.Slug, config.BoardMetaUpdate{
		Title:       req.Title,
		Cols:        req.Cols,
		MaxWidth:    req.MaxWidth,
		RowHeightPx: req.RowHeightPx,
		Rows:        req.Rows,
		Kiosk:       req.Kiosk,
		ViewAccess:  req.ViewAccess,
	})
	if err != nil {
		if errors.Is(err, config.ErrRevisionConflict) {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	slug := strings.TrimSpace(strings.ToLower(req.Slug))
	s.recordAudit(r, fallback(act.Subject, "editor"), "board.create", slug, req.Title)
	s.sse.Broadcast("config", newSnap.Revision)
	writeJSON(w, http.StatusCreated, map[string]any{"slug": slug, "revision": newSnap.Revision})
}

func (s *Server) handleUpdateBoardSettings(w http.ResponseWriter, r *http.Request) {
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
		Revision    string    `json:"revision"`
		Title       *string   `json:"title"`
		Cols        *int      `json:"cols"`
		MaxWidth    *string   `json:"max_width"`
		RowHeightPx *int      `json:"row_height_px"`
		Rows        *int      `json:"rows"`
		Kiosk       *bool     `json:"kiosk"`
		ViewAccess  *[]string `json:"view_access"`
		EditAccess  *[]string `json:"edit_access"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid board settings payload")
		return
	}
	if (req.ViewAccess != nil || req.EditAccess != nil) && !auth.CanAdmin(act) && snap != nil && !strings.EqualFold(snap.Config.Auth.Mode, "none") {
		writeErr(w, http.StatusForbidden, "Admin access required to change board visibility")
		return
	}
	// The settings dialog always sends kiosk, so only a change needs admin.
	if req.Kiosk != nil && *req.Kiosk != b.Kiosk && !auth.CanAdmin(act) && snap != nil && !strings.EqualFold(snap.Config.Auth.Mode, "none") {
		writeErr(w, http.StatusForbidden, "Admin access required to change kiosk mode")
		return
	}
	newSnap, err := s.cfgMgr.UpdateBoardMeta(req.Revision, b.Slug, config.BoardMetaPatch{
		Title:       req.Title,
		Cols:        req.Cols,
		MaxWidth:    req.MaxWidth,
		RowHeightPx: req.RowHeightPx,
		Rows:        req.Rows,
		Kiosk:       req.Kiosk,
		ViewAccess:  req.ViewAccess,
		EditAccess:  req.EditAccess,
	})
	if err != nil {
		if errors.Is(err, config.ErrRevisionConflict) {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, fallback(act.Subject, "editor"), "board.settings.save", b.Slug, "")
	s.sse.Broadcast("config", newSnap.Revision)
	writeJSON(w, http.StatusOK, map[string]any{"revision": newSnap.Revision})
}

func (s *Server) handleGetBoardContainers(w http.ResponseWriter, r *http.Request) {
	_, snap, b, ok := s.findAuthorizedBoard(r, false)
	if !ok {
		writeErr(w, http.StatusNotFound, "Board not found")
		return
	}
	referenced := map[string]bool{}
	for _, it := range b.Items {
		if it.Container != "" {
			referenced[it.Container] = true
		}
	}
	for _, g := range b.Groups {
		for _, it := range g.Items {
			if it.Container != "" {
				referenced[it.Container] = true
			}
		}
	}
	if len(snap.Config.Discovery.Docker) > 0 && (b.Slug == "main" || b.Slug == snap.Config.DefaultBoard) {
		discGroups, _ := discovery.DiscoverGroups(r.Context(), snap.Config, snap.Secrets)
		for _, dg := range discGroups {
			for _, it := range dg.Items {
				if it.Container != "" {
					referenced[it.Container] = true
				}
			}
		}
	}
	byName := map[string]discovery.ContainerInfo{}
	if len(snap.Config.Discovery.Docker) > 0 && len(referenced) > 0 {
		list, _ := discovery.CollectContainers(r.Context(), snap.Config, snap.Secrets)
		for _, c := range list {
			if referenced[c.Name] || referenced[c.ID] {
				c.Labels = nil
				byName[c.Name] = c
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"containers": byName})
}

func (s *Server) handleDeleteBoard(w http.ResponseWriter, r *http.Request) {
	act, _ := s.actorAndConfig(r)
	slug := r.PathValue("slug")
	newSnap, err := s.cfgMgr.DeleteBoard("", slug)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, fallback(act.Subject, "admin"), "board.delete", slug, "")
	s.sse.Broadcast("config", newSnap.Revision)
	writeJSON(w, http.StatusOK, map[string]any{"revision": newSnap.Revision})
}

func (s *Server) handleGetBoardYAML(w http.ResponseWriter, r *http.Request) {
	act, snap, b, ok := s.findAuthorizedBoard(r, true)
	if !ok {
		if b != nil {
			writeErr(w, http.StatusForbidden, "Edit access required")
			return
		}
		writeErr(w, http.StatusNotFound, "Board not found")
		return
	}
	var raw, file string
	var err error
	if auth.CanAdmin(act) || (snap != nil && strings.EqualFold(snap.Config.Auth.Mode, "none")) {
		raw, file, err = s.cfgMgr.ReadBoardRawYAML(b.Slug)
	} else {
		raw, file, err = s.cfgMgr.ReadBoardSubtreeYAML(b.Slug)
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	curSnap := s.cfgMgr.Snapshot()
	writeJSON(w, http.StatusOK, map[string]any{"file": file, "yaml": raw, "revision": curSnap.Revision})
}

func (s *Server) handlePutBoardYAML(w http.ResponseWriter, r *http.Request) {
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
		Revision string `json:"revision"`
		YAML     string `json:"yaml"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid request")
		return
	}
	var newSnap *config.Snapshot
	var err error
	isAdmin := auth.CanAdmin(act) || (snap != nil && strings.EqualFold(snap.Config.Auth.Mode, "none"))
	if isAdmin {
		newSnap, err = s.cfgMgr.SaveRawYAML(b.Slug, req.Revision, req.YAML)
	} else {
		newSnap, err = s.cfgMgr.SaveBoardSubtreeYAML(b.Slug, req.Revision, req.YAML)
	}
	if err != nil {
		if errors.Is(err, config.ErrRevisionConflict) {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		if errors.Is(err, config.ErrAdminSecretRefRequired) || strings.Contains(err.Error(), "admin required") {
			writeErr(w, http.StatusForbidden, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !isAdmin {
		s.cfgMgr.MarkLastSaveByEditor(act.Subject, b.Slug, newSnap.Revision)
	}
	s.recordAudit(r, fallback(act.Subject, "editor"), "board.yaml.save", b.Slug, "")
	s.sse.Broadcast("config", newSnap.Revision)
	writeJSON(w, http.StatusOK, map[string]any{"revision": newSnap.Revision})
}

func (s *Server) handleBoardUndo(w http.ResponseWriter, r *http.Request) {
	act, snap, b, ok := s.findAuthorizedBoard(r, true)
	if !ok {
		writeErr(w, http.StatusForbidden, "Edit access required")
		return
	}
	isAdmin := auth.CanAdmin(act) || (snap != nil && strings.EqualFold(snap.Config.Auth.Mode, "none"))
	var newSnap *config.Snapshot
	var err error
	if isAdmin {
		newSnap, err = s.cfgMgr.UndoLastSave()
	} else {
		newSnap, err = s.cfgMgr.UndoLastBoardSaveByActor(act.Subject, b.Slug)
	}
	if err != nil {
		if errors.Is(err, config.ErrUndoAdminRequired) {
			writeErr(w, http.StatusForbidden, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, fallback(act.Subject, "editor"), "board.undo", b.Slug, "")
	s.sse.Broadcast("config", newSnap.Revision)
	writeJSON(w, http.StatusOK, map[string]any{"revision": newSnap.Revision})
}

func (s *Server) handleRotateKioskToken(w http.ResponseWriter, r *http.Request) {
	act, snap, b, ok := s.findAuthorizedBoard(r, true)
	if !ok || b == nil {
		writeErr(w, http.StatusNotFound, "Board not found")
		return
	}
	if !auth.CanAdmin(act) && snap != nil && !strings.EqualFold(snap.Config.Auth.Mode, "none") {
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
	newSnap, err := s.cfgMgr.SetBoardKioskToken(b.Slug, "${secret:"+secKey+"}")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, fallback(act.Subject, "admin"), "kiosk.token.rotate", b.Slug, "")
	s.sse.Broadcast("config", newSnap.Revision)
	writeJSON(w, http.StatusOK, map[string]any{
		"token":    plain,
		"url":      fmt.Sprintf("/b/%s?token=%s", b.Slug, plain),
		"revision": newSnap.Revision,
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
	if snap == nil || snap.Config == nil {
		writeErr(w, http.StatusConflict, "Deck not initialized")
		return
	}
	bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, 256*1024))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid theme payload")
		return
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(bodyBytes, &raw); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid theme payload")
		return
	}
	themeRaw, hasTheme := raw["theme"]
	if !hasTheme || len(bytesTrimSpace(themeRaw)) == 0 {
		writeErr(w, http.StatusBadRequest, "theme object is required (expected {\"revision\":...,\"theme\":{...}})")
		return
	}
	var themeFields map[string]any
	if err := json.Unmarshal(themeRaw, &themeFields); err != nil || len(themeFields) == 0 {
		writeErr(w, http.StatusBadRequest, "theme payload must contain at least one theme field")
		return
	}
	var req struct {
		Revision string             `json:"revision"`
		Theme    config.ThemeConfig `json:"theme"`
	}
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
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

func bytesTrimSpace(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

func (s *Server) findItemInBoard(b *config.BoardSpec, id string) *config.ItemConfig {
	for ii := range b.Items {
		if b.Items[ii].ID == id {
			return &b.Items[ii]
		}
	}
	for gi := range b.Groups {
		for ii := range b.Groups[gi].Items {
			if b.Groups[gi].Items[ii].ID == id {
				return &b.Groups[gi].Items[ii]
			}
		}
	}
	return nil
}

func (s *Server) findItemWithDiscovery(ctx context.Context, snap *config.Snapshot, b *config.BoardSpec, id string) *config.ItemConfig {
	if it := s.findItemInBoard(b, id); it != nil {
		return it
	}
	if snap != nil && snap.Config != nil && (b.Slug == "main" || b.Slug == snap.Config.DefaultBoard) {
		if len(snap.Config.Discovery.Docker) > 0 {
			discGroups, _ := discovery.DiscoverGroups(ctx, snap.Config, snap.Secrets)
			for gi := range discGroups {
				for ii := range discGroups[gi].Items {
					if discGroups[gi].Items[ii].ID == id {
						candidate := discGroups[gi].Items[ii]
						return &candidate
					}
				}
			}
		}
		if len(snap.Config.Discovery.Kubernetes) > 0 {
			k8sGroups, _ := discovery.DiscoverKubernetesGroups(ctx, snap.Config, snap.Secrets)
			for gi := range k8sGroups {
				for ii := range k8sGroups[gi].Items {
					if k8sGroups[gi].Items[ii].ID == id {
						candidate := k8sGroups[gi].Items[ii]
						return &candidate
					}
				}
			}
		}
	}
	return nil
}

func (s *Server) handleGetWidget(w http.ResponseWriter, r *http.Request) {
	act, snap, b, ok := s.findAuthorizedBoard(r, false)
	if !ok {
		writeErr(w, http.StatusNotFound, "Board not found")
		return
	}
	it := s.findItemWithDiscovery(r.Context(), snap, b, r.PathValue("id"))
	if it == nil {
		writeErr(w, http.StatusNotFound, "Widget not found")
		return
	}
	s.widgets.Cache().SetRevision(snap.Revision)
	// Restrict ?refresh=1 cache bypass to authenticated users (or auth.mode=none).
	force := r.URL.Query().Get("refresh") == "1" && (act.Authenticated || strings.EqualFold(snap.Config.Auth.Mode, "none"))
	if it.Widget != nil && it.Widget.Type == "tabs" {
		tabIdx, _ := strconv.Atoi(r.URL.Query().Get("tab"))
		res := s.widgets.EvaluateWidgetTab(r.Context(), snap.Config, snap.Secrets, b, it, tabIdx, force)
		writeJSON(w, http.StatusOK, res)
		return
	}
	res := s.widgets.EvaluateWidget(r.Context(), snap.Config, snap.Secrets, b, it, force)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleProxyEndpoint(w http.ResponseWriter, r *http.Request) {
	_, snap, b, ok := s.findAuthorizedBoard(r, false)
	if !ok {
		writeErr(w, http.StatusNotFound, "Board not found")
		return
	}
	it := s.findItemWithDiscovery(r.Context(), snap, b, r.PathValue("id"))
	if it == nil {
		writeErr(w, http.StatusNotFound, "Item not found")
		return
	}
	s.widgets.Cache().SetRevision(snap.Revision)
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
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(b)
}

func (s *Server) handleListIcons(w http.ResponseWriter, _ *http.Request) {
	list, err := s.widgets.ListCustomIcons()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"icons": list})
}

func (s *Server) handleUploadIcon(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, widgets.MaxIconArchiveBytes+32*1024)
	if err := r.ParseMultipartForm(widgets.MaxIconArchiveBytes + 32*1024); err != nil {
		writeErr(w, http.StatusBadRequest, "Upload exceeds 5 MB or is not a valid multipart payload")
		return
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "file field is required")
		return
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, widgets.MaxIconArchiveBytes))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	info, err := s.widgets.SaveIconUpload(hdr.Filename, raw)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	act, _ := s.actorAndConfig(r)
	s.recordAudit(r, fallback(act.Subject, "editor"), "icon.upload", info.Name, "")
	writeJSON(w, http.StatusCreated, info)
}

func (s *Server) handleDeleteIcon(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := s.widgets.DeleteCustomIcon(name); err != nil {
		if errors.Is(err, widgets.ErrIconNotFound) {
			writeErr(w, http.StatusNotFound, "Icon not found")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	act, _ := s.actorAndConfig(r)
	s.recordAudit(r, fallback(act.Subject, "admin"), "icon.delete", name, "")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) resolveNotesTarget(b *config.BoardSpec, itemID, tabParam string) (string, string, bool) {
	it := s.findItemInBoard(b, itemID)
	if it == nil || it.Widget == nil {
		return "", "", false
	}
	if it.Widget.Type == "tabs" {
		if len(it.Widget.Tabs) == 0 {
			return "", "", false
		}
		tabIdx, _ := strconv.Atoi(tabParam)
		if tabIdx < 0 || tabIdx >= len(it.Widget.Tabs) {
			tabIdx = 0
		}
		return it.Widget.Tabs[tabIdx].Widget.Type, it.ID + ":tab:" + tabNoteKey(it.Widget.Tabs, tabIdx), true
	}
	return it.Widget.Type, it.ID, true
}

// tabNoteKey keeps a note with its tab. A tab without an id keeps the position key used before ids existed.
func tabNoteKey(tabs []config.TabWidgetConfig, i int) string {
	if tabs[i].ID != "" {
		return tabs[i].ID
	}
	pos := strconv.Itoa(i)
	for _, t := range tabs {
		if t.ID == pos {
			return "p" + pos
		}
	}
	return pos
}

func (s *Server) handleGetWidgetNote(w http.ResponseWriter, r *http.Request) {
	act, snap, b, ok := s.findAuthorizedBoard(r, false)
	if !ok {
		writeErr(w, http.StatusNotFound, "Board not found")
		return
	}
	wType, scopedID, found := s.resolveNotesTarget(b, r.PathValue("id"), r.URL.Query().Get("tab"))
	if !found || wType != "notes" {
		writeErr(w, http.StatusNotFound, "Notes widget not found")
		return
	}
	if b.Kiosk || act.KioskBoard != "" || r.URL.Query().Get("kiosk") == "1" {
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated": false,
			"kiosk":         true,
			"content":       "",
		})
		return
	}
	if !act.Authenticated || strings.TrimSpace(act.Subject) == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated": false,
			"auth_mode":     snap.Config.Auth.Mode,
			"content":       "",
		})
		return
	}
	note, exists, err := s.db.GetUserNote(r.Context(), act.Subject, b.Slug, scopedID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !exists {
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated": true,
			"board_slug":    b.Slug,
			"item_id":       scopedID,
			"content":       "",
			"updated_at":    int64(0),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"board_slug":    note.BoardSlug,
		"item_id":       note.ItemID,
		"content":       note.Content,
		"updated_at":    note.UpdatedAt,
	})
}

func (s *Server) handlePutWidgetNote(w http.ResponseWriter, r *http.Request) {
	act, _, b, ok := s.findAuthorizedBoard(r, false)
	if act.KioskBoard != "" || (ok && b != nil && (b.Kiosk || r.URL.Query().Get("kiosk") == "1")) {
		writeErr(w, http.StatusForbidden, "Notes cannot be modified in Kiosk mode")
		return
	}
	if !act.Authenticated || strings.TrimSpace(act.Subject) == "" {
		writeErr(w, http.StatusUnauthorized, "Authentication required")
		return
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "Board not found")
		return
	}
	wType, scopedID, found := s.resolveNotesTarget(b, r.PathValue("id"), r.URL.Query().Get("tab"))
	if !found {
		writeErr(w, http.StatusNotFound, "Notes widget not found")
		return
	}
	if wType != "notes" {
		writeErr(w, http.StatusBadRequest, "Widget is not a notes widget")
		return
	}
	var req struct {
		Content string `json:"content"`
	}
	// JSON escaping can grow a 16 KiB note up to six times.
	if err := json.NewDecoder(io.LimitReader(r.Body, 6*16384+1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid note JSON payload")
		return
	}
	if len([]byte(req.Content)) > 16384 {
		writeErr(w, http.StatusBadRequest, "Note exceeds 16 KiB limit")
		return
	}
	note := store.UserNote{
		UserID:    act.Subject,
		BoardSlug: b.Slug,
		ItemID:    scopedID,
		Content:   req.Content,
		UpdatedAt: time.Now().Unix(),
	}
	if err := s.db.UpsertUserNote(r.Context(), note); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"board_slug":    note.BoardSlug,
		"item_id":       note.ItemID,
		"content":       note.Content,
		"updated_at":    note.UpdatedAt,
	})
}

func (s *Server) handleWidgetAction(w http.ResponseWriter, r *http.Request) {
	act, snap, b, ok := s.findAuthorizedBoard(r, false)
	if !ok {
		writeErr(w, http.StatusNotFound, "Board not found")
		return
	}
	if b.Kiosk || act.KioskBoard != "" {
		writeErr(w, http.StatusForbidden, "Widget actions are disabled in Kiosk mode")
		return
	}
	it := s.findItemInBoard(b, r.PathValue("id"))
	if it == nil || it.Widget == nil {
		writeErr(w, http.StatusNotFound, "Widget not found")
		return
	}
	var body struct {
		Tab      *int   `json:"tab"`
		EntityID string `json:"entity_id"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body)
	}
	tabIdx := 0
	if body.Tab != nil {
		tabIdx = *body.Tab
	}
	if qTab := r.URL.Query().Get("tab"); qTab != "" {
		tabIdx, _ = strconv.Atoi(qTab)
	}
	childAllowViewers := false
	resolvedType := it.Widget.Type
	if it.Widget.Type == "tabs" && len(it.Widget.Tabs) > 0 {
		if tabIdx < 0 || tabIdx >= len(it.Widget.Tabs) {
			tabIdx = 0
		}
		childAllowViewers = it.Widget.Tabs[tabIdx].Widget.AllowViewers
		resolvedType = it.Widget.Tabs[tabIdx].Widget.Type
	}
	canAct := auth.CanEditBoard(act, snap.Config, b) || it.Widget.AllowViewers || childAllowViewers
	if !canAct {
		writeErr(w, http.StatusForbidden, "Edit access required for this widget action")
		return
	}
	params := widgets.ActionParams{
		EntityID: strings.TrimSpace(body.EntityID),
	}
	res, err := s.widgets.ExecuteWidgetActionTabWithParams(r.Context(), snap.Config, snap.Secrets, b.Slug, it, tabIdx, params)
	if err != nil {
		s.recordAudit(r, fallback(act.Subject, "viewer"), "widget.action.failed", it.ID, err.Error())
		if resolvedType == "ha-room" {
			msg := err.Error()
			switch {
			case strings.Contains(msg, "not configured in this ha-room widget"), strings.Contains(msg, "cannot be toggled"):
				writeErr(w, http.StatusForbidden, msg)
				return
			case strings.Contains(msg, "valid entity_id is required"), strings.Contains(msg, "options.entities"):
				writeErr(w, http.StatusBadRequest, msg)
				return
			}
		}
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	s.recordAudit(r, fallback(act.Subject, "viewer"), "widget.action", b.Slug+"/"+it.ID, it.Widget.Type)
	writeJSON(w, http.StatusOK, res)
}

// handleListDiscoverableContainers feeds the "Found on your network" suggestions: running containers
// from the configured read-only Docker sources. Labels are never sent.
func (s *Server) handleListDiscoverableContainers(w http.ResponseWriter, r *http.Request) {
	_, snap := s.actorAndConfig(r)
	type suggestion struct {
		Name  string `json:"name"`
		Image string `json:"image"`
		Port  int    `json:"port,omitempty"`
	}
	out := []suggestion{}
	if snap != nil && snap.Config != nil {
		list, err := discovery.CollectContainers(r.Context(), snap.Config, snap.Secrets)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		for _, c := range list {
			if c.State == "running" {
				out = append(out, suggestion{Name: c.Name, Image: c.Image, Port: c.Port})
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePreviewWidget(w http.ResponseWriter, r *http.Request) {
	act, snap := s.actorAndConfig(r)
	if snap == nil || snap.Config == nil {
		writeErr(w, http.StatusConflict, "Deck not initialized")
		return
	}
	var req struct {
		Item             layoutItemInput   `json:"item"`
		EphemeralSecrets map[string]string `json:"ephemeral_secrets"`
		Board            string            `json:"board"` // set to test with the tile's stored credentials
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256*1024)).Decode(&req); err != nil || req.Item.Widget == nil {
		writeErr(w, http.StatusBadRequest, "widget payload is required")
		return
	}
	item, err := convertLayoutItem(req.Item, nil, false)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	item.ID = fallback(item.ID, "preview")
	item.Name = fallback(item.Name, "Preview")

	isAdmin := auth.CanAdmin(act) || strings.EqualFold(snap.Config.Auth.Mode, "none")
	sec := &config.Secrets{
		Keys:  map[string]string{},
		NoEnv: !isAdmin,
	}
	if isAdmin && snap.Secrets != nil {
		for k, v := range snap.Secrets.Keys {
			sec.Keys[k] = v
		}
	}
	for k, v := range req.EphemeralSecrets {
		if k != "" && v != "" {
			sec.Keys[k] = v
		}
	}
	if isAdmin && req.Board != "" {
		for _, b := range snap.Config.EffectiveBoards() {
			if b.Slug == req.Board {
				stored := s.findItemInBoard(b, req.Item.ID)
				if stored == nil && item.CopyFrom != "" {
					stored = s.findItemInBoard(b, item.CopyFrom)
				}
				if stored != nil {
					useStoredCredentials(item.Widget, stored.Widget)
				}
			}
		}
	}
	if item.Widget != nil && item.Widget.Type == "tabs" {
		res := s.widgets.EvaluateWidgetTab(r.Context(), snap.Config, sec, &config.BoardSpec{Slug: "_preview"}, &item, 0, true)
		writeJSON(w, http.StatusOK, res)
		return
	}
	res := s.widgets.PreviewWidget(r.Context(), snap.Config, sec, &item)
	writeJSON(w, http.StatusOK, res)
}

// useStoredCredentials fills the blank credentials of a draft from the saved widget, but only for
// the same destination: the preview runs while an address is still being typed.
func useStoredCredentials(draft, stored *config.WidgetConfig) {
	if draft == nil || stored == nil || draft.Type != stored.Type || draft.Socket != stored.Socket {
		return
	}
	if strings.EqualFold(draft.Type, "calendar") {
		if strings.TrimSpace(draft.URL) != "" && draft.URL != stored.URL {
			return
		}
		if calendarDraftHasNewExplicitFeedURL(draft, stored) {
			return
		}
	} else if draft.URL != stored.URL {
		return
	}
	fillCredentials(draft, stored, nil)
}

// fillCredentials copies what browsers never receive from a stored widget into the blanks of dst.
func fillCredentials(dst, src *config.WidgetConfig, skip map[string]bool) {
	for _, f := range []struct {
		name string
		dst  *string
		src  string
	}{
		{"api_key", &dst.APIKey, src.APIKey},
		{"username", &dst.Username, src.Username},
		{"password", &dst.Password, src.Password},
		{"token", &dst.Token, src.Token},
	} {
		if !skip[f.name] {
			*f.dst = fallback(*f.dst, f.src)
		}
	}
	if len(dst.Headers) == 0 && !skip["headers"] {
		dst.Headers = src.Headers
	}
	if strings.EqualFold(dst.Type, "calendar") && strings.EqualFold(src.Type, "calendar") {
		if !skip["url"] && strings.TrimSpace(dst.URL) == "" && strings.TrimSpace(src.URL) != "" {
			dst.URL = src.URL
		}
		fillCalendarFeedCredentials(dst, src)
	}
	for k, v := range src.Options {
		if _, ok := dst.Options[k]; !ok && config.IsRedactedOptionKey(k) {
			if dst.Options == nil {
				dst.Options = map[string]any{}
			}
			dst.Options[k] = v
		}
	}
	if len(dst.Tabs) != len(src.Tabs) {
		return
	}
	for i := range dst.Tabs {
		d, s := &dst.Tabs[i].Widget, &src.Tabs[i].Widget
		if d.Type == s.Type && d.Socket == s.Socket &&
			(d.URL == s.URL || (strings.EqualFold(d.Type, "calendar") && strings.TrimSpace(d.URL) == "" && !calendarDraftHasNewExplicitFeedURL(d, s))) {
			fillCredentials(d, s, nil)
		}
	}
}

func optMapStr(m map[string]any, k string) string {
	if m == nil {
		return ""
	}
	if s, ok := m[k].(string); ok {
		return s
	}
	return ""
}

func optMapBool(m map[string]any, k string) bool {
	if m == nil {
		return false
	}
	switch b := m[k].(type) {
	case bool:
		return b
	case string:
		return strings.EqualFold(strings.TrimSpace(b), "true")
	default:
		return false
	}
}

func extractCalendarFeedMaps(raw any) ([]map[string]any, bool) {
	if raw == nil {
		return nil, true
	}
	switch s := raw.(type) {
	case []map[string]any:
		out := make([]map[string]any, len(s))
		for i, m := range s {
			out[i] = m
		}
		return out, true
	case []any:
		out := make([]map[string]any, 0, len(s))
		for _, el := range s {
			switch m := el.(type) {
			case map[string]any:
				out = append(out, m)
			case map[string]string:
				conv := make(map[string]any, len(m))
				for k, v := range m {
					conv[k] = v
				}
				out = append(out, conv)
			default:
				return nil, false
			}
		}
		return out, true
	default:
		return nil, false
	}
}

// matchCalendarFeedMapsByIdentity matches dstFeeds against srcFeeds strictly by id first,
// then unique non-empty name (never by array index).
func matchCalendarFeedMapsByIdentity(srcFeeds, dstFeeds []map[string]any) []int {
	res := make([]int, len(dstFeeds))
	for i := range res {
		res[i] = -1
	}
	used := make([]bool, len(srcFeeds))
	srcNameCount := map[string]int{}
	dstNameCount := map[string]int{}
	for _, sf := range srcFeeds {
		if nm := strings.TrimSpace(optMapStr(sf, "name")); nm != "" {
			srcNameCount[nm]++
		}
	}
	for _, df := range dstFeeds {
		if nm := strings.TrimSpace(optMapStr(df, "name")); nm != "" {
			dstNameCount[nm]++
		}
	}
	for i, df := range dstFeeds {
		did := strings.TrimSpace(optMapStr(df, "id"))
		if did == "" {
			continue
		}
		for j, sf := range srcFeeds {
			if used[j] {
				continue
			}
			if strings.TrimSpace(optMapStr(sf, "id")) == did {
				res[i] = j
				used[j] = true
				break
			}
		}
	}
	for i, df := range dstFeeds {
		if res[i] != -1 {
			continue
		}
		dnm := strings.TrimSpace(optMapStr(df, "name"))
		if dnm == "" || srcNameCount[dnm] != 1 || dstNameCount[dnm] != 1 {
			continue
		}
		for j, sf := range srcFeeds {
			if used[j] {
				continue
			}
			if strings.TrimSpace(optMapStr(sf, "name")) == dnm {
				res[i] = j
				used[j] = true
				break
			}
		}
	}
	return res
}

func calendarDraftHasNewExplicitFeedURL(draft, stored *config.WidgetConfig) bool {
	if draft == nil || draft.Options == nil {
		return false
	}
	dstFeeds, okDst := extractCalendarFeedMaps(draft.Options["feeds"])
	if !okDst || len(dstFeeds) == 0 {
		return false
	}
	var srcFeeds []map[string]any
	if stored != nil && stored.Options != nil {
		srcFeeds, _ = extractCalendarFeedMaps(stored.Options["feeds"])
	}
	matches := matchCalendarFeedMapsByIdentity(srcFeeds, dstFeeds)
	for i, df := range dstFeeds {
		du := strings.TrimSpace(optMapStr(df, "url"))
		if du == "" {
			continue
		}
		srcIdx := matches[i]
		if srcIdx < 0 {
			return true
		}
		if strings.TrimSpace(optMapStr(srcFeeds[srcIdx], "url")) != du {
			return true
		}
	}
	return false
}

func fillCalendarFeedCredentials(dst, src *config.WidgetConfig) {
	if dst == nil || src == nil || dst.Options == nil || src.Options == nil {
		return
	}
	rawDst, ok := dst.Options["feeds"]
	if !ok || rawDst == nil {
		return
	}
	dstFeeds, okDst := extractCalendarFeedMaps(rawDst)
	srcFeeds, okSrc := extractCalendarFeedMaps(src.Options["feeds"])
	if !okDst || !okSrc || len(dstFeeds) == 0 || len(srcFeeds) == 0 {
		return
	}
	matches := matchCalendarFeedMapsByIdentity(srcFeeds, dstFeeds)
	cloned := make([]map[string]any, len(dstFeeds))
	for i, df := range dstFeeds {
		cf := make(map[string]any, len(df))
		for k, v := range df {
			if k == "has_url" {
				continue
			}
			cf[k] = v
		}
		if srcIdx := matches[i]; srcIdx >= 0 && !optMapBool(cf, "clear_url") {
			if strings.TrimSpace(optMapStr(cf, "url")) == "" {
				if su := strings.TrimSpace(optMapStr(srcFeeds[srcIdx], "url")); su != "" {
					cf["url"] = su
				}
			}
		}
		cloned[i] = cf
	}
	dst.Options["feeds"] = cloned
}

// fillCopies gives duplicated tiles the credentials of the tile they came from. Admins only:
// otherwise an editor could point a copy at their own server and collect the password.
func (s *Server) fillCopies(b *config.BoardSpec, items []config.ItemConfig, cleared map[string]map[string]bool) {
	for i := range items {
		it := &items[i]
		if it.CopyFrom == "" || it.Widget == nil || s.findItemInBoard(b, it.ID) != nil {
			continue
		}
		if src := s.findItemInBoard(b, it.CopyFrom); src != nil && src.Widget != nil && src.Widget.Type == it.Widget.Type {
			fillCredentials(it.Widget, src.Widget, cleared[it.ID])
		}
	}
}

type signIn struct {
	Board    string `json:"board"`
	Item     string `json:"item"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Field    string `json:"field,omitempty"`
	Secret   string `json:"secret,omitempty"`
	Username string `json:"username,omitempty"`
}

// handleListSignIns tells an admin which tiles already have a sign-in, so another tile can reuse it.
// Only ${secret:…} / ${ENV} references are returned, never a value written straight into the config.
func (s *Server) handleListSignIns(w http.ResponseWriter, _ *http.Request) {
	out := []signIn{}
	ref := func(v string) string {
		if config.IsValidSecretRef(v) {
			return strings.TrimSpace(v)
		}
		return ""
	}
	if snap := s.cfgMgr.Snapshot(); snap != nil && snap.Config != nil {
		for _, b := range snap.Config.EffectiveBoards() {
			items := append([]config.ItemConfig{}, b.Items...)
			for _, g := range b.Groups {
				items = append(items, g.Items...)
			}
			for _, it := range items {
				wc := it.Widget
				if wc == nil {
					continue
				}
				si := signIn{Board: b.Slug, Item: it.ID, Name: it.Name, Type: wc.Type, Username: ref(wc.Username)}
				for _, f := range [][2]string{{"password", wc.Password}, {"token", wc.Token}, {"api_key", wc.APIKey}} {
					if v := ref(f[1]); v != "" {
						si.Field, si.Secret = f[0], v
						break
					}
				}
				if si.Secret != "" || si.Username != "" {
					out = append(out, si)
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Board+"/"+out[i].Name < out[j].Board+"/"+out[j].Name })
	writeJSON(w, http.StatusOK, map[string]any{"sign_ins": out})
}

func (s *Server) handleListPinnedLinks(w http.ResponseWriter, r *http.Request) {
	act, snap := s.actorAndConfig(r)
	if snap == nil || snap.Config == nil {
		writeJSON(w, http.StatusOK, []config.PinnedLinkConfig{})
		return
	}
	if (strings.EqualFold(snap.Config.Auth.Mode, "required") || snap.Config.Auth.RequireForView) && !act.Authenticated {
		writeJSON(w, http.StatusOK, []config.PinnedLinkConfig{})
		return
	}
	if snap.Config.PinnedLinks == nil {
		writeJSON(w, http.StatusOK, []config.PinnedLinkConfig{})
		return
	}
	writeJSON(w, http.StatusOK, snap.Config.PinnedLinks)
}

func (s *Server) handleAddPinnedLink(w http.ResponseWriter, r *http.Request) {
	act, snap := s.actorAndConfig(r)
	if snap == nil || snap.Config == nil {
		writeErr(w, http.StatusConflict, "Deck not initialized")
		return
	}
	var req struct {
		Title string `json:"title"`
		Href  string `json:"href"`
		Icon  string `json:"icon"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil || strings.TrimSpace(req.Title) == "" || strings.TrimSpace(req.Href) == "" {
		writeErr(w, http.StatusBadRequest, "title and href are required")
		return
	}
	if !config.IsSafeHref(req.Href) {
		writeErr(w, http.StatusBadRequest, "unsafe href scheme (only http, https, mailto, or relative paths are allowed)")
		return
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	link := config.PinnedLinkConfig{
		ID:    "pl_" + hex.EncodeToString(b),
		Title: strings.TrimSpace(req.Title),
		Href:  strings.TrimSpace(req.Href),
		Icon:  strings.TrimSpace(req.Icon),
	}
	newSnap, err := s.cfgMgr.AddPinnedLink(link)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, fallback(act.Subject, "editor"), "pinned.global.add", link.Title, "")
	s.sse.Broadcast("config", newSnap.Revision)
	writeJSON(w, http.StatusCreated, link)
}

func (s *Server) handleDeletePinnedLink(w http.ResponseWriter, r *http.Request) {
	act, snap := s.actorAndConfig(r)
	if snap == nil || snap.Config == nil {
		writeErr(w, http.StatusConflict, "Deck not initialized")
		return
	}
	id := r.PathValue("id")
	newSnap, err := s.cfgMgr.DeletePinnedLink(id)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			writeErr(w, http.StatusNotFound, "Pinned link not found")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, fallback(act.Subject, "editor"), "pinned.global.delete", id, "")
	s.sse.Broadcast("config", newSnap.Revision)
	w.WriteHeader(http.StatusNoContent)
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
	if !config.IsSafeHref(req.Href) {
		writeErr(w, http.StatusBadRequest, "unsafe href scheme (only http, https, mailto, or relative paths are allowed)")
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
		Update      bool     `json:"update"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	err := s.auth.UpsertLocalUser(r.Context(), req.Username, req.DisplayName, req.Role, req.Password, req.Groups, req.Update)
	if errors.Is(err, auth.ErrUserExists) {
		writeErr(w, http.StatusConflict, "User already exists (use update action to modify)")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	act, _ := s.actorAndConfig(r)
	s.recordAudit(r, fallback(act.Subject, "admin"), "user.create", req.Username, req.Role)
	writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	target := strings.TrimSpace(r.PathValue("username"))
	var req struct {
		DisplayName string   `json:"display_name"`
		Role        string   `json:"role"`
		Password    string   `json:"password"`
		Groups      []string `json:"groups"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	if err := s.auth.UpsertLocalUser(r.Context(), target, req.DisplayName, req.Role, req.Password, req.Groups, true); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	act, _ := s.actorAndConfig(r)
	s.recordAudit(r, fallback(act.Subject, "admin"), "user.update", target, req.Role)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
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

func (s *Server) handleListSecrets(w http.ResponseWriter, _ *http.Request) {
	keys, err := config.ListSecretKeys(s.cfgMgr.DataDir())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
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

func (s *Server) handleGetOIDC(w http.ResponseWriter, _ *http.Request) {
	snap := s.cfgMgr.Snapshot()
	if snap == nil || snap.Config == nil {
		writeErr(w, http.StatusConflict, "Deck not initialized")
		return
	}
	oc := snap.Config.Auth.OIDC
	if oc == nil {
		oc = &config.OIDCConfig{GroupsClaim: "groups"}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"revision":          snap.Revision,
		"enabled":           oc.Enabled,
		"display_name":      oc.DisplayName,
		"issuer":            oc.Issuer,
		"client_id":         oc.ClientID,
		"client_secret_ref": oc.ClientSecret,
		"has_client_secret": strings.TrimSpace(oc.ClientSecret) != "",
		"redirect_url":      oc.RedirectURL,
		"groups_claim":      oc.GroupsClaim,
		"allowed_groups":    oc.AllowedGroups,
		"admin_groups":      oc.AdminGroups,
		"editor_groups":     oc.EditorGroups,
		"ca_bundle":         oc.CABundlePath,
		"auto_redirect":     oc.AutoRedirect,
		"hide_local":        oc.HideLocal,
	})
}

func (s *Server) handlePutOIDC(w http.ResponseWriter, r *http.Request) {
	act, snap := s.actorAndConfig(r)
	if snap == nil || snap.Config == nil {
		writeErr(w, http.StatusConflict, "Deck not initialized")
		return
	}
	var req struct {
		Revision          string   `json:"revision"`
		Enabled           bool     `json:"enabled"`
		DisplayName       string   `json:"display_name"`
		Issuer            string   `json:"issuer"`
		ClientID          string   `json:"client_id"`
		ClientSecretRef   string   `json:"client_secret_ref"`
		ClearClientSecret bool     `json:"clear_client_secret"`
		RedirectURL       string   `json:"redirect_url"`
		GroupsClaim       string   `json:"groups_claim"`
		AllowedGroups     []string `json:"allowed_groups"`
		AdminGroups       []string `json:"admin_groups"`
		EditorGroups      []string `json:"editor_groups"`
		CABundle          string   `json:"ca_bundle"`
		AutoRedirect      bool     `json:"auto_redirect"`
		HideLocal         bool     `json:"hide_local"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid OIDC payload")
		return
	}
	if req.Enabled && (strings.TrimSpace(req.Issuer) == "" || strings.TrimSpace(req.ClientID) == "") {
		writeErr(w, http.StatusBadRequest, "Issuer URL and Client ID are required when OIDC is enabled")
		return
	}
	if req.HideLocal && (!req.Enabled || strings.TrimSpace(req.Issuer) == "" || strings.TrimSpace(req.ClientID) == "") {
		writeErr(w, http.StatusBadRequest, "Cannot hide local login unless OIDC is enabled with valid Issuer and Client ID")
		return
	}
	secretRef := strings.TrimSpace(req.ClientSecretRef)
	if secretRef != "" && !config.IsValidSecretRef(secretRef) {
		writeErr(w, http.StatusBadRequest, "client_secret_ref must use ${secret:key} or ${ENV_VAR}")
		return
	}
	if secretRef == "" && !req.ClearClientSecret && snap.Config.Auth.OIDC != nil {
		secretRef = snap.Config.Auth.OIDC.ClientSecret
	}
	oc := &config.OIDCConfig{
		Enabled:       req.Enabled,
		DisplayName:   strings.TrimSpace(req.DisplayName),
		Issuer:        strings.TrimSpace(req.Issuer),
		ClientID:      strings.TrimSpace(req.ClientID),
		ClientSecret:  secretRef,
		RedirectURL:   strings.TrimSpace(req.RedirectURL),
		GroupsClaim:   fallback(req.GroupsClaim, "groups"),
		AllowedGroups: req.AllowedGroups,
		AdminGroups:   req.AdminGroups,
		EditorGroups:  req.EditorGroups,
		CABundlePath:  strings.TrimSpace(req.CABundle),
		AutoRedirect:  req.AutoRedirect,
		HideLocal:     req.HideLocal,
	}
	newSnap, err := s.cfgMgr.UpdateOIDC(req.Revision, oc)
	if err != nil {
		if errors.Is(err, config.ErrRevisionConflict) {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.oidc.Invalidate()
	s.recordAudit(r, fallback(act.Subject, "admin"), "auth.oidc.save", oc.Issuer, "")
	s.sse.Broadcast("config", newSnap.Revision)
	writeJSON(w, http.StatusOK, map[string]any{"revision": newSnap.Revision, "enabled": oc.Enabled})
}

func (s *Server) handleTestOIDC(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Issuer   string `json:"issuer"`
		CABundle string `json:"ca_bundle"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	meta, err := auth.TestDiscovery(r.Context(), &config.OIDCConfig{
		Issuer:       strings.TrimSpace(req.Issuer),
		CABundlePath: strings.TrimSpace(req.CABundle),
	})
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "discovery": meta})
}

func (s *Server) handleGetHomeAssistant(w http.ResponseWriter, _ *http.Request) {
	snap := s.cfgMgr.Snapshot()
	if snap == nil || snap.Config == nil {
		writeErr(w, http.StatusConflict, "Deck not initialized")
		return
	}
	ha := snap.Config.Integrations.HomeAssistant
	if ha == nil {
		ha = &config.HomeAssistantConfig{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"revision":  snap.Revision,
		"url":       ha.URL,
		"token_ref": ha.Token,
		"has_token": strings.TrimSpace(ha.Token) != "",
		"ca_bundle": ha.CABundlePath,
	})
}

func (s *Server) handlePutHomeAssistant(w http.ResponseWriter, r *http.Request) {
	act, snap := s.actorAndConfig(r)
	if snap == nil || snap.Config == nil {
		writeErr(w, http.StatusConflict, "Deck not initialized")
		return
	}
	var req struct {
		Revision   string `json:"revision"`
		URL        string `json:"url"`
		TokenRef   string `json:"token_ref"`
		ClearToken bool   `json:"clear_token"`
		CABundle   string `json:"ca_bundle"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid Home Assistant payload")
		return
	}
	tokRef := strings.TrimSpace(req.TokenRef)
	if tokRef != "" && !config.IsValidSecretRef(tokRef) {
		writeErr(w, http.StatusBadRequest, "token_ref must use ${secret:key} or ${ENV_VAR}")
		return
	}
	if tokRef == "" && !req.ClearToken && snap.Config.Integrations.HomeAssistant != nil {
		tokRef = snap.Config.Integrations.HomeAssistant.Token
	}
	var ha *config.HomeAssistantConfig
	if strings.TrimSpace(req.URL) != "" || tokRef != "" {
		ha = &config.HomeAssistantConfig{
			URL:          strings.TrimSpace(req.URL),
			Token:        tokRef,
			CABundlePath: strings.TrimSpace(req.CABundle),
		}
	}
	newSnap, err := s.cfgMgr.UpdateHomeAssistant(req.Revision, ha)
	if err != nil {
		if errors.Is(err, config.ErrRevisionConflict) {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, fallback(act.Subject, "admin"), "integration.ha.save", req.URL, "")
	s.sse.Broadcast("config", newSnap.Revision)
	writeJSON(w, http.StatusOK, map[string]any{"revision": newSnap.Revision})
}

func (s *Server) handleTestHomeAssistant(w http.ResponseWriter, r *http.Request) {
	snap := s.cfgMgr.Snapshot()
	if snap == nil {
		writeErr(w, http.StatusConflict, "Deck not initialized")
		return
	}
	var req struct {
		URL            string `json:"url"`
		TokenRef       string `json:"token_ref"`
		EphemeralToken string `json:"ephemeral_token"`
		CABundle       string `json:"ca_bundle"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	tokRef := strings.TrimSpace(req.TokenRef)
	if tokRef == "" && snap.Config != nil && snap.Config.Integrations.HomeAssistant != nil {
		tokRef = snap.Config.Integrations.HomeAssistant.Token
	}
	sec := snap.Secrets
	if strings.TrimSpace(req.EphemeralToken) != "" {
		sec = &config.Secrets{Keys: map[string]string{"_ha_test": strings.TrimSpace(req.EphemeralToken)}}
		tokRef = "${secret:_ha_test}"
	}
	res, err := s.widgets.TestHomeAssistant(r.Context(), &config.HomeAssistantConfig{
		URL:          strings.TrimSpace(req.URL),
		Token:        tokRef,
		CABundlePath: strings.TrimSpace(req.CABundle),
	}, sec)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListHomeAssistantEntities(w http.ResponseWriter, r *http.Request) {
	snap := s.cfgMgr.Snapshot()
	if snap == nil || snap.Config == nil {
		writeErr(w, http.StatusConflict, "Deck not initialized")
		return
	}
	list, err := s.widgets.ListHomeAssistantEntities(r.Context(), snap.Config, snap.Secrets)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entities": list})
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
