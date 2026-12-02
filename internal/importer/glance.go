package importer

import (
	"fmt"
	"strings"

	"go.yaml.in/yaml/v4"

	"deck/internal/config"
)

func parseGlance(files map[string][]byte) (*Result, error) {
	var raw []byte
	for _, data := range files {
		raw = data
		break
	}
	var doc struct {
		Pages []struct {
			Name    string `yaml:"name"`
			Columns []struct {
				Widgets []map[string]any `yaml:"widgets"`
			} `yaml:"columns"`
		} `yaml:"pages"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse glance.yml: %w", err)
	}

	cfg := &config.DeckConfig{Version: 1, Boards: map[string]*config.BoardSpec{}}
	var unsupported []string

	for _, pg := range doc.Pages {
		slug := sanitizeKey(pg.Name)
		if slug == "item" {
			slug = "main"
		}
		brd := &config.BoardSpec{Slug: slug, Title: pg.Name}
		for ci, col := range pg.Columns {
			grp := config.GroupConfig{Name: fmt.Sprintf("Column %d", ci+1)}
			for wi, wm := range col.Widgets {
				wType := strings.ToLower(strAny(wm["type"]))
				title := strAny(wm["title"])
				if title == "" {
					title = wType
				}
				switch wType {
				case "bookmarks":
					if groups, ok := wm["groups"].([]any); ok {
						for _, gRaw := range groups {
							gm, _ := gRaw.(map[string]any)
							bg := config.GroupConfig{Name: strAny(gm["title"])}
							if bg.Name == "" {
								bg.Name = "Bookmarks"
							}
							if links, ok := gm["links"].([]any); ok {
								for _, lRaw := range links {
									lm, _ := lRaw.(map[string]any)
									bg.Items = append(bg.Items, config.ItemConfig{
										ID:   sanitizeKey(strAny(lm["title"])),
										Name: strAny(lm["title"]),
										Href: strAny(lm["url"]),
										Icon: strAny(lm["icon"]),
									})
								}
							}
							brd.Groups = append(brd.Groups, bg)
						}
					}
				case "monitor":
					if sites, ok := wm["sites"].([]any); ok {
						for _, sRaw := range sites {
							sm, _ := sRaw.(map[string]any)
							grp.Items = append(grp.Items, config.ItemConfig{
								ID:   sanitizeKey(strAny(sm["title"])),
								Name: strAny(sm["title"]),
								Href: strAny(sm["url"]),
								Icon: strAny(sm["icon"]),
								Ping: strAny(sm["url"]),
							})
						}
					}
				case "server-stats", "docker-containers", "rss", "releases", "weather", "calendar", "search":
					grp.Items = append(grp.Items, config.ItemConfig{
						ID:   sanitizeKey(fmt.Sprintf("%s_%d", wType, wi)),
						Name: title,
						W:    4,
						H:    2,
						Widget: &config.WidgetConfig{
							Type:    wType,
							Options: wm,
						},
					})
				default:
					if wType != "" {
						unsupported = append(unsupported, fmt.Sprintf("%s (%s)", title, wType))
					}
				}
			}
			if len(grp.Items) > 0 {
				brd.Groups = append(brd.Groups, grp)
			}
		}
		cfg.Boards[slug] = brd
		cfg.BoardOrder = append(cfg.BoardOrder, slug)
	}
	if len(cfg.Boards) == 1 {
		for _, b := range cfg.Boards {
			cfg.Title = b.Title
			cfg.Groups = b.Groups
		}
		cfg.Boards = nil
		cfg.BoardOrder = nil
	}
	return finalizeResult("glance", cfg, map[string]string{}, "", unsupported, nil)
}
