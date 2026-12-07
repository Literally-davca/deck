package config

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

var (
	validSlugRe      = regexp.MustCompile(`^[a-z0-9-]+$`)
	hrefVarRe        = regexp.MustCompile(`\$\{[A-Za-z0-9_.:-]+\}`)
	validThemeKeyRe  = regexp.MustCompile(`^--[a-z0-9-]{1,48}$`)
	unsafeCSSValueRe = regexp.MustCompile(`(?i)[;{}<>\\"'` + "`" + `]|url\s*\(|expression\s*\(|@import|javascript:|vbscript:`)
)

func isSafeThemeValue(v string) bool {
	trimmed := strings.TrimSpace(v)
	if trimmed == "" || len(trimmed) > 120 {
		return false
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return !unsafeCSSValueRe.MatchString(trimmed)
}

// DeckConfig is the canonical schema for deck.yaml (with backwards-compatible single-board groups).
type DeckConfig struct {
	Version      int                   `yaml:"version,omitempty" json:"version"`
	Title        string                `yaml:"title,omitempty" json:"title"`
	DefaultBoard string                `yaml:"default_board,omitempty" json:"default_board,omitempty"`
	Theme        ThemeConfig           `yaml:"theme,omitempty" json:"theme"`
	Auth         AuthConfig            `yaml:"auth,omitempty" json:"auth"`
	Discovery    DiscoveryConfig       `yaml:"discovery,omitempty" json:"discovery"`
	Integrations IntegrationsConfig    `yaml:"integrations,omitempty" json:"integrations,omitempty"`
	PinnedLinks  []PinnedLinkConfig    `yaml:"pinned_links,omitempty" json:"pinned_links,omitempty"`
	Kiosk        bool                  `yaml:"kiosk,omitempty" json:"kiosk,omitempty"`
	KioskToken   string                `yaml:"kiosk_token,omitempty" json:"-"`
	Access       BoardAccess           `yaml:"access,omitempty" json:"access,omitempty"`
	Cols         int                   `yaml:"cols,omitempty" json:"cols,omitempty"`
	MaxWidth     string                `yaml:"max_width,omitempty" json:"max_width,omitempty"`
	RowHeightPx  int                   `yaml:"row_height_px,omitempty" json:"row_height_px,omitempty"`
	Rows         int                   `yaml:"rows,omitempty" json:"rows,omitempty"`
	Items        []ItemConfig          `yaml:"items,omitempty" json:"items,omitempty"`
	Groups       []GroupConfig         `yaml:"groups,omitempty" json:"groups,omitempty"`
	Boards       map[string]*BoardSpec `yaml:"boards,omitempty" json:"boards,omitempty"`
	BoardOrder   []string              `yaml:"-" json:"board_order,omitempty"`
}

// IntegrationsConfig configures optional external integrations such as Home Assistant.
type IntegrationsConfig struct {
	HomeAssistant *HomeAssistantConfig `yaml:"home_assistant,omitempty" json:"home_assistant,omitempty"`
}

// HomeAssistantConfig configures a single server-side Home Assistant instance connection.
type HomeAssistantConfig struct {
	URL          string `yaml:"url,omitempty" json:"url,omitempty"`
	Token        string `yaml:"token,omitempty" json:"-"`
	CABundlePath string `yaml:"ca_bundle,omitempty" json:"ca_bundle,omitempty"`
}

// PinnedLinkConfig represents a globally shared pinned quick-link bar item in deck.yaml.
type PinnedLinkConfig struct {
	ID    string `yaml:"id,omitempty" json:"id"`
	Title string `yaml:"title" json:"title"`
	Href  string `yaml:"href" json:"href"`
	Icon  string `yaml:"icon,omitempty" json:"icon,omitempty"`
}

// ThemeConfig controls built-in presets, color mode, and CSS token overrides.
type ThemeConfig struct {
	Preset   string            `yaml:"preset,omitempty" json:"preset"`       // calm | dense | backdrop
	Mode     string            `yaml:"mode,omitempty" json:"mode"`           // dark | light | system
	Pack     string            `yaml:"pack,omitempty" json:"pack,omitempty"` // built-in theme gallery pack
	Accent   string            `yaml:"accent,omitempty" json:"accent,omitempty"`
	Radius   string            `yaml:"radius,omitempty" json:"radius,omitempty"`
	Backdrop string            `yaml:"backdrop,omitempty" json:"backdrop,omitempty"`
	LowPower bool              `yaml:"low_power,omitempty" json:"low_power,omitempty"`
	MaxWidth string            `yaml:"max_width,omitempty" json:"max_width,omitempty"` // 1280px | 1440px | full
	Tokens   map[string]string `yaml:"tokens,omitempty" json:"tokens,omitempty"`
}

// AuthConfig configures exposure, forward-auth, OIDC, and opt-in local SQLite accounts.
type AuthConfig struct {
	Mode                    string              `yaml:"mode,omitempty" json:"mode"` // none | edit-only | required
	RequireForView          bool                `yaml:"require_for_view,omitempty" json:"require_for_view"`
	TrustedProxies          []string            `yaml:"trusted_proxies,omitempty" json:"trusted_proxies,omitempty"`
	ForwardAuthUserHeader   string              `yaml:"forward_auth_user_header,omitempty" json:"forward_auth_user_header,omitempty"`
	ForwardAuthGroupsHeader string              `yaml:"forward_auth_groups_header,omitempty" json:"forward_auth_groups_header,omitempty"`
	LocalUsersEnabled       bool                `yaml:"local_users_enabled,omitempty" json:"local_users_enabled,omitempty"`
	PasskeysEnabled         bool                `yaml:"passkeys_enabled,omitempty" json:"passkeys_enabled,omitempty"`
	AuditMode               string              `yaml:"audit_mode,omitempty" json:"audit_mode,omitempty"` // jsonl | sqlite | off
	Groups                  map[string][]string `yaml:"groups,omitempty" json:"groups,omitempty"`
	OIDC                    *OIDCConfig         `yaml:"oidc,omitempty" json:"oidc,omitempty"`
}

// OIDCConfig configures OIDC PKCE login with zero-DB JIT group mapping.
type OIDCConfig struct {
	Enabled       bool     `yaml:"enabled,omitempty" json:"enabled"`
	Issuer        string   `yaml:"issuer,omitempty" json:"issuer"`
	ClientID      string   `yaml:"client_id,omitempty" json:"client_id"`
	ClientSecret  string   `yaml:"client_secret,omitempty" json:"-"`
	RedirectURL   string   `yaml:"redirect_url,omitempty" json:"redirect_url,omitempty"`
	DisplayName   string   `yaml:"display_name,omitempty" json:"display_name,omitempty"`
	GroupsClaim   string   `yaml:"groups_claim,omitempty" json:"groups_claim,omitempty"`
	AllowedGroups []string `yaml:"allowed_groups,omitempty" json:"allowed_groups,omitempty"`
	AdminGroups   []string `yaml:"admin_groups,omitempty" json:"admin_groups,omitempty"`
	EditorGroups  []string `yaml:"editor_groups,omitempty" json:"editor_groups,omitempty"`
	CABundlePath  string   `yaml:"ca_bundle,omitempty" json:"ca_bundle,omitempty"`
	AutoRedirect  bool     `yaml:"auto_redirect,omitempty" json:"auto_redirect,omitempty"`
	HideLocal     bool     `yaml:"hide_local,omitempty" json:"hide_local,omitempty"`
}

// DiscoveryConfig configures read-only Docker/Podman, Kubernetes, and Moorage integrations.
type DiscoveryConfig struct {
	Docker     []DockerSourceConfig     `yaml:"docker,omitempty" json:"docker,omitempty"`
	Kubernetes []KubernetesSourceConfig `yaml:"kubernetes,omitempty" json:"kubernetes,omitempty"`
	Moorage    *MoorageSourceConfig     `yaml:"moorage,omitempty" json:"moorage,omitempty"`
}

// KubernetesSourceConfig configures read-only Ingress, Traefik IngressRoute, and Gateway HTTPRoute discovery.
type KubernetesSourceConfig struct {
	Name           string   `yaml:"name,omitempty" json:"name"`
	Kubeconfig     string   `yaml:"kubeconfig,omitempty" json:"kubeconfig,omitempty"`
	APIServer      string   `yaml:"api_server,omitempty" json:"api_server,omitempty"`
	Token          string   `yaml:"token,omitempty" json:"-"`
	CABundle       string   `yaml:"ca_bundle,omitempty" json:"ca_bundle,omitempty"`
	Namespaces     []string `yaml:"namespaces,omitempty" json:"namespaces,omitempty"`
	InsecureTLS    bool     `yaml:"insecure_tls,omitempty" json:"insecure_tls,omitempty"`
	IncludeIngress *bool    `yaml:"include_ingress,omitempty" json:"include_ingress,omitempty"`
	IncludeTraefik *bool    `yaml:"include_traefik,omitempty" json:"include_traefik,omitempty"`
	IncludeGateway *bool    `yaml:"include_gateway,omitempty" json:"include_gateway,omitempty"`
}

// DockerSourceConfig describes a read-only Docker/Podman socket or proxy target.
type DockerSourceConfig struct {
	Name              string   `yaml:"name,omitempty" json:"name"`
	Socket            string   `yaml:"socket,omitempty" json:"socket,omitempty"`
	Host              string   `yaml:"host,omitempty" json:"host,omitempty"`
	TLSCA             string   `yaml:"tls_ca,omitempty" json:"tls_ca,omitempty"`
	TLSCert           string   `yaml:"tls_cert,omitempty" json:"tls_cert,omitempty"`
	TLSKey            string   `yaml:"tls_key,omitempty" json:"tls_key,omitempty"`
	ShowStopped       bool     `yaml:"show_stopped,omitempty" json:"show_stopped,omitempty"`
	IncludeStats      bool     `yaml:"include_stats,omitempty" json:"include_stats,omitempty"`
	AllowWidgetLabels bool     `yaml:"allow_widget_labels,omitempty" json:"allow_widget_labels,omitempty"`
	Namespaces        []string `yaml:"namespaces,omitempty" json:"namespaces,omitempty"` // deck, homepage, glance, traefik
}

// MoorageSourceConfig configures Moorage HTTP or read-only Unix socket summary polling.
type MoorageSourceConfig struct {
	URL        string `yaml:"url,omitempty" json:"url,omitempty"`
	SocketPath string `yaml:"socket,omitempty" json:"socket,omitempty"`
	Token      string `yaml:"token,omitempty" json:"-"`
}

// BoardSpec defines one named board when multi-board mode is active.
type BoardSpec struct {
	Slug        string        `yaml:"-" json:"slug"`
	Title       string        `yaml:"title,omitempty" json:"title"`
	Kiosk       bool          `yaml:"kiosk,omitempty" json:"kiosk,omitempty"`
	KioskToken  string        `yaml:"kiosk_token,omitempty" json:"-"`
	Cols        int           `yaml:"cols,omitempty" json:"cols,omitempty"`
	MaxWidth    string        `yaml:"max_width,omitempty" json:"max_width,omitempty"`
	RowHeightPx int           `yaml:"row_height_px,omitempty" json:"row_height_px,omitempty"`
	Rows        int           `yaml:"rows,omitempty" json:"rows,omitempty"`
	Access      BoardAccess   `yaml:"access,omitempty" json:"access"`
	Items       []ItemConfig  `yaml:"items,omitempty" json:"items,omitempty"`
	Groups      []GroupConfig `yaml:"groups,omitempty" json:"groups"`
	SourceFile  string        `yaml:"-" json:"source_file,omitempty"`
}

// BoardAccess controls per-board view and edit permissions.
type BoardAccess struct {
	View []string `yaml:"view,omitempty" json:"view,omitempty"` // ["public"] | ["authenticated"] | ["role:viewer", "group:family", "user:alice"]
	Edit []string `yaml:"edit,omitempty" json:"edit,omitempty"` // defaults to ["role:admin"]
}

// GroupConfig represents a visual section of tiles and widgets on the 12-col board grid.
type GroupConfig struct {
	ID        string       `yaml:"id,omitempty" json:"id"`
	Name      string       `yaml:"name" json:"name"`
	Collapsed bool         `yaml:"collapsed,omitempty" json:"collapsed,omitempty"`
	W         int          `yaml:"w,omitempty" json:"w,omitempty"`
	H         int          `yaml:"h,omitempty" json:"h,omitempty"`
	Cols      int          `yaml:"cols,omitempty" json:"cols,omitempty"`
	Items     []ItemConfig `yaml:"items,omitempty" json:"items"`
}

// ItemConfig is either a service tile, bookmark, or widget card inside a group or standalone on a board.
type ItemConfig struct {
	ID           string        `yaml:"id,omitempty" json:"id"`
	Name         string        `yaml:"name" json:"name"`
	Href         string        `yaml:"href,omitempty" json:"href,omitempty"`
	Icon         string        `yaml:"icon,omitempty" json:"icon,omitempty"`
	IconColor    string        `yaml:"icon_color,omitempty" json:"icon_color,omitempty"`
	Style        string        `yaml:"style,omitempty" json:"style,omitempty"` // card | button
	Color        string        `yaml:"color,omitempty" json:"color,omitempty"`
	Description  string        `yaml:"description,omitempty" json:"description,omitempty"`
	Container    string        `yaml:"container,omitempty" json:"container,omitempty"`
	Ping         string        `yaml:"ping,omitempty" json:"ping,omitempty"`
	HideOnMobile bool          `yaml:"hide_on_mobile,omitempty" json:"hide_on_mobile,omitempty"`
	W            int           `yaml:"w,omitempty" json:"w,omitempty"`
	H            int           `yaml:"h,omitempty" json:"h,omitempty"`
	Fit          bool          `yaml:"fit,omitempty" json:"fit,omitempty"` // height follows the content
	MinW         int           `yaml:"min_w,omitempty" json:"min_w,omitempty"`
	MaxW         int           `yaml:"max_w,omitempty" json:"max_w,omitempty"`
	MinH         int           `yaml:"min_h,omitempty" json:"min_h,omitempty"`
	MaxH         int           `yaml:"max_h,omitempty" json:"max_h,omitempty"`
	X            *int          `yaml:"x,omitempty" json:"x,omitempty"`
	Y            *int          `yaml:"y,omitempty" json:"y,omitempty"`
	SourceFile   string        `yaml:"-" json:"source_file,omitempty"`
	CopyFrom     string        `yaml:"-" json:"copy_from,omitempty"` // unsaved duplicate: id of the tile it came from
	Discovered   bool          `yaml:"-" json:"discovered,omitempty"`
	Widget       *WidgetConfig `yaml:"widget,omitempty" json:"widget,omitempty"`
}

// TabWidgetConfig represents one sub-widget tab inside a stacked `type: tabs` card.
type TabWidgetConfig struct {
	ID     string       `yaml:"id,omitempty" json:"id,omitempty"` // keeps personal notes with the tab
	Label  string       `yaml:"label" json:"label"`
	Widget WidgetConfig `yaml:"widget" json:"widget"`
}

// WidgetConfig configures a server-proxied widget attached to a tile or standalone card.
type WidgetConfig struct {
	Type         string            `yaml:"type" json:"type"`
	URL          string            `yaml:"url,omitempty" json:"url,omitempty"`
	Socket       string            `yaml:"socket,omitempty" json:"socket,omitempty"`
	APIKey       string            `yaml:"api_key,omitempty" json:"-"`
	Username     string            `yaml:"username,omitempty" json:"-"`
	Password     string            `yaml:"password,omitempty" json:"-"`
	Token        string            `yaml:"token,omitempty" json:"-"`
	Headers      map[string]string `yaml:"headers,omitempty" json:"-"`
	Method       string            `yaml:"method,omitempty" json:"method,omitempty"`
	Body         string            `yaml:"body,omitempty" json:"body,omitempty"`
	Refresh      string            `yaml:"refresh,omitempty" json:"refresh,omitempty"`
	Cadence      string            `yaml:"cadence,omitempty" json:"cadence,omitempty"` // daily | hourly | <duration>
	Source       string            `yaml:"source,omitempty" json:"source,omitempty"`
	Subreddits   []string          `yaml:"subreddits,omitempty" json:"subreddits,omitempty"`
	AllowNSFW    bool              `yaml:"allow_nsfw,omitempty" json:"allow_nsfw,omitempty"`
	AllowViewers bool              `yaml:"allow_viewers,omitempty" json:"allow_viewers,omitempty"`
	Confirm      bool              `yaml:"confirm,omitempty" json:"confirm,omitempty"`
	ConfirmText  string            `yaml:"confirm_text,omitempty" json:"confirm_text,omitempty"`
	Fields       []WidgetFieldSpec `yaml:"fields,omitempty" json:"fields,omitempty"`
	Tabs         []TabWidgetConfig `yaml:"tabs,omitempty" json:"tabs,omitempty"`
	Options      map[string]any    `yaml:"options,omitempty" json:"options,omitempty"`
	HasSecrets   bool              `yaml:"-" json:"has_secrets,omitempty"`
	HasUsername  bool              `yaml:"-" json:"has_username,omitempty"`
	HasURL       bool              `yaml:"-" json:"has_url,omitempty"`
}

// WidgetFieldSpec maps a JSON/Prometheus field extraction rule in generic widgets.
type WidgetFieldSpec struct {
	Label  string `yaml:"label" json:"label"`
	Path   string `yaml:"path" json:"path"`
	Unit   string `yaml:"unit,omitempty" json:"unit,omitempty"`
	Format string `yaml:"format,omitempty" json:"format,omitempty"` // bytes | percent | number
}

// EffectiveBoards returns ordered boards, synthesizing "main" for single-board deck.yaml configs.
func (c *DeckConfig) EffectiveBoards() []*BoardSpec {
	if len(c.Boards) == 0 {
		viewRules := c.Access.View
		if len(viewRules) == 0 {
			viewRules = c.defaultViewRule()
		}
		editRules := c.Access.Edit
		if len(editRules) == 0 {
			editRules = []string{"role:admin", "role:editor"}
			// Editors can always view what they can edit, so "Admins only" must not grant them edit.
			if len(viewRules) == 1 && viewRules[0] == "role:admin" {
				editRules = []string{"role:admin"}
			}
		}
		return []*BoardSpec{{
			Slug:        "main",
			Title:       fallbackStr(c.Title, "Deck"),
			Kiosk:       c.Kiosk,
			KioskToken:  c.KioskToken,
			Cols:        c.Cols,
			MaxWidth:    c.MaxWidth,
			RowHeightPx: c.RowHeightPx,
			Rows:        c.Rows,
			Access:      BoardAccess{View: viewRules, Edit: editRules},
			Items:       c.Items,
			Groups:      c.Groups,
			SourceFile:  "deck.yaml",
		}}
	}
	order := c.BoardOrder
	if len(order) == 0 {
		for k := range c.Boards {
			order = append(order, k)
		}
	}
	out := make([]*BoardSpec, 0, len(order))
	for _, slug := range order {
		b := c.Boards[slug]
		if b == nil {
			continue
		}
		b.Slug = slug
		if b.Title == "" {
			b.Title = slug
		}
		if len(b.Access.View) == 0 {
			b.Access.View = c.defaultViewRule()
		}
		if len(b.Access.Edit) == 0 {
			b.Access.Edit = []string{"role:admin"}
		}
		out = append(out, b)
	}
	return out
}

func (c *DeckConfig) defaultViewRule() []string {
	if c.Auth.RequireForView || strings.EqualFold(c.Auth.Mode, "required") {
		return []string{"authenticated"}
	}
	return []string{"public"}
}

// Validate checks structural invariants on DeckConfig.
func (c *DeckConfig) Validate() error {
	if c.Version == 0 {
		c.Version = 1
	}
	switch c.Theme.Preset {
	case "", "calm", "dense", "backdrop":
	default:
		return fmt.Errorf("invalid theme.preset %q (want calm, dense, or backdrop)", c.Theme.Preset)
	}
	switch c.Theme.Mode {
	case "", "dark", "light", "system":
	default:
		return fmt.Errorf("invalid theme.mode %q (want dark, light, or system)", c.Theme.Mode)
	}
	if c.Theme.Accent != "" && !isSafeThemeValue(c.Theme.Accent) {
		return fmt.Errorf("invalid theme.accent %q", c.Theme.Accent)
	}
	if c.Theme.Radius != "" && !isSafeThemeValue(c.Theme.Radius) {
		return fmt.Errorf("invalid theme.radius %q", c.Theme.Radius)
	}
	if c.Theme.MaxWidth != "" && !isSafeThemeValue(c.Theme.MaxWidth) {
		return fmt.Errorf("invalid theme.max_width %q", c.Theme.MaxWidth)
	}
	for k, v := range c.Theme.Tokens {
		if !validThemeKeyRe.MatchString(k) {
			return fmt.Errorf("invalid theme token key %q (must match ^--[a-z0-9-]{1,48}$)", k)
		}
		if !isSafeThemeValue(v) {
			return fmt.Errorf("invalid theme token value for %q", k)
		}
	}
	switch c.Auth.Mode {
	case "", "none", "edit-only", "required":
	default:
		return fmt.Errorf("invalid auth.mode %q (want none, edit-only, or required)", c.Auth.Mode)
	}
	seenSlugs := map[string]bool{}
	for slug, b := range c.Boards {
		if !validSlugRe.MatchString(slug) {
			return fmt.Errorf("invalid board slug %q (must match ^[a-z0-9-]+$)", slug)
		}
		if seenSlugs[slug] {
			return fmt.Errorf("duplicate board slug %q", slug)
		}
		seenSlugs[slug] = true
		if err := validateBoardDimensions(b.Cols, b.RowHeightPx, b.Rows); err != nil {
			return fmt.Errorf("board %q: %w", slug, err)
		}
		if err := validateItems(b.Items); err != nil {
			return fmt.Errorf("board %q: %w", slug, err)
		}
		if err := validateGroups(b.Groups); err != nil {
			return fmt.Errorf("board %q: %w", slug, err)
		}
	}
	if err := validateBoardDimensions(c.Cols, c.RowHeightPx, c.Rows); err != nil {
		return err
	}
	if err := validateItems(c.Items); err != nil {
		return err
	}
	if err := validateGroups(c.Groups); err != nil {
		return err
	}
	if c.DefaultBoard != "" && len(c.Boards) > 0 && c.Boards[c.DefaultBoard] == nil {
		return fmt.Errorf("default_board %q does not exist in boards", c.DefaultBoard)
	}
	for _, pl := range c.PinnedLinks {
		if !IsSafeHref(pl.Href) {
			return fmt.Errorf("pinned link %q has unsafe href scheme", pl.Title)
		}
	}
	return nil
}

// IsSafeHref permits empty URLs, relative paths/fragments, http(s), and mailto; blocks javascript:/data:/vbscript:.
func IsSafeHref(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "./") {
		return true
	}
	normalized := hrefVarRe.ReplaceAllString(trimmed, "placeholder")
	u, err := url.Parse(normalized)
	if err != nil {
		return false
	}
	if u.Scheme == "" {
		return !strings.Contains(normalized, ":")
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "mailto":
		return true
	default:
		return false
	}
}

func validateBoardDimensions(cols, rowHeightPx, rows int) error {
	if cols != 0 && (cols < 4 || cols > 24) {
		return fmt.Errorf("cols=%d must be 0 or 4..24", cols)
	}
	if rowHeightPx != 0 && (rowHeightPx < 40 || rowHeightPx > 240) {
		return fmt.Errorf("row_height_px=%d must be 0 or 40..240", rowHeightPx)
	}
	if rows < 0 || rows > 64 {
		return fmt.Errorf("rows=%d must be 0..64", rows)
	}
	return nil
}

func validateItems(items []ItemConfig) error {
	for j := range items {
		it := &items[j]
		if !IsSafeHref(it.Href) {
			return fmt.Errorf("item %q has unsafe href scheme", it.Name)
		}
		if it.W < 0 || it.W > 24 {
			return fmt.Errorf("item %q width w=%d must be 0..24", it.Name, it.W)
		}
		if it.H < 0 || it.H > 12 {
			return fmt.Errorf("item %q height h=%d must be 0..12", it.Name, it.H)
		}
	}
	return nil
}

func validateGroups(groups []GroupConfig) error {
	for i := range groups {
		g := &groups[i]
		if g.W < 0 || g.W > 24 {
			return fmt.Errorf("group %q width w=%d must be 0..24", g.Name, g.W)
		}
		if g.H < 0 || g.H > 12 {
			return fmt.Errorf("group %q height h=%d must be 0..12", g.Name, g.H)
		}
		if g.Cols < 0 || g.Cols > 24 {
			return fmt.Errorf("group %q cols=%d must be 0..24", g.Name, g.Cols)
		}
		if err := validateItems(g.Items); err != nil {
			return err
		}
	}
	return nil
}

func fallbackStr(v, d string) string {
	if strings.TrimSpace(v) == "" {
		return d
	}
	return v
}
