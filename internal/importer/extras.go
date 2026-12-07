package importer

import (
	"database/sql"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"
	_ "modernc.org/sqlite"

	"deck/internal/config"
)

var (
	bookmarkTagRe = regexp.MustCompile(`(?is)<h3\b[^>]*>(.*?)</h3>|<a\b[^>]*href=["']([^"']+)["'][^>]*>(.*?)</a>|<dl\b|</dl\b`)
	stripHTMLRe   = regexp.MustCompile(`<[^>]+>`)
)

// parseDashy converts Dashy conf.yml sections and items into Deck groups.
func parseDashy(files map[string][]byte) (*Result, error) {
	var raw []byte
	for _, b := range files {
		raw = b
		break
	}
	var doc struct {
		PageInfo struct {
			Title string `yaml:"title"`
		} `yaml:"pageInfo"`
		Sections []struct {
			Name  string `yaml:"name"`
			Items []struct {
				Title       string `yaml:"title"`
				Description string `yaml:"description"`
				Icon        string `yaml:"icon"`
				URL         string `yaml:"url"`
			} `yaml:"items"`
		} `yaml:"sections"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse Dashy conf.yml: %w", err)
	}
	cfg := &config.DeckConfig{Version: 1, Title: doc.PageInfo.Title}
	for _, sec := range doc.Sections {
		grp := config.GroupConfig{Name: sec.Name}
		for _, it := range sec.Items {
			grp.Items = append(grp.Items, config.ItemConfig{
				ID:          sanitizeKey(sec.Name + "_" + it.Title),
				Name:        it.Title,
				Href:        it.URL,
				Icon:        it.Icon,
				Description: it.Description,
			})
		}
		cfg.Groups = append(cfg.Groups, grp)
	}
	return finalizeResult("dashy", cfg, map[string]string{}, "", nil, nil)
}

// parseHeimdall reads Heimdall's app.sqlite items table in read-only mode.
func parseHeimdall(files map[string][]byte) (*Result, error) {
	var raw []byte
	for _, b := range files {
		raw = b
		break
	}
	tmp, err := os.CreateTemp("", "deck-heimdall-*.sqlite")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	_ = tmp.Close()

	db, err := sql.Open("sqlite", fmt.Sprintf("file:%s?mode=ro&immutable=1", filepath.ToSlash(tmpPath)))
	if err != nil {
		return nil, err
	}
	defer db.Close()

	rows, err := db.Query(`SELECT title, url, COALESCE(icon, ''), COALESCE(appdescription, ''), COALESCE(type, 0) FROM items WHERE deleted_at IS NULL ORDER BY "order" ASC`)
	hasType := true
	if err != nil {
		hasType = false
		rows, err = db.Query(`SELECT title, url, COALESCE(icon, ''), COALESCE(appdescription, '') FROM items WHERE deleted_at IS NULL ORDER BY "order" ASC`)
	}
	if err != nil {
		return nil, fmt.Errorf("read Heimdall items table: %w", err)
	}
	defer rows.Close()

	grp := config.GroupConfig{Name: "Heimdall Apps"}
	for rows.Next() {
		var title, href, icon, desc string
		var itemType int
		var scanErr error
		if hasType {
			scanErr = rows.Scan(&title, &href, &icon, &desc, &itemType)
		} else {
			scanErr = rows.Scan(&title, &href, &icon, &desc)
		}
		if scanErr != nil || itemType != 0 || strings.TrimSpace(href) == "" {
			continue
		}
		normIcon := strings.TrimSpace(icon)
		if strings.Contains(normIcon, "/") || strings.Contains(normIcon, `\`) {
			normIcon = filepath.Base(filepath.FromSlash(normIcon))
		}
		grp.Items = append(grp.Items, config.ItemConfig{
			ID:          sanitizeKey(html.UnescapeString(title)),
			Name:        html.UnescapeString(title),
			Href:        strings.TrimSpace(href),
			Icon:        normIcon,
			Description: html.UnescapeString(desc),
		})
	}
	cfg := &config.DeckConfig{Version: 1, Groups: []config.GroupConfig{grp}}
	return finalizeResult("heimdall", cfg, map[string]string{}, "", nil, nil)
}

// parseBookmarksHTML extracts folder hierarchy and links from Netscape browser bookmarks.html exports.
func parseBookmarksHTML(files map[string][]byte) (*Result, error) {
	const maxBookmarkItems = 25000
	var raw []byte
	for _, b := range files {
		raw = b
		break
	}
	tokens := bookmarkTagRe.FindAllStringSubmatch(string(raw), -1)
	var groups []config.GroupConfig
	groupIndex := map[string]int{}
	ensureGroup := func(name string) int {
		if idx, ok := groupIndex[name]; ok {
			return idx
		}
		idx := len(groups)
		groupIndex[name] = idx
		groups = append(groups, config.GroupConfig{Name: name})
		return idx
	}

	stack := []string{"Bookmarks"}
	pendingFolder := ""
	count := 0
	var warnings []string
	truncated := false
	for _, m := range tokens {
		tag := strings.ToLower(m[0])
		switch {
		case strings.HasPrefix(tag, "<h3"):
			folderName := strings.TrimSpace(html.UnescapeString(stripHTMLRe.ReplaceAllString(m[1], "")))
			if folderName != "" {
				pendingFolder = folderName
			}
		case strings.HasPrefix(tag, "<dl"):
			if pendingFolder != "" {
				stack = append(stack, pendingFolder)
				pendingFolder = ""
			} else if len(stack) > 0 {
				stack = append(stack, stack[len(stack)-1])
			}
		case strings.HasPrefix(tag, "</dl"):
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			pendingFolder = ""
		default:
			href := strings.TrimSpace(html.UnescapeString(m[2]))
			title := strings.TrimSpace(html.UnescapeString(stripHTMLRe.ReplaceAllString(m[3], "")))
			if href == "" || title == "" {
				continue
			}
			if count >= maxBookmarkItems {
				truncated = true
				continue
			}
			folder := "Bookmarks"
			if len(stack) > 0 {
				folder = stack[len(stack)-1]
			}
			gi := ensureGroup(folder)
			groups[gi].Items = append(groups[gi].Items, config.ItemConfig{
				ID:   fmt.Sprintf("bm_%d_%s", count, sanitizeKey(title)),
				Name: title,
				Href: href,
			})
			count++
		}
	}
	if truncated {
		warnings = append(warnings, fmt.Sprintf("Bookmarks file exceeded %d items; remaining links were omitted", maxBookmarkItems))
	}
	if len(groups) == 0 {
		groups = []config.GroupConfig{{Name: "Bookmarks"}}
	}
	cfg := &config.DeckConfig{Version: 1, Groups: groups}
	return finalizeResult("bookmarks", cfg, map[string]string{}, "", warnings, nil)
}
