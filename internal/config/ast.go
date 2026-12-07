package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"go.yaml.in/yaml/v4"
)

const (
	MaxIncludeDepth = 20

	// BoardYAMLDocsComment is placed at the top of board YAML files so users can jump straight to the YAML reference.
	BoardYAMLDocsComment = "# Deck Board & Widget YAML Reference: https://github.com/Literally-davca/deck/blob/main/docs/widgets-yaml.md\n"
)

// EnsureBoardYAMLDocHeader prepends BoardYAMLDocsComment unless the YAML already links to docs/widgets-yaml.md.
func EnsureBoardYAMLDocHeader(raw string) string {
	if strings.Contains(raw, "docs/widgets-yaml.md") {
		return raw
	}
	return BoardYAMLDocsComment + raw
}

var (
	ErrUninitialized     = errors.New("deck.yaml does not exist yet")
	ErrRevisionConflict  = errors.New("config changed on disk since edit started")
	ErrReadOnlyConfig    = errors.New("configuration directory or file is read-only")
	ErrUndoAdminRequired = errors.New("admin access required to undo changes made by another user or to global configuration")
	includeLineRe        = regexp.MustCompile(`^([ \t]*(?:-\s+)?)([A-Za-z0-9_.-]+:[ \t]*)?!include:[ \t]*(.+?)[ \t]*$`)
)

// ParseError captures structured YAML line/column errors for the UI banner & YAML Drawer.
type ParseError struct {
	File    string `json:"file"`
	Line    int    `json:"line,omitempty"`
	Column  int    `json:"column,omitempty"`
	Message string `json:"message"`
}

func (e *ParseError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("%s:%d:%d: %s", e.File, e.Line, e.Column, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.File, e.Message)
}

// Snapshot holds an immutable loaded configuration state.
type Snapshot struct {
	Config       *DeckConfig
	Secrets      *Secrets
	RawYAML      string
	BoardFiles   map[string]string // boardSlug -> relative path within DataDir
	WatchedFiles []string
	Revision     string
	ReadOnly     bool
	LastError    *ParseError
}

type undoSaveMeta struct {
	Actor         string
	BoardSlug     string
	AfterRevision string
	EditorAllowed bool
}

// Manager manages deck.yaml, !include: files, AST mutations, and active snapshots.
type Manager struct {
	mu           sync.RWMutex
	writeMu      sync.Mutex
	dataDir      string
	snap         *Snapshot
	prevRawFiles map[string][]byte // single-step undo snapshot
	prevSaveMeta undoSaveMeta
	listeners    []func(*Snapshot)
}

// NewManager creates a config Manager rooted at dataDir.
func NewManager(dataDir string) *Manager {
	return &Manager{dataDir: dataDir}
}

// DataDir returns the configured data directory.
func (m *Manager) DataDir() string {
	return m.dataDir
}

// MainPath returns the path to deck.yaml.
func (m *Manager) MainPath() string {
	return filepath.Join(m.dataDir, "deck.yaml")
}

// Exists reports whether deck.yaml exists on disk.
func (m *Manager) Exists() bool {
	_, err := os.Stat(m.MainPath())
	return err == nil
}

// OnChange registers a callback invoked after successful or failed reload.
func (m *Manager) OnChange(fn func(*Snapshot)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.listeners = append(m.listeners, fn)
}

func (m *Manager) notify(s *Snapshot) {
	m.mu.RLock()
	fns := append([]func(*Snapshot){}, m.listeners...)
	m.mu.RUnlock()
	for _, fn := range fns {
		fn(s)
	}
}

// Snapshot returns the current active Snapshot (never nil after Load, unless uninitialized).
func (m *Manager) Snapshot() *Snapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snap
}

// Load parses deck.yaml (+ !include: files) and secrets.yaml, updating the active snapshot.
// If deck.yaml is invalid on a reload, the last good Config stays active and LastError is set.
func (m *Manager) Load() (*Snapshot, error) {
	secrets, err := LoadSecrets(m.dataDir)
	if err != nil {
		return nil, err
	}
	mainPath := m.MainPath()
	rawMain, err := os.ReadFile(mainPath)
	if errors.Is(err, os.ErrNotExist) {
		snap := &Snapshot{
			Secrets:  secrets,
			ReadOnly: isDirReadOnly(m.dataDir),
		}
		m.mu.Lock()
		m.snap = snap
		m.mu.Unlock()
		return snap, ErrUninitialized
	}
	if err != nil {
		return nil, err
	}

	watched := []string{mainPath, SecretsPath(m.dataDir)}
	seen := map[string]bool{}
	expanded, err := expandIncludes(m.dataDir, mainPath, rawMain, 0, seen, &watched)
	if err != nil {
		pe := toParseError("deck.yaml", err)
		m.preserveGoodWithError(pe)
		return nil, pe
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(expanded, &doc); err != nil {
		pe := toParseError("deck.yaml", err)
		m.preserveGoodWithError(pe)
		return nil, pe
	}
	var cfg DeckConfig
	if len(doc.Content) > 0 {
		if err := doc.Content[0].Decode(&cfg); err != nil {
			pe := toParseError("deck.yaml", err)
			m.preserveGoodWithError(pe)
			return nil, pe
		}
		// Capture ordered board slugs directly from mapping keys.
		if boardsNode := findMapValue(doc.Content[0], "boards"); boardsNode != nil && boardsNode.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(boardsNode.Content); i += 2 {
				cfg.BoardOrder = append(cfg.BoardOrder, boardsNode.Content[i].Value)
			}
		}
	}
	if err := cfg.Validate(); err != nil {
		pe := &ParseError{File: "deck.yaml", Message: err.Error()}
		m.preserveGoodWithError(pe)
		return nil, pe
	}

	boardFiles := detectBoardIncludeFiles(m.dataDir, rawMain)
	for slug, rel := range boardFiles {
		if b := cfg.Boards[slug]; b != nil {
			b.SourceFile = rel
		}
	}

	sum := sha256.Sum256(expanded)
	snap := &Snapshot{
		Config:       &cfg,
		Secrets:      secrets,
		RawYAML:      string(rawMain),
		BoardFiles:   boardFiles,
		WatchedFiles: watched,
		Revision:     hex.EncodeToString(sum[:16]),
		ReadOnly:     isFileReadOnly(mainPath) || isDirReadOnly(m.dataDir),
	}
	m.mu.Lock()
	m.snap = snap
	m.mu.Unlock()
	m.notify(snap)
	return snap, nil
}

func (m *Manager) preserveGoodWithError(pe *ParseError) {
	m.mu.Lock()
	if m.snap != nil {
		cp := *m.snap
		cp.LastError = pe
		m.snap = &cp
	} else {
		m.snap = &Snapshot{
			LastError: pe,
			ReadOnly:  isFileReadOnly(m.MainPath()) || isDirReadOnly(m.dataDir),
		}
	}
	s := m.snap
	m.mu.Unlock()
	if s != nil {
		m.notify(s)
	}
}

// InitNew writes the initial deck.yaml during onboarding when uninitialized.
func (m *Manager) InitNew(cfg *DeckConfig) (*Snapshot, error) {
	if m.Exists() {
		return nil, errors.New("deck.yaml already exists")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(m.dataDir, 0o750); err != nil {
		return nil, err
	}
	b, err := yaml.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	header := "# Deck configuration - visual edits and manual YAML stay in lossless sync.\n" + BoardYAMLDocsComment
	if err := atomicWriteFile(m.MainPath(), append([]byte(header), b...), 0o640); err != nil {
		return nil, err
	}
	return m.Load()
}

// UpdateTheme mutates theme fields in deck.yaml via AST preserving comments.
func (m *Manager) UpdateTheme(baseRev string, theme ThemeConfig) (*Snapshot, error) {
	return m.mutateFile(m.MainPath(), baseRev, func(root *yaml.Node) error {
		b, err := yaml.Marshal(theme)
		if err != nil {
			return err
		}
		var tDoc yaml.Node
		if err := yaml.Unmarshal(b, &tDoc); err != nil || len(tDoc.Content) == 0 {
			return err
		}
		setMapValue(root, "theme", tDoc.Content[0])
		return nil
	})
}

// UpdateAuth mutates auth fields in deck.yaml via AST preserving comments.
func (m *Manager) UpdateAuth(baseRev string, auth AuthConfig) (*Snapshot, error) {
	return m.mutateFile(m.MainPath(), baseRev, func(root *yaml.Node) error {
		b, err := yaml.Marshal(auth)
		if err != nil {
			return err
		}
		var aDoc yaml.Node
		if err := yaml.Unmarshal(b, &aDoc); err != nil || len(aDoc.Content) == 0 {
			return err
		}
		setMapValue(root, "auth", aDoc.Content[0])
		return nil
	})
}

// UpdateOIDC mutates auth.oidc in deck.yaml via AST preserving comments and other auth settings.
func (m *Manager) UpdateOIDC(baseRev string, oc *OIDCConfig) (*Snapshot, error) {
	return m.mutateFile(m.MainPath(), baseRev, func(root *yaml.Node) error {
		authNode := ensureMapValue(root, "auth")
		if oc == nil {
			deleteMapKey(authNode, "oidc")
			return nil
		}
		b, err := yaml.Marshal(oc)
		if err != nil {
			return err
		}
		var oDoc yaml.Node
		if err := yaml.Unmarshal(b, &oDoc); err != nil || len(oDoc.Content) == 0 {
			return err
		}
		setMapValue(authNode, "oidc", oDoc.Content[0])
		return nil
	})
}

// UpdateHomeAssistant mutates integrations.home_assistant in deck.yaml via AST preserving comments.
func (m *Manager) UpdateHomeAssistant(baseRev string, ha *HomeAssistantConfig) (*Snapshot, error) {
	return m.mutateFile(m.MainPath(), baseRev, func(root *yaml.Node) error {
		intNode := ensureMapValue(root, "integrations")
		if ha == nil || (strings.TrimSpace(ha.URL) == "" && strings.TrimSpace(ha.Token) == "") {
			deleteMapKey(intNode, "home_assistant")
			return nil
		}
		b, err := yaml.Marshal(ha)
		if err != nil {
			return err
		}
		var hDoc yaml.Node
		if err := yaml.Unmarshal(b, &hDoc); err != nil || len(hDoc.Content) == 0 {
			return err
		}
		setMapValue(intNode, "home_assistant", hDoc.Content[0])
		return nil
	})
}

// UpdatePinnedLinks mutates top-level pinned_links in deck.yaml via AST preserving comments.
func (m *Manager) UpdatePinnedLinks(baseRev string, links []PinnedLinkConfig) (*Snapshot, error) {
	return m.mutateFile(m.MainPath(), baseRev, func(root *yaml.Node) error {
		return applyPinnedLinksNode(root, links)
	})
}

// AddPinnedLink atomically appends a global pinned link under the write lock without losing concurrent updates.
func (m *Manager) AddPinnedLink(link PinnedLinkConfig) (*Snapshot, error) {
	return m.mutateFile(m.MainPath(), "", func(root *yaml.Node) error {
		snap := m.Snapshot()
		var links []PinnedLinkConfig
		if snap != nil && snap.Config != nil {
			links = append(links, snap.Config.PinnedLinks...)
		}
		links = append(links, link)
		return applyPinnedLinksNode(root, links)
	})
}

// DeletePinnedLink atomically removes a global pinned link by ID under the write lock.
func (m *Manager) DeletePinnedLink(id string) (*Snapshot, error) {
	return m.mutateFile(m.MainPath(), "", func(root *yaml.Node) error {
		snap := m.Snapshot()
		if snap == nil || snap.Config == nil {
			return fmt.Errorf("pinned link %q not found", id)
		}
		var next []PinnedLinkConfig
		found := false
		for _, pl := range snap.Config.PinnedLinks {
			if pl.ID == id {
				found = true
				continue
			}
			next = append(next, pl)
		}
		if !found {
			return fmt.Errorf("pinned link %q not found", id)
		}
		return applyPinnedLinksNode(root, next)
	})
}

func applyPinnedLinksNode(root *yaml.Node, links []PinnedLinkConfig) error {
	if len(links) == 0 {
		deleteMapKey(root, "pinned_links")
		return nil
	}
	b, err := yaml.Marshal(links)
	if err != nil {
		return err
	}
	var pDoc yaml.Node
	if err := yaml.Unmarshal(b, &pDoc); err != nil || len(pDoc.Content) == 0 {
		return err
	}
	setMapValue(root, "pinned_links", pDoc.Content[0])
	return nil
}

// BoardMetaUpdate defines editable board-level dimensions, visibility, and metadata on creation.
type BoardMetaUpdate struct {
	Title       string
	Cols        int
	MaxWidth    string
	RowHeightPx int
	Rows        int
	Kiosk       bool
	ViewAccess  []string
}

// BoardMetaPatch partially updates board metadata; omitted (nil) fields remain unchanged.
type BoardMetaPatch struct {
	Title       *string
	Cols        *int
	MaxWidth    *string
	RowHeightPx *int
	Rows        *int
	Kiosk       *bool
	ViewAccess  *[]string
	EditAccess  *[]string
}

// CreateBoard adds a new named board to deck.yaml via AST, safely migrating single-board top-level
// groups/items into boards.main when transitioning to multi-board mode.
func (m *Manager) CreateBoard(baseRev, slug, title string, kiosk bool, viewAccess []string) (*Snapshot, error) {
	return m.CreateBoardWithMeta(baseRev, slug, BoardMetaUpdate{
		Title:      title,
		Kiosk:      kiosk,
		ViewAccess: viewAccess,
	})
}

// CreateBoardWithMeta adds a new named board with optional grid dimensions via AST.
func (m *Manager) CreateBoardWithMeta(baseRev, slug string, meta BoardMetaUpdate) (*Snapshot, error) {
	slug = strings.TrimSpace(strings.ToLower(slug))
	if !validSlugRe.MatchString(slug) {
		return nil, fmt.Errorf("invalid board slug %q (must match ^[a-z0-9-]+$)", slug)
	}
	snap := m.Snapshot()
	if snap == nil || snap.Config == nil {
		return nil, ErrUninitialized
	}
	if _, exists := snap.Config.Boards[slug]; exists {
		return nil, fmt.Errorf("board %q already exists", slug)
	}
	title := strings.TrimSpace(meta.Title)
	if title == "" {
		title = slug
	}

	return m.mutateFile(m.MainPath(), baseRev, func(root *yaml.Node) error {
		boardsNode := ensureMapValue(root, "boards")
		// Migrate the legacy single-board top-level keys into boards.main so no tiles or protection are lost.
		if len(snap.Config.Boards) == 0 {
			mainSpec := &BoardSpec{
				Title:       fallbackStr(snap.Config.Title, "Main"),
				Cols:        snap.Config.Cols,
				MaxWidth:    snap.Config.MaxWidth,
				RowHeightPx: snap.Config.RowHeightPx,
				Rows:        snap.Config.Rows,
			}
			mb, err := yaml.Marshal(mainSpec)
			if err != nil {
				return err
			}
			var mDoc yaml.Node
			if err := yaml.Unmarshal(mb, &mDoc); err != nil || len(mDoc.Content) == 0 {
				return err
			}
			moved := false
			// Leaving access/kiosk behind would silently reopen a private board.
			for _, k := range []string{"access", "kiosk", "kiosk_token", "items", "groups"} {
				if v := findMapValue(root, k); v != nil {
					setMapValue(mDoc.Content[0], k, v)
					deleteMapKey(root, k)
					moved = true
				}
			}
			if moved {
				// boards.<slug> defaults to admin-only edit, so write out the single-board editors.
				if edit := snap.Config.EffectiveBoards()[0].Access.Edit; len(edit) != 1 || edit[0] != "role:admin" {
					var eNode yaml.Node
					if err := eNode.Encode(edit); err != nil {
						return err
					}
					setMapValue(ensureMapValue(mDoc.Content[0], "access"), "edit", &eNode)
				}
				setMapValue(boardsNode, "main", mDoc.Content[0])
				if slug == "main" {
					return fmt.Errorf("board %q already exists", slug)
				}
			}
		}

		newSpec := BoardSpec{
			Title:       title,
			Kiosk:       meta.Kiosk,
			Cols:        meta.Cols,
			MaxWidth:    meta.MaxWidth,
			RowHeightPx: meta.RowHeightPx,
			Rows:        meta.Rows,
			Access: BoardAccess{
				View: meta.ViewAccess,
			},
			Groups: []GroupConfig{{Name: "Services", Items: []ItemConfig{}}},
		}
		nb, err := yaml.Marshal(newSpec)
		if err != nil {
			return err
		}
		var nDoc yaml.Node
		if err := yaml.Unmarshal(nb, &nDoc); err != nil || len(nDoc.Content) == 0 {
			return err
		}
		setMapValue(boardsNode, slug, nDoc.Content[0])
		if len(root.Content) > 0 && !strings.Contains(root.Content[0].HeadComment, "docs/widgets-yaml.md") {
			docLine := strings.TrimSuffix(BoardYAMLDocsComment, "\n")
			if root.Content[0].HeadComment == "" {
				root.Content[0].HeadComment = docLine
			} else {
				root.Content[0].HeadComment = docLine + "\n" + root.Content[0].HeadComment
			}
		}
		return nil
	})
}

// UpdateBoardMeta partially updates board dimensions, title, kiosk flag, and access without overwriting omitted fields.
func (m *Manager) UpdateBoardMeta(baseRev, boardSlug string, patch BoardMetaPatch) (*Snapshot, error) {
	snap := m.Snapshot()
	if snap == nil || snap.Config == nil {
		return nil, ErrUninitialized
	}
	targetFile := m.MainPath()
	isIncludeBoard := false
	if rel, ok := snap.BoardFiles[boardSlug]; ok && rel != "" {
		targetFile = filepath.Join(m.dataDir, rel)
		isIncludeBoard = true
	}

	setOptionalInt := func(mapping *yaml.Node, key string, val int) {
		if val <= 0 {
			deleteMapKey(mapping, key)
			return
		}
		setMapValue(mapping, key, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: fmt.Sprintf("%d", val)})
	}
	setOptionalStr := func(mapping *yaml.Node, key, val string) {
		v := strings.TrimSpace(val)
		if v == "" {
			deleteMapKey(mapping, key)
			return
		}
		setMapValue(mapping, key, &yaml.Node{Kind: yaml.ScalarNode, Value: v})
	}

	return m.mutateFile(targetFile, baseRev, func(root *yaml.Node) error {
		curSnap := m.Snapshot()
		if curSnap == nil || curSnap.Config == nil {
			return ErrUninitialized
		}
		var targetNode *yaml.Node
		if isIncludeBoard || len(curSnap.Config.Boards) == 0 {
			targetNode = root
		} else {
			boardsNode := ensureMapValue(root, "boards")
			targetNode = ensureMapValue(boardsNode, boardSlug)
		}
		if patch.Title != nil && strings.TrimSpace(*patch.Title) != "" {
			setOptionalStr(targetNode, "title", *patch.Title)
		}
		if patch.Cols != nil {
			setOptionalInt(targetNode, "cols", *patch.Cols)
		}
		if patch.MaxWidth != nil {
			setOptionalStr(targetNode, "max_width", *patch.MaxWidth)
		}
		if patch.RowHeightPx != nil {
			setOptionalInt(targetNode, "row_height_px", *patch.RowHeightPx)
		}
		if patch.Rows != nil {
			setOptionalInt(targetNode, "rows", *patch.Rows)
		}

		if patch.Kiosk != nil {
			if *patch.Kiosk {
				setMapValue(targetNode, "kiosk", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
			} else {
				deleteMapKey(targetNode, "kiosk")
			}
		}
		for _, rules := range []struct {
			key string
			val *[]string
		}{{"view", patch.ViewAccess}, {"edit", patch.EditAccess}} {
			if rules.val == nil || len(*rules.val) == 0 {
				continue
			}
			var n yaml.Node
			if err := n.Encode(*rules.val); err != nil {
				return err
			}
			setMapValue(ensureMapValue(targetNode, "access"), rules.key, &n)
		}
		return nil
	})
}

// SetBoardKioskToken writes or clears kiosk_token on a board node in deck.yaml (or its include file).
func (m *Manager) SetBoardKioskToken(boardSlug, secretRef string) (*Snapshot, error) {
	snap := m.Snapshot()
	if snap == nil || snap.Config == nil {
		return nil, ErrUninitialized
	}
	targetFile := m.MainPath()
	isIncludeBoard := false
	if rel, ok := snap.BoardFiles[boardSlug]; ok && rel != "" {
		targetFile = filepath.Join(m.dataDir, rel)
		isIncludeBoard = true
	}
	return m.mutateFile(targetFile, "", func(root *yaml.Node) error {
		curSnap := m.Snapshot()
		if curSnap == nil || curSnap.Config == nil {
			return ErrUninitialized
		}
		targetNode := root
		if !isIncludeBoard && len(curSnap.Config.Boards) > 0 {
			boardsNode := ensureMapValue(root, "boards")
			targetNode = ensureMapValue(boardsNode, boardSlug)
		}
		if strings.TrimSpace(secretRef) == "" {
			deleteMapKey(targetNode, "kiosk_token")
		} else {
			setMapValue(targetNode, "kiosk_token", &yaml.Node{Kind: yaml.ScalarNode, Value: strings.TrimSpace(secretRef)})
		}
		return nil
	})
}

// DeleteBoard removes a named board from deck.yaml, refusing to delete the last remaining board.
func (m *Manager) DeleteBoard(baseRev, slug string) (*Snapshot, error) {
	snap := m.Snapshot()
	if snap == nil || snap.Config == nil {
		return nil, ErrUninitialized
	}
	if len(snap.Config.Boards) <= 1 {
		return nil, errors.New("cannot delete the last remaining board")
	}
	if snap.Config.Boards[slug] == nil {
		return nil, fmt.Errorf("board %q not found", slug)
	}
	return m.mutateFile(m.MainPath(), baseRev, func(root *yaml.Node) error {
		boardsNode := findMapValue(root, "boards")
		if boardsNode == nil {
			return fmt.Errorf("board %q not found", slug)
		}
		deleteMapKey(boardsNode, slug)
		if defNode := findMapValue(root, "default_board"); defNode != nil && defNode.Value == slug {
			deleteMapKey(root, "default_board")
		}
		return nil
	})
}

// ApplyBoardGroups updates a board's groups in its owning YAML file (main deck.yaml or !include: target)
// via yaml.Node AST mutation, preserving comments and non-layout fields on each item.
func (m *Manager) ApplyBoardGroups(boardSlug, baseRev string, groups []GroupConfig) (*Snapshot, error) {
	return m.ApplyBoardGroupsWithClears(boardSlug, baseRev, groups, nil)
}

// ApplyBoardGroupsWithClears updates a board's groups while honoring explicitly cleared widget secret fields.
func (m *Manager) ApplyBoardGroupsWithClears(boardSlug, baseRev string, groups []GroupConfig, clearedSecrets map[string]map[string]bool) (*Snapshot, error) {
	snap := m.Snapshot()
	if snap == nil || snap.Config == nil {
		return nil, ErrUninitialized
	}
	var existingItems []ItemConfig
	for _, b := range snap.Config.EffectiveBoards() {
		if b.Slug == boardSlug {
			existingItems = b.Items
			break
		}
	}
	return m.ApplyBoardLayoutWithClears(boardSlug, baseRev, existingItems, groups, clearedSecrets)
}

// ApplyBoardLayoutWithClears updates both standalone items and groups on a board while preserving
// AST comments and secret placeholders across both standalone items and group items.
func (m *Manager) ApplyBoardLayoutWithClears(boardSlug, baseRev string, items []ItemConfig, groups []GroupConfig, clearedSecrets map[string]map[string]bool) (*Snapshot, error) {
	snap := m.Snapshot()
	if snap == nil || snap.Config == nil {
		return nil, ErrUninitialized
	}
	targetFile := m.MainPath()
	isIncludeBoard := false
	if rel, ok := snap.BoardFiles[boardSlug]; ok && rel != "" {
		targetFile = filepath.Join(m.dataDir, rel)
		isIncludeBoard = true
	}

	return m.mutateFile(targetFile, baseRev, func(root *yaml.Node) error {
		gBytes, err := yaml.Marshal(groups)
		if err != nil {
			return err
		}
		var gDoc yaml.Node
		if err := yaml.Unmarshal(gBytes, &gDoc); err != nil || len(gDoc.Content) == 0 {
			return err
		}
		newGroupsNode := gDoc.Content[0]

		var newItemsNode *yaml.Node
		if len(items) > 0 {
			iBytes, err := yaml.Marshal(items)
			if err != nil {
				return err
			}
			var iDoc yaml.Node
			if err := yaml.Unmarshal(iBytes, &iDoc); err != nil || len(iDoc.Content) == 0 {
				return err
			}
			newItemsNode = iDoc.Content[0]
		}

		applyOnNode := func(container *yaml.Node) {
			oldGroups := findMapValue(container, "groups")
			oldStandalone := findMapValue(container, "items")
			if oldGroups != nil {
				preserveGroupItemMetadata(oldGroups, newGroupsNode, clearedSecrets)
			}
			setMapValue(container, "groups", newGroupsNode)
			if newItemsNode != nil {
				if oldStandalone != nil {
					preserveItemSliceMetadata(oldStandalone, newItemsNode, clearedSecrets)
				} else if oldGroups != nil {
					// Preserve secret refs when a user moves a tile out of a group onto the standalone canvas!
					preserveItemSliceMetadata(flattenGroupItems(oldGroups), newItemsNode, clearedSecrets)
				}
				setMapValue(container, "items", newItemsNode)
			} else {
				deleteMapKey(container, "items")
			}
		}

		if isIncludeBoard || len(snap.Config.Boards) == 0 {
			applyOnNode(root)
			return nil
		}
		boards := ensureMapValue(root, "boards")
		bNode := ensureMapValue(boards, boardSlug)
		applyOnNode(bNode)
		return nil
	})
}

// SaveRawYAML validates and atomically writes raw YAML text to the board's owning file (or deck.yaml) for admins.
func (m *Manager) SaveRawYAML(boardSlug, baseRev, rawYAML string) (*Snapshot, error) {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()

	snap := m.Snapshot()
	if snap != nil && snap.ReadOnly {
		return nil, ErrReadOnlyConfig
	}
	if strings.TrimSpace(baseRev) == "" {
		return nil, errors.New("revision is required when saving YAML")
	}
	if snap != nil && snap.Revision != baseRev {
		return nil, ErrRevisionConflict
	}
	targetFile := m.MainPath()
	if snap != nil {
		if rel, ok := snap.BoardFiles[boardSlug]; ok && rel != "" {
			targetFile = filepath.Join(m.dataDir, rel)
		}
	}

	var testDoc yaml.Node
	if err := yaml.Unmarshal([]byte(rawYAML), &testDoc); err != nil {
		return nil, toParseError(filepath.Base(targetFile), err)
	}
	prev, _ := os.ReadFile(targetFile)
	if hasNewIncludeDirective(prev, []byte(rawYAML)) {
		return nil, errors.New("adding new !include directives via the web YAML editor is not allowed")
	}
	if err := m.validateCandidateFile(targetFile, []byte(rawYAML)); err != nil {
		return nil, err
	}

	if err := atomicWriteFile(targetFile, []byte(rawYAML), 0o640); err != nil {
		return nil, err
	}
	newSnap, err := m.Load()
	if err != nil {
		if prev != nil {
			_ = atomicWriteFile(targetFile, prev, 0o640)
			_, _ = m.Load()
		}
		return nil, err
	}
	m.mu.Lock()
	m.prevRawFiles = map[string][]byte{targetFile: prev}
	m.prevSaveMeta = undoSaveMeta{}
	m.mu.Unlock()
	return newSnap, nil
}

var allowedSubtreeKeys = map[string]bool{
	"title":         true,
	"cols":          true,
	"max_width":     true,
	"row_height_px": true,
	"rows":          true,
	"items":         true,
	"groups":        true,
}

// ReadBoardSubtreeYAML returns only the safe layout/presentation YAML subtree for one board (never auth/secrets/ACLs).
func (m *Manager) ReadBoardSubtreeYAML(boardSlug string) (string, string, error) {
	snap := m.Snapshot()
	if snap == nil || snap.Config == nil {
		return "", "", ErrUninitialized
	}
	var target *BoardSpec
	for _, b := range snap.Config.EffectiveBoards() {
		if b.Slug == boardSlug {
			target = b
			break
		}
	}
	if target == nil {
		return "", "", fmt.Errorf("board %q not found", boardSlug)
	}
	safeBoard := struct {
		Title       string        `yaml:"title,omitempty"`
		Cols        int           `yaml:"cols,omitempty"`
		MaxWidth    string        `yaml:"max_width,omitempty"`
		RowHeightPx int           `yaml:"row_height_px,omitempty"`
		Rows        int           `yaml:"rows,omitempty"`
		Items       []ItemConfig  `yaml:"items,omitempty"`
		Groups      []GroupConfig `yaml:"groups,omitempty"`
	}{
		Title:       target.Title,
		Cols:        target.Cols,
		MaxWidth:    target.MaxWidth,
		RowHeightPx: target.RowHeightPx,
		Rows:        target.Rows,
		Items:       redactItemsForSubtreeYAML(target.Items),
		Groups:      redactGroupsForSubtreeYAML(target.Groups),
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(safeBoard); err != nil {
		return "", "", err
	}
	_ = enc.Close()
	srcLabel := target.SourceFile
	if srcLabel == "" {
		srcLabel = fmt.Sprintf("board:%s", boardSlug)
	}
	return EnsureBoardYAMLDocHeader(buf.String()), srcLabel, nil
}

// SaveBoardSubtreeYAML safely updates only one board's layout/items/groups/title subtree for non-admin editors.
func (m *Manager) SaveBoardSubtreeYAML(boardSlug, baseRev, rawYAML string) (*Snapshot, error) {
	if strings.TrimSpace(baseRev) == "" {
		return nil, errors.New("revision is required when saving board YAML")
	}
	for _, line := range strings.Split(strings.ReplaceAll(rawYAML, "\r\n", "\n"), "\n") {
		if includeLineRe.MatchString(line) {
			return nil, errors.New("!include directives are not allowed in board YAML")
		}
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(rawYAML), &doc); err != nil {
		return nil, toParseError("board.yaml", err)
	}
	var mapping *yaml.Node
	if len(doc.Content) > 0 {
		mapping = doc.Content[0]
		if mapping.Kind != yaml.MappingNode {
			return nil, errors.New("board YAML must be a key/value mapping")
		}
		for i := 0; i+1 < len(mapping.Content); i += 2 {
			k := mapping.Content[i].Value
			if !allowedSubtreeKeys[k] {
				return nil, fmt.Errorf("key %q cannot be edited in board YAML (admin required)", k)
			}
		}
	}

	snap := m.Snapshot()
	if snap == nil || snap.Config == nil {
		return nil, ErrUninitialized
	}
	var existingBoard *BoardSpec
	for _, eb := range snap.Config.EffectiveBoards() {
		if eb.Slug == boardSlug {
			existingBoard = eb
			break
		}
	}
	if existingBoard == nil {
		return nil, fmt.Errorf("board %q not found", boardSlug)
	}
	var parsedSubtree struct {
		Items  []ItemConfig  `yaml:"items"`
		Groups []GroupConfig `yaml:"groups"`
	}
	if mapping != nil {
		if err := mapping.Decode(&parsedSubtree); err != nil {
			return nil, toParseError("board.yaml", err)
		}
	}
	if err := ValidateNonAdminBoardWidgetChanges(existingBoard, parsedSubtree.Items, parsedSubtree.Groups, false); err != nil {
		return nil, err
	}
	targetFile := m.MainPath()
	isIncludeBoard := false
	if rel, ok := snap.BoardFiles[boardSlug]; ok && rel != "" {
		targetFile = filepath.Join(m.dataDir, rel)
		isIncludeBoard = true
	}

	return m.mutateFile(targetFile, baseRev, func(root *yaml.Node) error {
		curSnap := m.Snapshot()
		if curSnap == nil || curSnap.Config == nil {
			return ErrUninitialized
		}
		targetNode := root
		if !isIncludeBoard && len(curSnap.Config.Boards) > 0 {
			boards := findMapValue(root, "boards")
			targetNode = findMapValue(boards, boardSlug)
			if targetNode == nil {
				return fmt.Errorf("board %q not found", boardSlug)
			}
		}
		oldGroups := findMapValue(targetNode, "groups")
		oldStandalone := findMapValue(targetNode, "items")
		if mapping != nil {
			newGroupsNode := findMapValue(mapping, "groups")
			newItemsNode := findMapValue(mapping, "items")
			if newGroupsNode != nil && newGroupsNode.Kind == yaml.SequenceNode {
				if oldGroups != nil {
					preserveGroupItemMetadata(oldGroups, newGroupsNode, nil)
				} else if oldStandalone != nil {
					for _, gn := range newGroupsNode.Content {
						if gItems := findMapValue(gn, "items"); gItems != nil {
							preserveItemSliceMetadata(oldStandalone, gItems, nil)
						}
					}
				} else {
					for _, gn := range newGroupsNode.Content {
						if gItems := findMapValue(gn, "items"); gItems != nil {
							stripCalendarSliceTransientKeys(gItems)
						}
					}
				}
			}
			if newItemsNode != nil && newItemsNode.Kind == yaml.SequenceNode {
				combinedOld := &yaml.Node{Kind: yaml.SequenceNode}
				if oldStandalone != nil && oldStandalone.Kind == yaml.SequenceNode {
					combinedOld.Content = append(combinedOld.Content, oldStandalone.Content...)
				}
				if oldGroups != nil && oldGroups.Kind == yaml.SequenceNode {
					combinedOld.Content = append(combinedOld.Content, flattenGroupItems(oldGroups).Content...)
				}
				if len(combinedOld.Content) > 0 {
					preserveItemSliceMetadata(combinedOld, newItemsNode, nil)
				} else {
					stripCalendarSliceTransientKeys(newItemsNode)
				}
			}
		}
		for k := range allowedSubtreeKeys {
			deleteMapKey(targetNode, k)
		}
		if mapping != nil {
			for i := 0; i+1 < len(mapping.Content); i += 2 {
				setMapValue(targetNode, mapping.Content[i].Value, mapping.Content[i+1])
			}
		}
		return nil
	})
}

// ReadBoardRawYAML returns the raw YAML text for the active board file (or deck.yaml).
func (m *Manager) ReadBoardRawYAML(boardSlug string) (string, string, error) {
	snap := m.Snapshot()
	if snap == nil {
		return "", "", ErrUninitialized
	}
	rel := "deck.yaml"
	if r, ok := snap.BoardFiles[boardSlug]; ok && r != "" {
		rel = r
	}
	b, err := os.ReadFile(filepath.Join(m.dataDir, rel))
	if err != nil {
		return "", rel, err
	}
	return EnsureBoardYAMLDocHeader(string(b)), rel, nil
}

// MarkLastSaveByEditor tags the most recent single-step undo snapshot so the same non-admin editor
// can undo their own immediate board save, without being able to revert admin or other users' changes.
func (m *Manager) MarkLastSaveByEditor(actor, boardSlug, afterRev string) {
	actor = strings.TrimSpace(actor)
	if actor == "" || boardSlug == "" || afterRev == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.prevRawFiles) > 0 && m.snap != nil && m.snap.Revision == afterRev {
		m.prevSaveMeta = undoSaveMeta{
			Actor:         actor,
			BoardSlug:     boardSlug,
			AfterRevision: afterRev,
			EditorAllowed: true,
		}
	}
}

// UndoLastSave restores the previous file bytes saved by the last mutation (admin only).
func (m *Manager) UndoLastSave() (*Snapshot, error) {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()

	m.mu.Lock()
	prev := m.prevRawFiles
	m.prevRawFiles = nil
	m.prevSaveMeta = undoSaveMeta{}
	m.mu.Unlock()
	if len(prev) == 0 {
		return nil, errors.New("nothing to undo")
	}
	for path, data := range prev {
		if err := m.validateCandidateFile(path, data); err != nil {
			return nil, err
		}
	}
	for path, data := range prev {
		if err := atomicWriteFile(path, data, 0o640); err != nil {
			return nil, err
		}
	}
	return m.Load()
}

// UndoLastBoardSaveByActor restores the previous file bytes ONLY if the last mutation was made
// by the same non-admin editor on the same board and no subsequent config change occurred.
func (m *Manager) UndoLastBoardSaveByActor(actor, boardSlug string) (*Snapshot, error) {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()

	m.mu.Lock()
	if len(m.prevRawFiles) == 0 {
		m.mu.Unlock()
		return nil, errors.New("nothing to undo")
	}
	meta := m.prevSaveMeta
	curRev := ""
	if m.snap != nil {
		curRev = m.snap.Revision
	}
	if !meta.EditorAllowed || meta.Actor == "" || meta.Actor != strings.TrimSpace(actor) || meta.BoardSlug != boardSlug || meta.AfterRevision == "" || meta.AfterRevision != curRev {
		m.mu.Unlock()
		return nil, ErrUndoAdminRequired
	}
	prev := m.prevRawFiles
	m.prevRawFiles = nil
	m.prevSaveMeta = undoSaveMeta{}
	m.mu.Unlock()

	for path, data := range prev {
		if err := m.validateCandidateFile(path, data); err != nil {
			return nil, err
		}
	}
	for path, data := range prev {
		if err := atomicWriteFile(path, data, 0o640); err != nil {
			return nil, err
		}
	}
	return m.Load()
}

// ReplaceMainFiles validates first, then atomically backs up existing deck.yaml/secrets.yaml and writes new content.
func (m *Manager) ReplaceMainFiles(deckYAML []byte, secrets *Secrets) (*Snapshot, error) {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()

	if err := os.MkdirAll(m.dataDir, 0o750); err != nil {
		return nil, err
	}
	if err := m.validateCandidateFile(m.MainPath(), deckYAML); err != nil {
		return nil, err
	}
	if old, err := os.ReadFile(m.MainPath()); err == nil {
		_ = atomicWriteFile(m.MainPath()+".bak", old, 0o640)
	}
	if oldSec, err := os.ReadFile(SecretsPath(m.dataDir)); err == nil {
		_ = atomicWriteFile(SecretsPath(m.dataDir)+".bak", oldSec, 0o600)
	}
	if secrets != nil {
		if err := SaveSecrets(m.dataDir, secrets); err != nil {
			return nil, err
		}
	}
	if err := atomicWriteFile(m.MainPath(), deckYAML, 0o640); err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.prevRawFiles = nil
	m.prevSaveMeta = undoSaveMeta{}
	m.mu.Unlock()
	return m.Load()
}

func (m *Manager) mutateFile(targetFile, baseRev string, fn func(root *yaml.Node) error) (*Snapshot, error) {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()

	snap := m.Snapshot()
	if snap != nil && snap.ReadOnly {
		return nil, ErrReadOnlyConfig
	}
	if snap != nil && baseRev != "" && snap.Revision != baseRev {
		return nil, ErrRevisionConflict
	}
	raw, err := os.ReadFile(targetFile)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, toParseError(filepath.Base(targetFile), err)
	}
	if len(doc.Content) == 0 {
		doc.Kind = yaml.DocumentNode
		doc.Content = []*yaml.Node{{Kind: yaml.MappingNode}}
	}
	if err := fn(doc.Content[0]); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	_ = enc.Close()

	if err := m.validateCandidateFile(targetFile, out.Bytes()); err != nil {
		return nil, err
	}
	if err := atomicWriteFile(targetFile, out.Bytes(), 0o640); err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.prevRawFiles = map[string][]byte{targetFile: raw}
	m.prevSaveMeta = undoSaveMeta{}
	m.mu.Unlock()
	return m.Load()
}

func (m *Manager) validateCandidateFile(targetFile string, candidate []byte) error {
	mainPath := m.MainPath()
	absMain, err := filepath.Abs(filepath.Clean(mainPath))
	if err != nil {
		return err
	}
	absTarget, err := filepath.Abs(filepath.Clean(targetFile))
	if err != nil {
		return err
	}
	overrides := map[string][]byte{absTarget: candidate}

	rawMain := candidate
	if absTarget != absMain {
		var rErr error
		rawMain, rErr = os.ReadFile(mainPath)
		if rErr != nil {
			return rErr
		}
	}
	var watched []string
	expanded, err := expandIncludesWithOverrides(m.dataDir, mainPath, rawMain, 0, map[string]bool{}, &watched, overrides)
	if err != nil {
		return toParseError(filepath.Base(targetFile), err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(expanded, &doc); err != nil {
		return toParseError(filepath.Base(targetFile), err)
	}
	var cfg DeckConfig
	if len(doc.Content) > 0 {
		if err := doc.Content[0].Decode(&cfg); err != nil {
			return toParseError(filepath.Base(targetFile), err)
		}
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	return nil
}

func hasNewIncludeDirective(oldBytes, newBytes []byte) bool {
	extract := func(b []byte) map[string]bool {
		res := map[string]bool{}
		for _, line := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
			if m := includeLineRe.FindStringSubmatch(line); m != nil {
				res[strings.TrimSpace(m[3])] = true
			}
		}
		return res
	}
	oldSet := extract(oldBytes)
	for inc := range extract(newBytes) {
		if !oldSet[inc] {
			return true
		}
	}
	return false
}

// preserveGroupItemMetadata carries over AST group/item comments, custom YAML keys, and raw secret placeholders
// (e.g. ${ENV_VAR}, ${secret:key}) when groups/items are re-ordered or resized from the UI.
func preserveGroupItemMetadata(oldGroups, newGroups *yaml.Node, cleared map[string]map[string]bool) {
	if oldGroups == nil || newGroups == nil || oldGroups.Kind != yaml.SequenceNode || newGroups.Kind != yaml.SequenceNode {
		return
	}
	copyNodeComments(newGroups, oldGroups)
	oldGroupsByKey := map[string]*yaml.Node{}
	oldByKey := map[string]*yaml.Node{}
	for _, gn := range oldGroups.Content {
		if gk := groupASTKey(gn); gk != "" {
			oldGroupsByKey[gk] = gn
		}
		items := findMapValue(gn, "items")
		if items == nil || items.Kind != yaml.SequenceNode {
			continue
		}
		for _, it := range items.Content {
			if k := itemASTKey(it); k != "" {
				oldByKey[k] = it
			}
		}
	}
	for _, gn := range newGroups.Content {
		if oldG := oldGroupsByKey[groupASTKey(gn)]; oldG != nil {
			copyNodeComments(gn, oldG)
			mergeUnknownMapKeys(gn, oldG, uiManagedGroupKeys)
			copyMappingComments(gn, oldG)
		}
		items := findMapValue(gn, "items")
		if items == nil || items.Kind != yaml.SequenceNode {
			continue
		}
		for _, it := range items.Content {
			preserveItemNode(oldByKey, it, cleared)
		}
	}
}

func copyNodeComments(dst, src *yaml.Node) {
	if dst == nil || src == nil {
		return
	}
	if dst.HeadComment == "" {
		dst.HeadComment = src.HeadComment
	}
	if dst.LineComment == "" {
		dst.LineComment = src.LineComment
	}
	if dst.FootComment == "" {
		dst.FootComment = src.FootComment
	}
}

func copyMappingComments(dst, src *yaml.Node) {
	if dst == nil || src == nil || dst.Kind != yaml.MappingNode || src.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(dst.Content); i += 2 {
		for j := 0; j+1 < len(src.Content); j += 2 {
			if dst.Content[i].Value == src.Content[j].Value {
				copyNodeComments(dst.Content[i], src.Content[j])
				copyNodeComments(dst.Content[i+1], src.Content[j+1])
				break
			}
		}
	}
}

func groupASTKey(n *yaml.Node) string {
	if id := findMapValue(n, "id"); id != nil && id.Value != "" {
		return "id:" + id.Value
	}
	if name := findMapValue(n, "name"); name != nil && name.Value != "" {
		return "name:" + name.Value
	}
	return ""
}

var uiManagedGroupKeys = map[string]bool{
	"id": true, "name": true, "collapsed": true, "w": true, "h": true, "cols": true, "items": true,
}

var uiManagedItemKeys = map[string]bool{
	"id": true, "name": true, "href": true, "icon": true, "icon_color": true, "style": true,
	"color": true, "description": true, "container": true, "ping": true, "hide_on_mobile": true,
	"min_w": true, "max_w": true, "min_h": true, "max_h": true, "w": true, "h": true,
	"x": true, "y": true, "widget": true, "fit": true,
}

var uiManagedWidgetKeys = map[string]bool{
	"type": true, "url": true, "socket": true, "api_key": true, "username": true, "password": true,
	"token": true, "headers": true, "method": true, "body": true, "refresh": true, "cadence": true, "source": true,
	"subreddits": true, "allow_nsfw": true, "allow_viewers": true, "confirm": true, "confirm_text": true,
	"fields": true, "tabs": true, "options": true,
}

func mergeUnknownMapKeys(dst, src *yaml.Node, skip map[string]bool) {
	if dst == nil || src == nil || dst.Kind != yaml.MappingNode || src.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(src.Content); i += 2 {
		kNode := src.Content[i]
		vNode := src.Content[i+1]
		if skip != nil && skip[kNode.Value] {
			continue
		}
		if findMapValue(dst, kNode.Value) == nil {
			dst.Content = append(dst.Content, kNode, vNode)
		}
	}
}

func preserveItemSliceMetadata(oldItems, newItems *yaml.Node, cleared map[string]map[string]bool) {
	if oldItems == nil || newItems == nil || oldItems.Kind != yaml.SequenceNode || newItems.Kind != yaml.SequenceNode {
		return
	}
	oldByKey := map[string]*yaml.Node{}
	for _, it := range oldItems.Content {
		if k := itemASTKey(it); k != "" {
			oldByKey[k] = it
		}
	}
	for _, it := range newItems.Content {
		preserveItemNode(oldByKey, it, cleared)
	}
}

func flattenGroupItems(groups *yaml.Node) *yaml.Node {
	seq := &yaml.Node{Kind: yaml.SequenceNode}
	if groups == nil || groups.Kind != yaml.SequenceNode {
		return seq
	}
	for _, gn := range groups.Content {
		items := findMapValue(gn, "items")
		if items != nil && items.Kind == yaml.SequenceNode {
			seq.Content = append(seq.Content, items.Content...)
		}
	}
	return seq
}

func preserveItemNode(oldByKey map[string]*yaml.Node, it *yaml.Node, cleared map[string]map[string]bool) {
	oldIt := oldByKey[itemASTKey(it)]
	if oldIt == nil {
		if newW := findMapValue(it, "widget"); newW != nil {
			stripCalendarWidgetTransientKeys(newW)
		}
		return
	}
	copyNodeComments(it, oldIt)
	mergeUnknownMapKeys(it, oldIt, uiManagedItemKeys)
	copyMappingComments(it, oldIt)

	idNode := findMapValue(it, "id")
	itemClearKey := ""
	if idNode != nil {
		itemClearKey = idNode.Value
	}
	if oldW := findMapValue(oldIt, "widget"); oldW != nil {
		if newW := findMapValue(it, "widget"); newW != nil {
			preserveWidgetSecretsAndCalendar(oldW, newW, itemClearKey, cleared, false)
		}
	} else if newW := findMapValue(it, "widget"); newW != nil {
		stripCalendarWidgetTransientKeys(newW)
	}
}

func preserveWidgetSecretsAndCalendar(oldW, newW *yaml.Node, itemClearKey string, cleared map[string]map[string]bool, isTab bool) {
	mergeUnknownMapKeys(newW, oldW, uiManagedWidgetKeys)
	if oldOpts := findMapValue(oldW, "options"); oldOpts != nil && oldOpts.Kind == yaml.MappingNode {
		newOpts := ensureMapValue(newW, "options")
		mergeUnknownMapKeys(newOpts, oldOpts, nil)
	}
	for _, secretField := range []string{"api_key", "username", "password", "token", "headers"} {
		if !isTab && cleared != nil && itemClearKey != "" && cleared[itemClearKey][secretField] {
			continue
		}
		if ov := findMapValue(oldW, secretField); ov != nil && findMapValue(newW, secretField) == nil {
			setMapValue(newW, secretField, ov)
		}
	}
	if isCalendarWidgetNode(oldW) && isCalendarWidgetNode(newW) {
		urlCleared := (!isTab && cleared != nil && itemClearKey != "" && cleared[itemClearKey]["url"]) || widgetHasClearURL(newW)
		if !urlCleared {
			ov := findMapValue(oldW, "url")
			nv := findMapValue(newW, "url")
			if ov != nil && strings.TrimSpace(ov.Value) != "" && (nv == nil || strings.TrimSpace(nv.Value) == "") {
				setMapValue(newW, "url", ov)
			}
		}
		preserveCalendarFeeds(oldW, newW)
	}
	// Preserve nested tab widget secrets and redacted options on `type: tabs`.
	if oldTabs := findMapValue(oldW, "tabs"); oldTabs != nil && oldTabs.Kind == yaml.SequenceNode {
		if newTabs := findMapValue(newW, "tabs"); newTabs != nil && newTabs.Kind == yaml.SequenceNode {
			for i, otw := range matchTabWidgets(oldTabs.Content, newTabs.Content) {
				ntw := findMapValue(newTabs.Content[i], "widget")
				if otw != nil && ntw != nil {
					preserveWidgetSecretsAndCalendar(otw, ntw, "", nil, true)
				} else if ntw != nil {
					stripCalendarWidgetTransientKeys(ntw)
				}
			}
		}
	}
	stripCalendarWidgetTransientKeys(newW)
}

func isCalendarWidgetNode(w *yaml.Node) bool {
	if w == nil || w.Kind != yaml.MappingNode {
		return false
	}
	t := findMapValue(w, "type")
	return t != nil && strings.EqualFold(strings.TrimSpace(t.Value), "calendar")
}

func isBoolTrueNode(n *yaml.Node) bool {
	return n != nil && n.Kind == yaml.ScalarNode && strings.EqualFold(strings.TrimSpace(n.Value), "true")
}

func widgetHasClearURL(w *yaml.Node) bool {
	if isBoolTrueNode(findMapValue(w, "clear_url")) {
		return true
	}
	if opts := findMapValue(w, "options"); opts != nil && opts.Kind == yaml.MappingNode {
		if isBoolTrueNode(findMapValue(opts, "clear_url")) {
			return true
		}
	}
	return false
}

func stripCalendarSliceTransientKeys(items *yaml.Node) {
	if items == nil || items.Kind != yaml.SequenceNode {
		return
	}
	for _, it := range items.Content {
		if w := findMapValue(it, "widget"); w != nil {
			stripCalendarWidgetTransientKeys(w)
		}
	}
}

func stripCalendarWidgetTransientKeys(w *yaml.Node) {
	if w == nil || w.Kind != yaml.MappingNode {
		return
	}
	if isCalendarWidgetNode(w) {
		deleteMapKey(w, "has_url")
		deleteMapKey(w, "clear_url")
		if opts := findMapValue(w, "options"); opts != nil && opts.Kind == yaml.MappingNode {
			deleteMapKey(opts, "has_url")
			deleteMapKey(opts, "clear_url")
			if feeds := findMapValue(opts, "feeds"); feeds != nil && feeds.Kind == yaml.SequenceNode {
				for _, f := range feeds.Content {
					if f != nil && f.Kind == yaml.MappingNode {
						deleteMapKey(f, "has_url")
						deleteMapKey(f, "clear_url")
					}
				}
			}
		}
	}
	if tabs := findMapValue(w, "tabs"); tabs != nil && tabs.Kind == yaml.SequenceNode {
		for _, tb := range tabs.Content {
			if tw := findMapValue(tb, "widget"); tw != nil {
				stripCalendarWidgetTransientKeys(tw)
			}
		}
	}
}

func preserveCalendarFeeds(oldW, newW *yaml.Node) {
	oldOpts := findMapValue(oldW, "options")
	newOpts := findMapValue(newW, "options")
	oldFeeds := findMapValue(oldOpts, "feeds")
	newFeeds := findMapValue(newOpts, "feeds")
	if newFeeds == nil || newFeeds.Kind != yaml.SequenceNode {
		return
	}
	var matched []*yaml.Node
	if oldFeeds != nil && oldFeeds.Kind == yaml.SequenceNode {
		matched = matchCalendarFeeds(oldFeeds.Content, newFeeds.Content)
	}
	for i, nf := range newFeeds.Content {
		if nf == nil || nf.Kind != yaml.MappingNode {
			continue
		}
		clearURL := isBoolTrueNode(findMapValue(nf, "clear_url"))
		if matched != nil && matched[i] != nil && !clearURL {
			oldURL := findMapValue(matched[i], "url")
			newURL := findMapValue(nf, "url")
			if oldURL != nil && strings.TrimSpace(oldURL.Value) != "" && (newURL == nil || strings.TrimSpace(newURL.Value) == "") {
				setMapValue(nf, "url", oldURL)
			}
		}
		deleteMapKey(nf, "has_url")
		deleteMapKey(nf, "clear_url")
	}
}

func matchCalendarFeeds(oldFeeds, newFeeds []*yaml.Node) []*yaml.Node {
	field := func(n *yaml.Node, k string) string {
		if v := findMapValue(n, k); v != nil {
			return strings.TrimSpace(v.Value)
		}
		return ""
	}
	oldNameCount := map[string]int{}
	newNameCount := map[string]int{}
	for _, of := range oldFeeds {
		if nm := field(of, "name"); nm != "" {
			oldNameCount[nm]++
		}
	}
	for _, nf := range newFeeds {
		if nm := field(nf, "name"); nm != "" {
			newNameCount[nm]++
		}
	}
	res := make([]*yaml.Node, len(newFeeds))
	used := make([]bool, len(oldFeeds))
	for i, nf := range newFeeds {
		nid := field(nf, "id")
		if nid == "" {
			continue
		}
		for j, of := range oldFeeds {
			if used[j] {
				continue
			}
			if field(of, "id") == nid {
				res[i] = of
				used[j] = true
				break
			}
		}
	}
	for i, nf := range newFeeds {
		if res[i] != nil {
			continue
		}
		nnm := field(nf, "name")
		if nnm == "" || oldNameCount[nnm] != 1 || newNameCount[nnm] != 1 {
			continue
		}
		for j, of := range oldFeeds {
			if used[j] {
				continue
			}
			if field(of, "name") == nnm {
				res[i] = of
				used[j] = true
				break
			}
		}
	}
	return res
}

func redactGroupsForSubtreeYAML(in []GroupConfig) []GroupConfig {
	if len(in) == 0 {
		return nil
	}
	out := make([]GroupConfig, len(in))
	for i, g := range in {
		gc := g
		gc.Items = redactItemsForSubtreeYAML(g.Items)
		out[i] = gc
	}
	return out
}

func redactItemsForSubtreeYAML(in []ItemConfig) []ItemConfig {
	if len(in) == 0 {
		return nil
	}
	out := make([]ItemConfig, len(in))
	for i, it := range in {
		ic := it
		if it.Widget != nil {
			wc := redactWidgetForSubtreeYAML(*it.Widget)
			ic.Widget = &wc
		}
		out[i] = ic
	}
	return out
}

func redactWidgetForSubtreeYAML(w WidgetConfig) WidgetConfig {
	wc := w
	if strings.EqualFold(strings.TrimSpace(wc.Type), "calendar") {
		if wc.URL != "" && !ContainsSecretOrEnvRef(wc.URL) {
			wc.URL = ""
		}
		if len(wc.Options) > 0 {
			opts := make(map[string]any, len(wc.Options))
			for k, v := range wc.Options {
				opts[k] = v
			}
			if feeds, ok := extractCalendarFeeds(opts["feeds"]); ok && opts["feeds"] != nil {
				redactedFeeds := make([]map[string]any, 0, len(feeds))
				for _, f := range feeds {
					cf := make(map[string]any, len(f))
					for fk, fv := range f {
						cf[fk] = fv
					}
					if u := strVal(cf["url"]); u != "" && !ContainsSecretOrEnvRef(u) {
						cf["url"] = ""
					}
					redactedFeeds = append(redactedFeeds, cf)
				}
				opts["feeds"] = redactedFeeds
			}
			wc.Options = opts
		}
	}
	if len(w.Tabs) > 0 {
		wc.Tabs = make([]TabWidgetConfig, len(w.Tabs))
		for ti, tb := range w.Tabs {
			wc.Tabs[ti] = TabWidgetConfig{
				ID:     tb.ID,
				Label:  tb.Label,
				Widget: redactWidgetForSubtreeYAML(tb.Widget),
			}
		}
	}
	return wc
}

// matchTabWidgets returns, for each new tab, the stored widget it came from (nil for a new tab).
// Stored secrets must never follow a position to a different destination.
// shortcut: tabs have no stable id, so changing a tab's URL together with its label or the tab count
// drops its stored secrets; add tab ids if that bites.
func matchTabWidgets(oldTabs, newTabs []*yaml.Node) []*yaml.Node {
	val := func(n *yaml.Node, key string) string {
		if v := findMapValue(n, key); v != nil {
			return strings.TrimSpace(v.Value)
		}
		return ""
	}
	res := make([]*yaml.Node, len(newTabs))
	used := make([]bool, len(oldTabs))
	pass := func(ok func(i, j int, sameTarget, sameLabel bool) bool) {
		for i, nt := range newTabs {
			nw := findMapValue(nt, "widget")
			for j, ot := range oldTabs {
				ow := findMapValue(ot, "widget")
				if res[i] != nil || used[j] || ow == nil || nw == nil || val(ow, "type") != val(nw, "type") {
					continue
				}
				sameTarget := val(ow, "url") == val(nw, "url") && val(ow, "socket") == val(nw, "socket")
				if !sameTarget && strings.EqualFold(val(ow, "type"), "calendar") && val(nw, "url") == "" && val(ow, "url") != "" && val(ow, "socket") == val(nw, "socket") {
					sameTarget = val(ot, "label") == val(nt, "label") && val(ot, "label") != ""
				}
				if ok(i, j, sameTarget, val(ot, "label") == val(nt, "label")) {
					res[i], used[j] = ow, true
				}
			}
		}
	}
	pass(func(_, _ int, sameTarget, sameLabel bool) bool { return sameTarget && sameLabel })
	pass(func(_, _ int, sameTarget, _ bool) bool { return sameTarget })
	// URL edited in place.
	if len(oldTabs) == len(newTabs) {
		pass(func(i, j int, _, sameLabel bool) bool { return i == j && sameLabel })
	}
	return res
}

func itemASTKey(n *yaml.Node) string {
	if id := findMapValue(n, "id"); id != nil && id.Value != "" {
		return "id:" + id.Value
	}
	if name := findMapValue(n, "name"); name != nil && name.Value != "" {
		return "name:" + name.Value
	}
	return ""
}

func expandIncludes(dataDir, currentFile string, raw []byte, depth int, active map[string]bool, watched *[]string) ([]byte, error) {
	return expandIncludesWithOverrides(dataDir, currentFile, raw, depth, active, watched, nil)
}

func expandIncludesWithOverrides(dataDir, currentFile string, raw []byte, depth int, active map[string]bool, watched *[]string, overrides map[string][]byte) ([]byte, error) {
	if depth > MaxIncludeDepth {
		return nil, fmt.Errorf("include depth exceeded (%d)", MaxIncludeDepth)
	}
	absCur, err := filepath.Abs(currentFile)
	if err != nil {
		return nil, err
	}
	if active[absCur] {
		return nil, fmt.Errorf("include cycle detected at %s", filepath.Base(currentFile))
	}
	active[absCur] = true
	defer delete(active, absCur)

	absRoot, _ := filepath.Abs(dataDir)
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	var out []string
	for _, line := range lines {
		m := includeLineRe.FindStringSubmatch(line)
		if m == nil {
			out = append(out, line)
			continue
		}
		prefix := m[1] + m[2]
		relPath := strings.Trim(strings.TrimSpace(m[3]), `"'`)
		joined := filepath.Clean(filepath.Join(filepath.Dir(absCur), relPath))
		if err := isAllowedIncludePath(absRoot, joined); err != nil {
			return nil, fmt.Errorf("!include path %q %w", relPath, err)
		}
		absJoined, _ := filepath.Abs(joined)
		incBytes, hasOverride := overrides[absJoined]
		if !hasOverride {
			incBytes, err = os.ReadFile(joined)
			if err != nil {
				return nil, fmt.Errorf("!include %q: %w", relPath, err)
			}
		}
		*watched = append(*watched, joined)
		incExpanded, err := expandIncludesWithOverrides(dataDir, joined, incBytes, depth+1, active, watched, overrides)
		if err != nil {
			return nil, err
		}
		indent := leadingSpaces(line) + "  "
		if strings.TrimSpace(m[2]) == "" {
			// Sequence item `- !include: ...`
			indent = leadingSpaces(line) + "  "
		}
		out = append(out, strings.TrimRight(prefix, " \t"))
		for _, incLine := range strings.Split(strings.TrimRight(string(incExpanded), "\n"), "\n") {
			if strings.TrimSpace(incLine) == "" {
				out = append(out, "")
			} else {
				out = append(out, indent+incLine)
			}
		}
	}
	return []byte(strings.Join(out, "\n")), nil
}

func isAllowedIncludePath(absRoot, joined string) error {
	if !isWithinDir(absRoot, joined) {
		return errors.New("escapes data directory")
	}
	if evalRoot, err := filepath.EvalSymlinks(absRoot); err == nil {
		if evalJoined, err2 := filepath.EvalSymlinks(joined); err2 == nil {
			if !isWithinDir(evalRoot, evalJoined) {
				return errors.New("escapes data directory via symlink")
			}
		}
	}
	lowBase := strings.ToLower(filepath.Base(joined))
	ext := strings.ToLower(filepath.Ext(lowBase))
	if ext != ".yaml" && ext != ".yml" {
		return errors.New("must reference a .yaml or .yml file")
	}
	if lowBase == "secrets.yaml" || lowBase == "secrets.yml" || strings.HasPrefix(lowBase, "secrets.") ||
		strings.Contains(lowBase, "deck.db") || strings.HasSuffix(lowBase, ".bak") || strings.HasSuffix(lowBase, ".enc") {
		return errors.New("references restricted file")
	}
	return nil
}

func detectBoardIncludeFiles(dataDir string, rawMain []byte) map[string]string {
	out := map[string]string{}
	absRoot, _ := filepath.Abs(dataDir)
	inBoards := false
	boardsIndent := 0
	for _, line := range strings.Split(strings.ReplaceAll(string(rawMain), "\r\n", "\n"), "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		ind := len(leadingSpaces(line))
		if trim == "boards:" {
			inBoards = true
			boardsIndent = ind
			continue
		}
		if inBoards && ind <= boardsIndent {
			inBoards = false
		}
		if !inBoards {
			continue
		}
		m := includeLineRe.FindStringSubmatch(line)
		if m != nil && m[2] != "" {
			slug := strings.TrimSuffix(strings.TrimSpace(m[2]), ":")
			rel := strings.Trim(strings.TrimSpace(m[3]), `"'`)
			joined := filepath.Clean(filepath.Join(absRoot, rel))
			if isWithinDir(absRoot, joined) {
				relClean, err := filepath.Rel(absRoot, joined)
				if err == nil {
					out[slug] = filepath.ToSlash(relClean)
				}
			}
		}
	}
	return out
}

func leadingSpaces(s string) string {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return s[:i]
}

func isWithinDir(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func findMapValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

func ensureMapValue(mapping *yaml.Node, key string) *yaml.Node {
	if v := findMapValue(mapping, key); v != nil {
		return v
	}
	k := &yaml.Node{Kind: yaml.ScalarNode, Value: key}
	v := &yaml.Node{Kind: yaml.MappingNode}
	mapping.Content = append(mapping.Content, k, v)
	return v
}

func setMapValue(mapping *yaml.Node, key string, val *yaml.Node) {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			if val.HeadComment == "" {
				val.HeadComment = mapping.Content[i+1].HeadComment
			}
			mapping.Content[i+1] = val
			return
		}
	}
	mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, val)
}

func deleteMapKey(mapping *yaml.Node, key string) {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			mapping.Content = append(mapping.Content[:i], mapping.Content[i+2:]...)
			return
		}
	}
}

func toParseError(file string, err error) *ParseError {
	msg := err.Error()
	pe := &ParseError{File: file, Message: msg}
	var line int
	if _, scanErr := fmt.Sscanf(msg, "yaml: line %d:", &line); scanErr == nil {
		pe.Line = line
	}
	return pe
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".deck-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmpName, perm)
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func isFileReadOnly(path string) bool {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return true
	}
	_ = f.Close()
	return false
}

func isDirReadOnly(dir string) bool {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return true
	}
	f, err := os.CreateTemp(dir, ".deck-ro-*")
	if err != nil {
		return true
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return false
}
