package importer

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"go.yaml.in/yaml/v4"
	_ "modernc.org/sqlite"

	"deck/internal/config"
)

var anchorRe = regexp.MustCompile(`(?is)<a\b[^>]*href=["']([^"']+)["'][^>]*>([^<]+)</a>`)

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

	rows, err := db.Query(`SELECT title, url, COALESCE(icon, ''), COALESCE(appdescription, '') FROM items WHERE deleted_at IS NULL ORDER BY "order" ASC`)
	if err != nil {
		return nil, fmt.Errorf("read Heimdall items table: %w", err)
	}
	defer rows.Close()

	grp := config.GroupConfig{Name: "Heimdall Apps"}
	for rows.Next() {
		var title, href, icon, desc string
		if rows.Scan(&title, &href, &icon, &desc) == nil {
			grp.Items = append(grp.Items, config.ItemConfig{
				ID:          sanitizeKey(title),
				Name:        title,
				Href:        href,
				Icon:        icon,
				Description: desc,
			})
		}
	}
	cfg := &config.DeckConfig{Version: 1, Groups: []config.GroupConfig{grp}}
	return finalizeResult("heimdall", cfg, map[string]string{}, "", nil, nil)
}

// parseBookmarksHTML extracts links from standard Netscape browser bookmarks.html exports.
func parseBookmarksHTML(files map[string][]byte) (*Result, error) {
	var raw []byte
	for _, b := range files {
		raw = b
		break
	}
	matches := anchorRe.FindAllStringSubmatch(string(raw), 500)
	grp := config.GroupConfig{Name: "Bookmarks"}
	for i, m := range matches {
		grp.Items = append(grp.Items, config.ItemConfig{
			ID:   fmt.Sprintf("bm_%d_%s", i, sanitizeKey(m[2])),
			Name: m[2],
			Href: m[1],
		})
	}
	cfg := &config.DeckConfig{Version: 1, Groups: []config.GroupConfig{grp}}
	return finalizeResult("bookmarks", cfg, map[string]string{}, "", nil, nil)
}
