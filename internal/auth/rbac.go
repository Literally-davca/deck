package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strings"

	"deck/internal/config"
)

const (
	RoleAdmin  = "admin"
	RoleEditor = "editor"
	RoleViewer = "viewer"
)

// Actor represents the authenticated (or anonymous/kiosk) caller for a request.
type Actor struct {
	Subject       string   `json:"subject"`
	DisplayName   string   `json:"display_name,omitempty"`
	Role          string   `json:"role"` // admin | editor | viewer | anonymous
	Groups        []string `json:"groups,omitempty"`
	Authenticated bool     `json:"authenticated"`
	AuthSource    string   `json:"auth_source,omitempty"` // none | local | forward-auth | oidc | passkey | kiosk
	KioskBoard    string   `json:"kiosk_board,omitempty"`
}

// CanAdmin reports whether actor holds global administrative privileges.
func CanAdmin(a Actor) bool {
	return a.Authenticated && a.Role == RoleAdmin
}

// CanViewBoard evaluates board access.view rules + kiosk token isolation server-side.
func CanViewBoard(a Actor, cfg *config.DeckConfig, b *config.BoardSpec) bool {
	if b == nil {
		return false
	}
	if a.KioskBoard != "" {
		return a.KioskBoard == b.Slug
	}
	if CanAdmin(a) {
		return true
	}
	// If auth mode is "none" and board has no explicit restrictive rules, viewing is open.
	if cfg != nil && strings.EqualFold(cfg.Auth.Mode, "none") && !cfg.Auth.RequireForView && len(b.Access.View) == 0 {
		return true
	}
	for _, rule := range b.Access.View {
		switch {
		case rule == "public":
			return true
		case rule == "authenticated":
			if a.Authenticated {
				return true
			}
		case matchPrincipal(a, rule):
			return true
		}
	}
	// Editors of a board can always view it.
	return CanEditBoard(a, cfg, b)
}

// CanEditBoard evaluates whether actor can mutate board layout/items/YAML.
func CanEditBoard(a Actor, cfg *config.DeckConfig, b *config.BoardSpec) bool {
	if b == nil || a.KioskBoard != "" {
		return false
	}
	if cfg != nil && strings.EqualFold(cfg.Auth.Mode, "none") {
		return true
	}
	if !a.Authenticated {
		return false
	}
	if a.Role == RoleAdmin {
		return true
	}
	if len(b.Access.Edit) == 0 {
		return false
	}
	for _, rule := range b.Access.Edit {
		if matchPrincipal(a, rule) {
			return true
		}
	}
	return false
}

func matchPrincipal(a Actor, rule string) bool {
	if !a.Authenticated {
		return false
	}
	switch {
	case strings.HasPrefix(rule, "role:"):
		want := strings.TrimPrefix(rule, "role:")
		if a.Role == want {
			return true
		}
		// Admin inherits editor/viewer; editor inherits viewer.
		if a.Role == RoleAdmin {
			return true
		}
		if a.Role == RoleEditor && want == RoleViewer {
			return true
		}
		return false
	case strings.HasPrefix(rule, "group:"):
		want := strings.TrimPrefix(rule, "group:")
		for _, g := range a.Groups {
			if g == want {
				return true
			}
		}
		return false
	case strings.HasPrefix(rule, "user:"):
		return a.Subject == strings.TrimPrefix(rule, "user:")
	default:
		return a.Subject == rule
	}
}

// HashKioskToken returns a SHA-256 hex digest of a kiosk token for safe storage.
func HashKioskToken(plain string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(plain)))
	return hex.EncodeToString(sum[:])
}

// VerifyKioskToken checks a presented token against a board's configured token (or ${secret:...} hash/plain).
func VerifyKioskToken(presented string, configured string, secrets *config.Secrets) bool {
	presented = strings.TrimSpace(presented)
	if presented == "" || strings.TrimSpace(configured) == "" {
		return false
	}
	resolved, _ := config.InterpolateString(configured, secrets, nil)
	resolved = strings.TrimSpace(resolved)
	if resolved == "" {
		return false
	}
	if strings.HasPrefix(resolved, "sha256:") {
		wantHex := strings.TrimPrefix(resolved, "sha256:")
		gotHex := HashKioskToken(presented)
		return len(wantHex) == 64 && subtle.ConstantTimeCompare([]byte(gotHex), []byte(wantHex)) == 1
	}
	return subtle.ConstantTimeCompare([]byte(presented), []byte(resolved)) == 1
}
