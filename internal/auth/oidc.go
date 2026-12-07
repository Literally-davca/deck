package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"deck/internal/config"
)

const oidcStateCookie = "deck_oidc_state"

type oidcStatePayload struct {
	State     string `json:"s"`
	Nonce     string `json:"n"`
	Verifier  string `json:"v"`
	ExpiresAt int64  `json:"e"`
}

// OIDCManager handles lazy OIDC discovery, PKCE flows, and zero-DB JIT group mapping.
type OIDCManager struct {
	cfgMgr   *config.Manager
	mu       sync.Mutex
	issuer   string
	caBundle string
	provider *oidc.Provider
}

// NewOIDCManager creates a lazy OIDC manager (never fails startup if IdP is temporarily offline).
func NewOIDCManager(cfgMgr *config.Manager) *OIDCManager {
	return &OIDCManager{cfgMgr: cfgMgr}
}

func (m *OIDCManager) stateSigningKey() ([]byte, error) {
	if m.cfgMgr == nil {
		return nil, errors.New("oidc state key unavailable")
	}
	keyHex, err := config.EnsureSessionKey(m.cfgMgr.DataDir())
	if err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(keyHex)
	if err != nil || len(key) < 32 {
		return nil, errors.New("invalid session key")
	}
	return key[:32], nil
}

func (m *OIDCManager) signStateCookie(raw []byte) (string, error) {
	key, err := m.stateSigningKey()
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(raw)
	payloadB64 := base64.RawURLEncoding.EncodeToString(raw)
	sigB64 := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return payloadB64 + "." + sigB64, nil
}

func (m *OIDCManager) verifyStateCookie(cookieVal string) ([]byte, bool) {
	parts := strings.Split(cookieVal, ".")
	if len(parts) != 2 {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, false
	}
	key, err := m.stateSigningKey()
	if err != nil {
		return nil, false
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(raw)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return nil, false
	}
	return raw, true
}

// Invalidate clears cached OIDC discovery metadata so updated UI settings take effect immediately.
func (m *OIDCManager) Invalidate() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.provider = nil
	m.issuer = ""
	m.caBundle = ""
}

func (m *OIDCManager) getProvider(ctx context.Context, cfg *config.OIDCConfig) (*oidc.Provider, *http.Client, error) {
	if cfg == nil || !cfg.Enabled || cfg.Issuer == "" || cfg.ClientID == "" {
		return nil, nil, errors.New("OIDC is not configured")
	}
	client, err := httpClientWithCA(cfg.CABundlePath)
	if err != nil {
		return nil, nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.provider != nil && m.issuer == cfg.Issuer && m.caBundle == cfg.CABundlePath {
		return m.provider, client, nil
	}
	pCtx := oidc.ClientContext(ctx, client)
	prov, err := oidc.NewProvider(pCtx, cfg.Issuer)
	if err != nil {
		return nil, nil, fmt.Errorf("OIDC discovery failed: %w", err)
	}
	m.provider = prov
	m.issuer = cfg.Issuer
	m.caBundle = cfg.CABundlePath
	return prov, client, nil
}

// TestDiscovery probes <issuer>/.well-known/openid-configuration with an optional custom CA bundle.
func TestDiscovery(ctx context.Context, cfg *config.OIDCConfig) (map[string]any, error) {
	if cfg == nil || strings.TrimSpace(cfg.Issuer) == "" {
		return nil, errors.New("issuer URL is required")
	}
	client, err := httpClientWithCA(cfg.CABundlePath)
	if err != nil {
		return nil, err
	}
	tCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	wellKnown := strings.TrimRight(strings.TrimSpace(cfg.Issuer), "/") + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(tCtx, http.MethodGet, wellKnown, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("discovery request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("discovery returned HTTP %d", resp.StatusCode)
	}
	var doc map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return nil, fmt.Errorf("invalid OIDC discovery JSON: %w", err)
	}
	return map[string]any{
		"issuer":                 doc["issuer"],
		"authorization_endpoint": doc["authorization_endpoint"],
		"token_endpoint":         doc["token_endpoint"],
		"userinfo_endpoint":      doc["userinfo_endpoint"],
		"jwks_uri":               doc["jwks_uri"],
		"scopes_supported":       doc["scopes_supported"],
	}, nil
}

// StartLogin initiates Authorization Code + PKCE redirect.
func (m *OIDCManager) StartLogin(w http.ResponseWriter, r *http.Request, cfg *config.DeckConfig, secrets *config.Secrets) error {
	oc := cfg.Auth.OIDC
	prov, _, err := m.getProvider(r.Context(), oc)
	if err != nil {
		return err
	}
	secret, _ := config.InterpolateString(oc.ClientSecret, secrets, nil)
	oauthCfg := oauth2.Config{
		ClientID:     oc.ClientID,
		ClientSecret: secret,
		Endpoint:     prov.Endpoint(),
		RedirectURL:  resolveRedirectURL(r, oc.RedirectURL),
		Scopes:       []string{oidc.ScopeOpenID, "profile", "groups"},
	}

	state := randB64(24)
	nonce := randB64(24)
	verifier := oauth2.GenerateVerifier()

	raw, _ := json.Marshal(oidcStatePayload{
		State:     state,
		Nonce:     nonce,
		Verifier:  verifier,
		ExpiresAt: time.Now().Add(10 * time.Minute).Unix(),
	})
	signedCookie, err := m.signStateCookie(raw)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     oidcStateCookie,
		Value:    signedCookie,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPSRequest(r),
		MaxAge:   600,
	})
	authURL := oauthCfg.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))
	http.Redirect(w, r, authURL, http.StatusFound)
	return nil
}

// HandleCallback validates HMAC state/nonce/PKCE, clears the one-time cookie, and maps groups claim via explicit allowlists.
func (m *OIDCManager) HandleCallback(w http.ResponseWriter, r *http.Request, cfg *config.DeckConfig, secrets *config.Secrets) (Actor, error) {
	defer http.SetCookie(w, &http.Cookie{
		Name:     oidcStateCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPSRequest(r),
		MaxAge:   -1,
	})
	oc := cfg.Auth.OIDC
	c, err := r.Cookie(oidcStateCookie)
	if err != nil {
		return Actor{}, errors.New("missing OIDC login state")
	}
	raw, ok := m.verifyStateCookie(c.Value)
	if !ok {
		return Actor{}, errors.New("invalid OIDC state signature")
	}
	var st oidcStatePayload
	if err := json.Unmarshal(raw, &st); err != nil || time.Now().Unix() > st.ExpiresAt {
		return Actor{}, errors.New("OIDC login session expired")
	}
	if r.URL.Query().Get("state") != st.State {
		return Actor{}, errors.New("OIDC state mismatch")
	}

	prov, client, err := m.getProvider(r.Context(), oc)
	if err != nil {
		return Actor{}, err
	}
	secret, _ := config.InterpolateString(oc.ClientSecret, secrets, nil)
	oauthCfg := oauth2.Config{
		ClientID:     oc.ClientID,
		ClientSecret: secret,
		Endpoint:     prov.Endpoint(),
		RedirectURL:  resolveRedirectURL(r, oc.RedirectURL),
		Scopes:       []string{oidc.ScopeOpenID, "profile", "groups"},
	}

	pCtx := oidc.ClientContext(r.Context(), client)
	tok, err := oauthCfg.Exchange(pCtx, r.URL.Query().Get("code"), oauth2.VerifierOption(st.Verifier))
	if err != nil {
		return Actor{}, fmt.Errorf("OIDC token exchange failed: %w", err)
	}
	rawID, ok := tok.Extra("id_token").(string)
	if !ok || rawID == "" {
		return Actor{}, errors.New("OIDC response missing id_token")
	}
	verifier := prov.Verifier(&oidc.Config{ClientID: oc.ClientID})
	idToken, err := verifier.Verify(pCtx, rawID)
	if err != nil {
		return Actor{}, fmt.Errorf("OIDC token verification failed: %w", err)
	}
	if idToken.Nonce != st.Nonce {
		return Actor{}, errors.New("OIDC nonce mismatch")
	}

	var claims map[string]any
	if err := idToken.Claims(&claims); err != nil {
		return Actor{}, err
	}
	return mapOIDCClaimsToActor(claims, oc)
}

func mapOIDCClaimsToActor(claims map[string]any, oc *config.OIDCConfig) (Actor, error) {
	sub, _ := claims["sub"].(string)
	if sub == "" {
		return Actor{}, errors.New("OIDC token missing subject")
	}
	dn, _ := claims["preferred_username"].(string)
	if dn == "" {
		dn, _ = claims["name"].(string)
	}
	if dn == "" {
		dn = sub
	}

	grpClaim := oc.GroupsClaim
	if grpClaim == "" {
		grpClaim = "groups"
	}
	var groups []string
	if rawG, ok := claims[grpClaim].([]any); ok {
		for _, g := range rawG {
			if s, ok := g.(string); ok && s != "" {
				groups = append(groups, s)
			}
		}
	}

	role := ""
	for _, g := range groups {
		if containsStr(oc.AdminGroups, g) {
			role = RoleAdmin
			break
		}
	}
	if role == "" {
		for _, g := range groups {
			if containsStr(oc.EditorGroups, g) {
				role = RoleEditor
				break
			}
		}
	}
	if role == "" && len(oc.AllowedGroups) > 0 {
		for _, g := range groups {
			if containsStr(oc.AllowedGroups, g) {
				role = RoleViewer
				break
			}
		}
	}
	// Fail closed when allowlists are configured and none match (prevents open-door OIDC).
	if role == "" {
		if len(oc.AllowedGroups) > 0 || len(oc.AdminGroups) > 0 || len(oc.EditorGroups) > 0 {
			return Actor{}, errors.New("account is not in an allowed OIDC group")
		}
		role = RoleViewer
	}

	return Actor{
		Subject:       "oidc:" + sub,
		DisplayName:   dn,
		Role:          role,
		Groups:        groups,
		Authenticated: true,
		AuthSource:    "oidc",
	}, nil
}

func containsStr(list []string, target string) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

func resolveRedirectURL(r *http.Request, configured string) string {
	if configured != "" {
		return configured
	}
	scheme := "http"
	if isHTTPSRequest(r) {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s/api/auth/oidc/callback", scheme, r.Host)
}

func httpClientWithCA(caPath string) (*http.Client, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if strings.TrimSpace(caPath) != "" {
		pemBytes, err := os.ReadFile(caPath)
		if err != nil {
			return nil, fmt.Errorf("read OIDC CA bundle: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		pool.AppendCertsFromPEM(pemBytes)
		tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{Timeout: 10 * time.Second, Transport: tr}, nil
}

func randB64(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
