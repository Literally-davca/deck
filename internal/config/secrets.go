package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"
)

var (
	envPlaceholderRe    = regexp.MustCompile(`\$\{([A-Z0-9_]+)\}`)
	secretPlaceholderRe = regexp.MustCompile(`\$\{secret:([A-Za-z0-9_.-]+)\}`)
	exactSecretRefRe    = regexp.MustCompile(`^\$\{(secret:[A-Za-z0-9_.-]+|[A-Z0-9_]+)\}$`)
)

// IsValidSecretRef reports whether s is strictly a ${secret:<key>} or ${ENV_VAR} placeholder.
func IsValidSecretRef(s string) bool {
	return exactSecretRefRe.MatchString(strings.TrimSpace(s))
}

// Secrets holds gitignored credentials stored in secrets.yaml (0600).
type Secrets struct {
	SessionKey   string            `yaml:"session_key,omitempty"`
	PasswordHash string            `yaml:"password_hash,omitempty"`
	Keys         map[string]string `yaml:"keys,omitempty"`
}

// SecretsPath returns the path to secrets.yaml inside dataDir.
func SecretsPath(dataDir string) string {
	return filepath.Join(dataDir, "secrets.yaml")
}

// LoadSecrets reads secrets.yaml; missing file returns an initialized empty Secrets.
func LoadSecrets(dataDir string) (*Secrets, error) {
	p := SecretsPath(dataDir)
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return &Secrets{Keys: map[string]string{}}, nil
	}
	if err != nil {
		return nil, err
	}
	var s Secrets
	if err := yaml.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("parse secrets.yaml: %w", err)
	}
	if s.Keys == nil {
		s.Keys = map[string]string{}
	}
	return &s, nil
}

// SaveSecrets atomically writes secrets.yaml with strict 0600 permissions.
func SaveSecrets(dataDir string, s *Secrets) error {
	if s == nil {
		s = &Secrets{}
	}
	if s.Keys == nil {
		s.Keys = map[string]string{}
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return err
	}
	b, err := yaml.Marshal(s)
	if err != nil {
		return err
	}
	header := "# Deck secrets (0600) - do not commit to Git.\n"
	return atomicWriteFile(SecretsPath(dataDir), append([]byte(header), b...), 0o600)
}

// EnsureSessionKey creates and persists a 32-byte random hex key if missing.
func EnsureSessionKey(dataDir string) (string, error) {
	s, err := LoadSecrets(dataDir)
	if err != nil {
		return "", err
	}
	if len(s.SessionKey) >= 64 {
		return s.SessionKey, nil
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	s.SessionKey = hex.EncodeToString(buf)
	if err := SaveSecrets(dataDir, s); err != nil {
		return "", err
	}
	return s.SessionKey, nil
}

// SetSecretKey writes or updates a single named secret in secrets.yaml.
func SetSecretKey(dataDir, name, value string) error {
	s, err := LoadSecrets(dataDir)
	if err != nil {
		return err
	}
	s.Keys[name] = value
	return SaveSecrets(dataDir, s)
}

// ListSecretKeys returns sorted secret key names stored in secrets.yaml (never secret values).
func ListSecretKeys(dataDir string) ([]string, error) {
	s, err := LoadSecrets(dataDir)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(s.Keys))
	for k := range s.Keys {
		keys = append(keys, k)
	}
	// deterministic alphabetical sort without adding extra imports
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys, nil
}

// InterpolateString resolves ${ENV_VAR} and ${secret:name} in memory without modifying disk YAML.
// Returns resolved text and a list of missing variable/secret names.
func InterpolateString(in string, s *Secrets, lookupEnv func(string) (string, bool)) (string, []string) {
	if in == "" {
		return "", nil
	}
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	var missing []string
	out := secretPlaceholderRe.ReplaceAllStringFunc(in, func(m string) string {
		sub := secretPlaceholderRe.FindStringSubmatch(m)
		key := sub[1]
		if s != nil {
			if v, ok := s.Keys[key]; ok && v != "" {
				return v
			}
		}
		missing = append(missing, "secret:"+key)
		return ""
	})
	out = envPlaceholderRe.ReplaceAllStringFunc(out, func(m string) string {
		sub := envPlaceholderRe.FindStringSubmatch(m)
		key := sub[1]
		if v, ok := lookupEnv(key); ok && v != "" {
			return v
		}
		missing = append(missing, "env:"+key)
		return ""
	})
	return out, missing
}

// CleanConfigForClient returns a deep-sanitized copy of DeckConfig safe to send to browsers.
// All API keys, passwords, tokens, OIDC client secrets, kiosk tokens, and custom headers are stripped.
func CleanConfigForClient(src *DeckConfig) *DeckConfig {
	if src == nil {
		return nil
	}
	cp := *src
	cp.Auth.Groups = cloneStringSliceMap(src.Auth.Groups)
	if src.Auth.OIDC != nil {
		oc := *src.Auth.OIDC
		oc.ClientSecret = ""
		cp.Auth.OIDC = &oc
	}
	if src.Discovery.Moorage != nil {
		mc := *src.Discovery.Moorage
		mc.Token = ""
		cp.Discovery.Moorage = &mc
	}
	if src.Integrations.HomeAssistant != nil {
		hc := *src.Integrations.HomeAssistant
		hc.Token = ""
		cp.Integrations.HomeAssistant = &hc
	}
	cp.Items = cleanItems(src.Items)
	cp.Groups = cleanGroups(src.Groups)
	if len(src.Boards) > 0 {
		cp.Boards = make(map[string]*BoardSpec, len(src.Boards))
		for k, b := range src.Boards {
			if b == nil {
				continue
			}
			bc := *b
			bc.KioskToken = ""
			bc.Items = cleanItems(b.Items)
			bc.Groups = cleanGroups(b.Groups)
			cp.Boards[k] = &bc
		}
	}
	return &cp
}

func cleanGroups(in []GroupConfig) []GroupConfig {
	if len(in) == 0 {
		return nil
	}
	out := make([]GroupConfig, len(in))
	for i, g := range in {
		gc := g
		gc.Items = cleanItems(g.Items)
		out[i] = gc
	}
	return out
}

func cleanItems(in []ItemConfig) []ItemConfig {
	if len(in) == 0 {
		return nil
	}
	out := make([]ItemConfig, len(in))
	for j, it := range in {
		ic := it
		if it.Widget != nil {
			wc := cleanWidget(*it.Widget)
			ic.Widget = &wc
		}
		out[j] = ic
	}
	return out
}

func cleanWidget(w WidgetConfig) WidgetConfig {
	wc := w
	wc.HasSecrets = wc.APIKey != "" || wc.Password != "" || wc.Token != "" || len(wc.Headers) > 0
	wc.APIKey = ""
	wc.Username = ""
	wc.Password = ""
	wc.Token = ""
	wc.Headers = nil
	if len(wc.Options) > 0 {
		cleanOpts := make(map[string]any, len(wc.Options))
		for ok, ov := range wc.Options {
			low := strings.ToLower(ok)
			if strings.Contains(low, "secret") || strings.Contains(low, "token") || strings.Contains(low, "password") || strings.Contains(low, "apikey") {
				wc.HasSecrets = true
				continue
			}
			cleanOpts[ok] = ov
		}
		wc.Options = cleanOpts
	}
	if len(w.Tabs) > 0 {
		wc.Tabs = make([]TabWidgetConfig, len(w.Tabs))
		for ti, tb := range w.Tabs {
			wc.Tabs[ti] = TabWidgetConfig{
				Label:  tb.Label,
				Widget: cleanWidget(tb.Widget),
			}
		}
	}
	return wc
}

func cloneStringSliceMap(m map[string][]string) map[string][]string {
	if m == nil {
		return nil
	}
	out := make(map[string][]string, len(m))
	for k, v := range m {
		out[k] = append([]string(nil), v...)
	}
	return out
}
