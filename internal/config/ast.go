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

const MaxIncludeDepth = 20

var (
	ErrUninitialized    = errors.New("deck.yaml does not exist yet")
	ErrRevisionConflict = errors.New("config changed on disk since edit started")
	ErrReadOnlyConfig   = errors.New("configuration directory or file is read-only")
	includeLineRe       = regexp.MustCompile(`^([ \t]*(?:-\s+)?)([A-Za-z0-9_.-]+:[ \t]*)?!include:[ \t]*(.+?)[ \t]*$`)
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

// Manager manages deck.yaml, !include: files, AST mutations, and active snapshots.
type Manager struct {
	mu           sync.RWMutex
	dataDir      string
	snap         *Snapshot
	prevRawFiles map[string][]byte // single-step undo snapshot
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
	header := "# Deck configuration - visual edits and manual YAML stay in lossless sync.\n"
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
	})
}

// BoardMetaUpdate defines editable board-level dimensions, visibility, and metadata.
type BoardMetaUpdate struct {
	Title       string
	Cols        int
	MaxWidth    string
	RowHeightPx int
	Rows        int
	Kiosk       bool
	ViewAccess  []string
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
		// Migrate legacy single-board top-level groups/items into boards.main so no tiles are lost.
		if len(snap.Config.Boards) == 0 {
			legacyGroups := findMapValue(root, "groups")
			legacyItems := findMapValue(root, "items")
			if legacyGroups != nil || legacyItems != nil {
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
				if legacyItems != nil {
					setMapValue(mDoc.Content[0], "items", legacyItems)
					deleteMapKey(root, "items")
				}
				if legacyGroups != nil {
					setMapValue(mDoc.Content[0], "groups", legacyGroups)
					deleteMapKey(root, "groups")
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
		return nil
	})
}

// UpdateBoardMeta updates board dimensions, title, kiosk flag, and access without altering groups/items.
func (m *Manager) UpdateBoardMeta(baseRev, boardSlug string, meta BoardMetaUpdate) (*Snapshot, error) {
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
		var targetNode *yaml.Node
		if isIncludeBoard || len(snap.Config.Boards) == 0 {
			if isIncludeBoard {
				targetNode = root
			} else {
				targetNode = root
			}
		} else {
			boardsNode := ensureMapValue(root, "boards")
			targetNode = ensureMapValue(boardsNode, boardSlug)
		}
		if strings.TrimSpace(meta.Title) != "" {
			setOptionalStr(targetNode, "title", meta.Title)
		}
		setOptionalInt(targetNode, "cols", meta.Cols)
		setOptionalStr(targetNode, "max_width", meta.MaxWidth)
		setOptionalInt(targetNode, "row_height_px", meta.RowHeightPx)
		setOptionalInt(targetNode, "rows", meta.Rows)

		if isIncludeBoard || len(snap.Config.Boards) > 0 {
			if meta.Kiosk {
				setMapValue(targetNode, "kiosk", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
			} else {
				deleteMapKey(targetNode, "kiosk")
			}
			if len(meta.ViewAccess) > 0 {
				ab, err := yaml.Marshal(meta.ViewAccess)
				if err == nil {
					var aDoc yaml.Node
					if yaml.Unmarshal(ab, &aDoc) == nil && len(aDoc.Content) > 0 {
						accNode := ensureMapValue(targetNode, "access")
						setMapValue(accNode, "view", aDoc.Content[0])
					}
				}
			}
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

// SaveRawYAML validates and atomically writes raw YAML text to the board's owning file (or deck.yaml).
func (m *Manager) SaveRawYAML(boardSlug, baseRev, rawYAML string) (*Snapshot, error) {
	snap := m.Snapshot()
	if snap != nil && snap.ReadOnly {
		return nil, ErrReadOnlyConfig
	}
	if snap != nil && baseRev != "" && snap.Revision != baseRev {
		return nil, ErrRevisionConflict
	}
	targetFile := m.MainPath()
	if snap != nil {
		if rel, ok := snap.BoardFiles[boardSlug]; ok && rel != "" {
			targetFile = filepath.Join(m.dataDir, rel)
		}
	}

	// Validate syntax before touching disk.
	var testDoc yaml.Node
	if err := yaml.Unmarshal([]byte(rawYAML), &testDoc); err != nil {
		return nil, toParseError(filepath.Base(targetFile), err)
	}

	prev, _ := os.ReadFile(targetFile)
	if err := atomicWriteFile(targetFile, []byte(rawYAML), 0o640); err != nil {
		return nil, err
	}
	newSnap, err := m.Load()
	if err != nil {
		// Roll back invalid full-config write cleanly.
		if prev != nil {
			_ = atomicWriteFile(targetFile, prev, 0o640)
			_, _ = m.Load()
		}
		return nil, err
	}
	m.mu.Lock()
	m.prevRawFiles = map[string][]byte{targetFile: prev}
	m.mu.Unlock()
	return newSnap, nil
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
	return string(b), rel, nil
}

// UndoLastSave restores the previous file bytes saved by the last mutation.
func (m *Manager) UndoLastSave() (*Snapshot, error) {
	m.mu.Lock()
	prev := m.prevRawFiles
	m.prevRawFiles = nil
	m.mu.Unlock()
	if len(prev) == 0 {
		return nil, errors.New("nothing to undo")
	}
	for path, data := range prev {
		if err := atomicWriteFile(path, data, 0o640); err != nil {
			return nil, err
		}
	}
	return m.Load()
}

// ReplaceMainFiles atomically backs up existing deck.yaml/secrets.yaml and writes new content.
func (m *Manager) ReplaceMainFiles(deckYAML []byte, secrets *Secrets) (*Snapshot, error) {
	if err := os.MkdirAll(m.dataDir, 0o750); err != nil {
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
	return m.Load()
}

func (m *Manager) mutateFile(targetFile, baseRev string, fn func(root *yaml.Node) error) (*Snapshot, error) {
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

	if err := atomicWriteFile(targetFile, out.Bytes(), 0o640); err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.prevRawFiles = map[string][]byte{targetFile: raw}
	m.mu.Unlock()
	return m.Load()
}

// preserveGroupItemMetadata carries over AST comments and raw secret placeholder scalars
// (e.g. ${ENV_VAR}, ${secret:key}) when groups/items are re-ordered or resized from the UI.
func preserveGroupItemMetadata(oldGroups, newGroups *yaml.Node, cleared map[string]map[string]bool) {
	if oldGroups == nil || newGroups == nil || oldGroups.Kind != yaml.SequenceNode || newGroups.Kind != yaml.SequenceNode {
		return
	}
	oldByKey := map[string]*yaml.Node{}
	for _, gn := range oldGroups.Content {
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
		items := findMapValue(gn, "items")
		if items == nil || items.Kind != yaml.SequenceNode {
			continue
		}
		for _, it := range items.Content {
			preserveItemNode(oldByKey, it, cleared)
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
		return
	}
	if it.HeadComment == "" {
		it.HeadComment = oldIt.HeadComment
	}
	if it.LineComment == "" {
		it.LineComment = oldIt.LineComment
	}
	idNode := findMapValue(it, "id")
	itemClearKey := ""
	if idNode != nil {
		itemClearKey = idNode.Value
	}
	if oldW := findMapValue(oldIt, "widget"); oldW != nil {
		if newW := findMapValue(it, "widget"); newW != nil {
			for _, secretField := range []string{"api_key", "username", "password", "token", "headers"} {
				if cleared != nil && itemClearKey != "" && cleared[itemClearKey][secretField] {
					continue
				}
				if ov := findMapValue(oldW, secretField); ov != nil && findMapValue(newW, secretField) == nil {
					setMapValue(newW, secretField, ov)
				}
			}
			// Preserve nested tab widget secrets on `type: tabs`.
			if oldTabs := findMapValue(oldW, "tabs"); oldTabs != nil && oldTabs.Kind == yaml.SequenceNode {
				if newTabs := findMapValue(newW, "tabs"); newTabs != nil && newTabs.Kind == yaml.SequenceNode {
					for i := 0; i < len(newTabs.Content) && i < len(oldTabs.Content); i++ {
						otw := findMapValue(oldTabs.Content[i], "widget")
						ntw := findMapValue(newTabs.Content[i], "widget")
						if otw != nil && ntw != nil {
							for _, sf := range []string{"api_key", "username", "password", "token", "headers"} {
								if ov := findMapValue(otw, sf); ov != nil && findMapValue(ntw, sf) == nil {
									setMapValue(ntw, sf, ov)
								}
							}
						}
					}
				}
			}
		}
	}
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
		if !isWithinDir(absRoot, joined) {
			return nil, fmt.Errorf("!include path %q escapes data directory", relPath)
		}
		incBytes, err := os.ReadFile(joined)
		if err != nil {
			return nil, fmt.Errorf("!include %q: %w", relPath, err)
		}
		*watched = append(*watched, joined)
		incExpanded, err := expandIncludes(dataDir, joined, incBytes, depth+1, active, watched)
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
