package importer

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"

	"deck/internal/config"
)

const (
	MaxUploadBytes     = 25 * 1024 * 1024 // 25 MiB upload limit
	MaxZipEntries      = 100
	MaxZipUncompressed = 50 * 1024 * 1024 // 50 MiB zip-bomb limit
)

var slugSanitizeRe = regexp.MustCompile(`[^a-z0-9_-]+`)

// Report summarizes dry-run findings before writing anything to disk.
type Report struct {
	Source           string   `json:"source"`
	DetectedBoards   int      `json:"detected_boards"`
	ImportedGroups   int      `json:"imported_groups"`
	ImportedItems    int      `json:"imported_items"`
	ExtractedSecrets []string `json:"extracted_secrets,omitempty"`
	MissingSecrets   []string `json:"missing_secrets,omitempty"`
	Unsupported      []string `json:"unsupported,omitempty"`
	Warnings         []string `json:"warnings,omitempty"`
	PreviewYAML      string   `json:"preview_yaml"`
}

// Result holds the parsed intermediate DeckConfig, extracted secrets, optional custom CSS, and Dry-Run report.
type Result struct {
	Config    *config.DeckConfig
	Secrets   map[string]string
	CustomCSS string
	Report    Report
}

// ParseUpload inspects raw uploaded bytes (filename + bytes) using the requested or auto-detected adapter.
func ParseUpload(sourceHint, filename string, raw []byte) (*Result, error) {
	if len(raw) == 0 {
		return nil, errors.New("uploaded file is empty")
	}
	if len(raw) > MaxUploadBytes {
		return nil, fmt.Errorf("upload exceeds %d MiB limit", MaxUploadBytes/(1024*1024))
	}

	files, err := unpackInput(filename, raw)
	if err != nil {
		return nil, err
	}
	src := strings.ToLower(strings.TrimSpace(sourceHint))
	if src == "" || src == "auto" {
		src = detectSource(filename, files)
	}

	switch src {
	case "homepage":
		return parseHomepage(files)
	case "homarr":
		return parseHomarr(files)
	case "glance":
		return parseGlance(files)
	case "dashy":
		return parseDashy(files)
	case "heimdall":
		return parseHeimdall(files)
	case "bookmarks":
		return parseBookmarksHTML(files)
	default:
		return nil, fmt.Errorf("could not detect supported dashboard format (%s)", src)
	}
}

// ApplyResult writes an imported Result onto mgr in either "merge" or "replace" mode.
func ApplyResult(mgr *config.Manager, res *Result, mode string) (*config.Snapshot, error) {
	if res == nil || res.Config == nil {
		return nil, errors.New("nothing to apply")
	}
	secrets, err := config.LoadSecrets(mgr.DataDir())
	if err != nil {
		return nil, err
	}

	if strings.EqualFold(mode, "replace") || !mgr.Exists() {
		for k, v := range res.Secrets {
			secrets.Keys[k] = v
		}
		yamlBytes, err := marshalWithComments(res.Config, res.Report.Unsupported)
		if err != nil {
			return nil, err
		}
		snap, err := mgr.ReplaceMainFiles(yamlBytes, secrets)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(res.CustomCSS) != "" {
			_ = os.WriteFile(filepath.Join(mgr.DataDir(), "custom.css"), []byte(res.CustomCSS), 0o640)
		}
		return snap, nil
	}

	// Merge mode: suffix colliding secret keys and append imported groups to main board.
	snap := mgr.Snapshot()
	if snap == nil || snap.Config == nil {
		return nil, config.ErrUninitialized
	}
	renameMap := map[string]string{}
	for k, v := range res.Secrets {
		targetKey := k
		if _, exists := secrets.Keys[targetKey]; exists {
			targetKey = k + "_imported"
			renameMap[k] = targetKey
		}
		secrets.Keys[targetKey] = v
	}
	if len(renameMap) > 0 {
		rewriteSecretRefs(res.Config, renameMap)
	}
	if err := config.SaveSecrets(mgr.DataDir(), secrets); err != nil {
		return nil, err
	}

	boards := snap.Config.EffectiveBoards()
	targetSlug := "main"
	if len(boards) > 0 {
		targetSlug = boards[0].Slug
	}
	mergedGroups := append([]config.GroupConfig(nil), boards[0].Groups...)
	importedGroups := res.Config.Groups
	if len(importedGroups) == 0 && len(res.Config.Boards) > 0 {
		for _, b := range res.Config.Boards {
			importedGroups = append(importedGroups, b.Groups...)
		}
	}
	// Deduplicate merged items against existing board items by ID or normalized href.
	seenIDs := map[string]bool{}
	seenHrefs := map[string]bool{}
	groupByName := map[string]int{}
	for gi, g := range mergedGroups {
		groupByName[strings.ToLower(strings.TrimSpace(g.Name))] = gi
		for _, it := range g.Items {
			if it.ID != "" {
				seenIDs[it.ID] = true
			}
			if h := strings.TrimRight(strings.ToLower(strings.TrimSpace(it.Href)), "/"); h != "" {
				seenHrefs[h] = true
			}
		}
	}
	for _, ig := range importedGroups {
		var freshItems []config.ItemConfig
		for _, it := range ig.Items {
			hk := strings.TrimRight(strings.ToLower(strings.TrimSpace(it.Href)), "/")
			if (it.ID != "" && seenIDs[it.ID]) || (hk != "" && seenHrefs[hk]) {
				continue
			}
			if it.ID != "" {
				seenIDs[it.ID] = true
			}
			if hk != "" {
				seenHrefs[hk] = true
			}
			freshItems = append(freshItems, it)
		}
		if len(freshItems) == 0 {
			continue
		}
		gk := strings.ToLower(strings.TrimSpace(ig.Name))
		if existingIdx, ok := groupByName[gk]; ok {
			mergedGroups[existingIdx].Items = append(mergedGroups[existingIdx].Items, freshItems...)
		} else {
			ig.Items = freshItems
			groupByName[gk] = len(mergedGroups)
			mergedGroups = append(mergedGroups, ig)
		}
	}
	return mgr.ApplyBoardGroups(targetSlug, snap.Revision, mergedGroups)
}

func unpackInput(filename string, raw []byte) (map[string][]byte, error) {
	ext := strings.ToLower(filepath.Ext(filename))
	if ext != ".zip" {
		base := filepath.Base(filename)
		if base == "." || base == "/" || base == "" {
			base = "config.yaml"
		}
		return map[string][]byte{base: raw}, nil
	}

	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, fmt.Errorf("invalid zip archive: %w", err)
	}
	if len(zr.File) > MaxZipEntries {
		return nil, fmt.Errorf("zip exceeds %d file entries limit", MaxZipEntries)
	}
	files := map[string][]byte{}
	var total int64
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		clean := filepath.ToSlash(filepath.Clean(f.Name))
		if strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") || strings.ContainsRune(clean, ':') {
			return nil, fmt.Errorf("unsafe zip entry path %q", f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(rc, MaxZipUncompressed-total+1))
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
		total += int64(len(data))
		if total > MaxZipUncompressed {
			return nil, errors.New("zip archive exceeds 50 MiB uncompressed limit")
		}
		files[filepath.Base(clean)] = data
	}
	return files, nil
}

func detectSource(filename string, files map[string][]byte) string {
	lowName := strings.ToLower(filename)
	for k, data := range files {
		lk := strings.ToLower(k)
		switch {
		case lk == "services.yaml" || lk == "bookmarks.yaml" || lk == "settings.yaml" || lk == "widgets.yaml":
			return "homepage"
		case strings.HasSuffix(lk, ".sqlite") || strings.HasSuffix(lk, ".db") || bytes.HasPrefix(data, []byte("SQLite format 3\x00")):
			if strings.Contains(lk, "app") || strings.Contains(lowName, "heimdall") {
				return "heimdall"
			}
			return "homarr"
		case lk == "glance.yml" || lk == "glance.yaml" || bytes.Contains(data, []byte("pages:")):
			return "glance"
		case lk == "conf.yml" || bytes.Contains(data, []byte("pageInfo:")):
			return "dashy"
		case strings.HasSuffix(lk, ".html") || bytes.Contains(data, []byte("NETSCAPE-Bookmark-file")):
			return "bookmarks"
		case strings.HasSuffix(lk, ".json") || bytes.Contains(data, []byte(`"wrappers"`)) || bytes.Contains(data, []byte(`"apps"`)):
			return "homarr"
		}
	}
	return "unknown"
}

func marshalWithComments(cfg *config.DeckConfig, unsupported []string) ([]byte, error) {
	b, err := yaml.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	var head strings.Builder
	head.WriteString("# Imported into Deck\n")
	head.WriteString(config.BoardYAMLDocsComment)
	for _, u := range unsupported {
		head.WriteString("# imported: unsupported widget " + u + "\n")
	}
	return append([]byte(head.String()), b...), nil
}

func rewriteSecretRefs(cfg *config.DeckConfig, renameMap map[string]string) {
	rewrite := func(s string) string {
		for oldK, newK := range renameMap {
			s = strings.ReplaceAll(s, "${secret:"+oldK+"}", "${secret:"+newK+"}")
		}
		return s
	}
	for gi := range cfg.Groups {
		for ii := range cfg.Groups[gi].Items {
			if w := cfg.Groups[gi].Items[ii].Widget; w != nil {
				w.APIKey = rewrite(w.APIKey)
				w.Password = rewrite(w.Password)
				w.Token = rewrite(w.Token)
			}
		}
	}
}

func sanitizeKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = slugSanitizeRe.ReplaceAllString(s, "_")
	s = strings.Trim(s, "_")
	if s == "" {
		return "item"
	}
	return s
}

func sanitizeItemsHref(items []config.ItemConfig, warnings *[]string) {
	for i := range items {
		if items[i].Href != "" && !config.IsSafeHref(items[i].Href) {
			*warnings = append(*warnings, fmt.Sprintf("stripped unsafe href on imported item %q", items[i].Name))
			items[i].Href = ""
		}
	}
}

func finalizeResult(src string, cfg *config.DeckConfig, secrets map[string]string, customCSS string, unsupported, warnings []string) (*Result, error) {
	if cfg.Version == 0 {
		cfg.Version = 1
	}
	if cfg.Theme.Preset == "" {
		cfg.Theme.Preset = "calm"
	}
	if cfg.Auth.Mode == "" {
		cfg.Auth.Mode = "edit-only"
	}
	sanitizeItemsHref(cfg.Items, &warnings)
	for gi := range cfg.Groups {
		sanitizeItemsHref(cfg.Groups[gi].Items, &warnings)
	}
	for _, brd := range cfg.Boards {
		if brd == nil {
			continue
		}
		sanitizeItemsHref(brd.Items, &warnings)
		for gi := range brd.Groups {
			sanitizeItemsHref(brd.Groups[gi].Items, &warnings)
		}
	}
	b, err := marshalWithComments(cfg, unsupported)
	if err != nil {
		return nil, err
	}
	var secNames []string
	for k := range secrets {
		secNames = append(secNames, k)
	}
	boards := cfg.EffectiveBoards()
	groupCount, itemCount := 0, 0
	for _, brd := range boards {
		groupCount += len(brd.Groups)
		for _, g := range brd.Groups {
			itemCount += len(g.Items)
		}
	}
	return &Result{
		Config:    cfg,
		Secrets:   secrets,
		CustomCSS: customCSS,
		Report: Report{
			Source:           src,
			DetectedBoards:   len(boards),
			ImportedGroups:   groupCount,
			ImportedItems:    itemCount,
			ExtractedSecrets: secNames,
			Unsupported:      unsupported,
			Warnings:         warnings,
			PreviewYAML:      string(b),
		},
	}, nil
}
