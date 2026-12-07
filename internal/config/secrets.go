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

	ErrAdminSecretRefRequired = errors.New("admin access required to configure or modify widgets that reference secrets or environment variables")
)

// IsValidSecretRef reports whether s is strictly a ${secret:<key>} or ${ENV_VAR} placeholder.
func IsValidSecretRef(s string) bool {
	return exactSecretRefRe.MatchString(strings.TrimSpace(s))
}

// ContainsSecretOrEnvRef reports whether s contains any ${secret:...} or ${ENV_VAR} placeholder.
func ContainsSecretOrEnvRef(s string) bool {
	if s == "" {
		return false
	}
	return secretPlaceholderRe.MatchString(s) || envPlaceholderRe.MatchString(s)
}

func valueHasSecretOrEnvRef(v any) bool {
	switch tv := v.(type) {
	case string:
		return ContainsSecretOrEnvRef(tv)
	case []any:
		for _, el := range tv {
			if valueHasSecretOrEnvRef(el) {
				return true
			}
		}
	case []string:
		for _, el := range tv {
			if ContainsSecretOrEnvRef(el) {
				return true
			}
		}
	case map[string]any:
		for mk, mv := range tv {
			if ContainsSecretOrEnvRef(mk) || valueHasSecretOrEnvRef(mv) {
				return true
			}
		}
	case map[string]string:
		for mk, mv := range tv {
			if ContainsSecretOrEnvRef(mk) || ContainsSecretOrEnvRef(mv) {
				return true
			}
		}
	}
	return false
}

// WidgetHasSecretOrEnvRef reports whether a widget (or any nested tab) contains ${secret:...} or ${ENV_VAR}.
func WidgetHasSecretOrEnvRef(w *WidgetConfig) bool {
	if w == nil {
		return false
	}
	for _, s := range []string{w.URL, w.Socket, w.APIKey, w.Username, w.Password, w.Token, w.Body, w.Method, w.Source} {
		if ContainsSecretOrEnvRef(s) {
			return true
		}
	}
	for k, v := range w.Headers {
		if ContainsSecretOrEnvRef(k) || ContainsSecretOrEnvRef(v) {
			return true
		}
	}
	if valueHasSecretOrEnvRef(w.Options) {
		return true
	}
	for i := range w.Tabs {
		if WidgetHasSecretOrEnvRef(&w.Tabs[i].Widget) {
			return true
		}
	}
	return false
}

// WidgetUsesServerSecret reports whether a stored widget carries server-side credentials or secret/env placeholders.
func WidgetUsesServerSecret(w *WidgetConfig) bool {
	if w == nil {
		return false
	}
	if WidgetHasSecretOrEnvRef(w) {
		return true
	}
	if strings.TrimSpace(w.APIKey) != "" || strings.TrimSpace(w.Password) != "" || strings.TrimSpace(w.Token) != "" || len(w.Headers) > 0 {
		return true
	}
	for ok, ov := range w.Options {
		low := strings.ToLower(ok)
		if (strings.Contains(low, "secret") || strings.Contains(low, "token") || strings.Contains(low, "password") || strings.Contains(low, "apikey") || strings.Contains(low, "api_key")) && fmt.Sprint(ov) != "" {
			return true
		}
	}
	for i := range w.Tabs {
		if WidgetUsesServerSecret(&w.Tabs[i].Widget) {
			return true
		}
	}
	return false
}

func stringMapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		if bv, ok := b[k]; !ok || bv != av {
			return false
		}
	}
	return true
}

func isSecretOrTargetOptionKey(k string) bool {
	low := strings.ToLower(strings.TrimSpace(k))
	for _, tok := range []string{"secret", "token", "password", "apikey", "api_key", "auth", "header", "url", "endpoint", "host", "target", "socket", "webhook", "body"} {
		if strings.Contains(low, tok) {
			return true
		}
	}
	return false
}

func widgetMatchesForNonAdmin(existing, incoming *WidgetConfig, fromRedactedLayout bool) bool {
	if existing == nil || incoming == nil {
		return existing == nil && incoming == nil
	}
	if !strings.EqualFold(strings.TrimSpace(existing.Type), strings.TrimSpace(incoming.Type)) {
		return false
	}
	if strings.TrimSpace(existing.URL) != strings.TrimSpace(incoming.URL) {
		return false
	}
	if strings.TrimSpace(existing.Socket) != strings.TrimSpace(incoming.Socket) {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(existing.Method), strings.TrimSpace(incoming.Method)) {
		return false
	}
	if existing.Body != incoming.Body {
		return false
	}
	checkCred := func(exVal, inVal string) bool {
		exT, inT := strings.TrimSpace(exVal), strings.TrimSpace(inVal)
		if fromRedactedLayout && inT == "" {
			return true
		}
		return exT == inT
	}
	if !checkCred(existing.APIKey, incoming.APIKey) ||
		!checkCred(existing.Username, incoming.Username) ||
		!checkCred(existing.Password, incoming.Password) ||
		!checkCred(existing.Token, incoming.Token) {
		return false
	}
	if fromRedactedLayout {
		if len(incoming.Headers) > 0 && !stringMapsEqual(existing.Headers, incoming.Headers) {
			return false
		}
	} else {
		if !stringMapsEqual(existing.Headers, incoming.Headers) {
			return false
		}
	}
	for ok, ov := range incoming.Options {
		if valueHasSecretOrEnvRef(ov) || isSecretOrTargetOptionKey(ok) {
			exVal, exists := existing.Options[ok]
			if !exists || fmt.Sprintf("%v", exVal) != fmt.Sprintf("%v", ov) {
				return false
			}
		}
	}
	if !fromRedactedLayout {
		for ok, exVal := range existing.Options {
			if valueHasSecretOrEnvRef(exVal) || isSecretOrTargetOptionKey(ok) {
				inVal, exists := incoming.Options[ok]
				if !exists || fmt.Sprintf("%v", exVal) != fmt.Sprintf("%v", inVal) {
					return false
				}
			}
		}
	}
	if len(existing.Tabs) != len(incoming.Tabs) {
		return false
	}
	for i := range existing.Tabs {
		if !widgetMatchesForNonAdmin(&existing.Tabs[i].Widget, &incoming.Tabs[i].Widget, fromRedactedLayout) {
			return false
		}
	}
	return true
}

// ValidateNonAdminBoardWidgetChanges ensures a non-admin editor cannot introduce ${secret:...}/${ENV}
// references or redirect/alter an existing secret-bearing widget to exfiltrate credentials.
func ValidateNonAdminBoardWidgetChanges(existingBoard *BoardSpec, newItems []ItemConfig, newGroups []GroupConfig, fromRedactedLayout bool) error {
	byID := map[string]*ItemConfig{}
	byName := map[string]*ItemConfig{}
	if existingBoard != nil {
		for i := range existingBoard.Items {
			it := &existingBoard.Items[i]
			if it.ID != "" {
				byID[it.ID] = it
			}
			if it.Name != "" {
				byName[it.Name] = it
			}
		}
		for gi := range existingBoard.Groups {
			for i := range existingBoard.Groups[gi].Items {
				it := &existingBoard.Groups[gi].Items[i]
				if it.ID != "" {
					byID[it.ID] = it
				}
				if it.Name != "" {
					byName[it.Name] = it
				}
			}
		}
	}

	checkItem := func(in ItemConfig) error {
		exByID := byID[in.ID]
		exByName := byName[in.Name]
		ex := exByID
		if ex == nil {
			ex = exByName
		}

		if ContainsSecretOrEnvRef(in.Href) && (ex == nil || ex.Href != in.Href) {
			return ErrAdminSecretRefRequired
		}
		if ContainsSecretOrEnvRef(in.Ping) && (ex == nil || ex.Ping != in.Ping) {
			return ErrAdminSecretRefRequired
		}
		if in.Widget == nil {
			return nil
		}

		if fromRedactedLayout {
			var secretOwner *WidgetConfig
			if exByID != nil && WidgetUsesServerSecret(exByID.Widget) {
				secretOwner = exByID.Widget
			} else if exByName != nil && WidgetUsesServerSecret(exByName.Widget) {
				secretOwner = exByName.Widget
			}
			if secretOwner != nil {
				if !widgetMatchesForNonAdmin(secretOwner, in.Widget, true) {
					return ErrAdminSecretRefRequired
				}
				return nil
			}
			if WidgetHasSecretOrEnvRef(in.Widget) {
				return ErrAdminSecretRefRequired
			}
			return nil
		}

		// YAML subtree save: any secret/env placeholder on an incoming widget must match an existing widget identically.
		if WidgetHasSecretOrEnvRef(in.Widget) {
			if ex == nil || ex.Widget == nil || !widgetMatchesForNonAdmin(ex.Widget, in.Widget, false) {
				return ErrAdminSecretRefRequired
			}
		}
		return nil
	}

	for _, it := range newItems {
		if err := checkItem(it); err != nil {
			return err
		}
	}
	for _, g := range newGroups {
		for _, it := range g.Items {
			if err := checkItem(it); err != nil {
				return err
			}
		}
	}
	return nil
}

// Secrets holds gitignored credentials stored in secrets.yaml (0600).
type Secrets struct {
	SessionKey   string            `yaml:"session_key,omitempty"`
	PasswordHash string            `yaml:"password_hash,omitempty"`
	Keys         map[string]string `yaml:"keys,omitempty"`
	// NoSecrets blocks ${secret:...} resolution in untrusted contexts (e.g. non-admin previews, discovered labels).
	NoSecrets bool `yaml:"-"`
	// NoEnv blocks process environment ${ENV_VAR} lookup in untrusted contexts.
	NoEnv bool `yaml:"-"`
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
// Returns resolved text and a list of missing or blocked variable/secret names.
func InterpolateString(in string, s *Secrets, lookupEnv func(string) (string, bool)) (string, []string) {
	if in == "" {
		return "", nil
	}
	envLookup := lookupEnv
	if envLookup == nil {
		envLookup = os.LookupEnv
	}
	var missing []string
	out := secretPlaceholderRe.ReplaceAllStringFunc(in, func(m string) string {
		sub := secretPlaceholderRe.FindStringSubmatch(m)
		key := sub[1]
		if s != nil && s.NoSecrets {
			missing = append(missing, "secret:"+key+"(blocked)")
			return ""
		}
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
		if s != nil && s.NoEnv && lookupEnv == nil {
			missing = append(missing, "env:"+key+"(blocked)")
			return ""
		}
		if v, ok := envLookup(key); ok && v != "" {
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
	if len(src.Discovery.Kubernetes) > 0 {
		kc := make([]KubernetesSourceConfig, len(src.Discovery.Kubernetes))
		for i, k := range src.Discovery.Kubernetes {
			k.Token = ""
			kc[i] = k
		}
		cp.Discovery.Kubernetes = kc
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
