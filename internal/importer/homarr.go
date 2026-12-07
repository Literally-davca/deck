package importer

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"

	"deck/internal/config"
)

func parseHomarr(files map[string][]byte) (*Result, error) {
	for name, data := range files {
		if strings.HasSuffix(strings.ToLower(name), ".sqlite") || strings.HasSuffix(strings.ToLower(name), ".db") ||
			len(data) >= 16 && string(data[:16]) == "SQLite format 3\x00" {
			return parseHomarrSQLite(data)
		}
	}
	for name, data := range files {
		if strings.HasSuffix(strings.ToLower(name), ".json") {
			return parseHomarrV0JSON(data)
		}
	}
	return nil, errors.New("no Homarr JSON or SQLite database found in upload")
}

func parseHomarrV0JSON(raw []byte) (*Result, error) {
	var doc struct {
		ConfigProperties struct {
			Name string `json:"name"`
		} `json:"configProperties"`
		Categories []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"categories"`
		Apps []struct {
			ID         string `json:"id"`
			Name       string `json:"name"`
			URL        string `json:"url"`
			Appearance struct {
				IconURL string `json:"iconUrl"`
			} `json:"appearance"`
			Behaviour struct {
				ExternalURL string `json:"externalUrl"`
			} `json:"behaviour"`
			Area struct {
				Type       string `json:"type"`
				Properties struct {
					ID string `json:"id"`
				} `json:"properties"`
			} `json:"area"`
			Shape struct {
				Lg struct {
					Size struct {
						Width  int `json:"width"`
						Height int `json:"height"`
					} `json:"size"`
				} `json:"lg"`
			} `json:"shape"`
			Integration struct {
				Type string `json:"type"`
			} `json:"integration"`
		} `json:"apps"`
		Widgets []struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		} `json:"widgets"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse Homarr JSON: %w", err)
	}

	cfg := &config.DeckConfig{Version: 1, Title: doc.ConfigProperties.Name}
	catIdx := map[string]int{}
	for _, c := range doc.Categories {
		catIdx[c.ID] = len(cfg.Groups)
		cfg.Groups = append(cfg.Groups, config.GroupConfig{ID: c.ID, Name: c.Name})
	}
	defaultIdx := -1
	ensureDefault := func() int {
		if defaultIdx >= 0 {
			return defaultIdx
		}
		defaultIdx = len(cfg.Groups)
		cfg.Groups = append(cfg.Groups, config.GroupConfig{Name: "Apps"})
		return defaultIdx
	}

	var unsupported []string
	for _, app := range doc.Apps {
		href := app.Behaviour.ExternalURL
		if href == "" {
			href = app.URL
		}
		idx := -1
		if ci, ok := catIdx[app.Area.Properties.ID]; ok {
			idx = ci
		} else {
			idx = ensureDefault()
		}
		w := clampSpan(app.Shape.Lg.Size.Width, 3)
		h := clampSpan(app.Shape.Lg.Size.Height, 1)
		cfg.Groups[idx].Items = append(cfg.Groups[idx].Items, config.ItemConfig{
			ID:   sanitizeKey(app.Name),
			Name: app.Name,
			Href: href,
			Icon: app.Appearance.IconURL,
			W:    w,
			H:    h,
		})
		if app.Integration.Type != "" {
			unsupported = append(unsupported, app.Name+" integration ("+app.Integration.Type+")")
		}
	}
	for _, wd := range doc.Widgets {
		if wd.Type != "" {
			unsupported = append(unsupported, wd.Type)
		}
	}
	return finalizeResult("homarr-v0", cfg, map[string]string{}, "", unsupported, nil)
}

func parseHomarrSQLite(data []byte) (*Result, error) {
	tmp, err := os.CreateTemp("", "deck-homarr-*.sqlite")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	_ = tmp.Close()

	dsn := fmt.Sprintf("file:%s?mode=ro&immutable=1", filepath.ToSlash(tmpPath))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	cfg := &config.DeckConfig{Version: 1, Boards: map[string]*config.BoardSpec{}}
	secrets := map[string]string{}
	var unsupported, warnings []string

	// Load boards (v1/v2 schema: board(id, name, is_public, ...)).
	bRows, err := db.Query(`SELECT id, name FROM board`)
	if err != nil {
		return nil, fmt.Errorf("read Homarr board table: %w", err)
	}
	boardNames := map[string]string{}
	for bRows.Next() {
		var id, name string
		if bRows.Scan(&id, &name) == nil {
			slug := sanitizeKey(name)
			boardNames[id] = slug
			cfg.Boards[slug] = &config.BoardSpec{Slug: slug, Title: name}
			cfg.BoardOrder = append(cfg.BoardOrder, slug)
		}
	}
	_ = bRows.Close()

	// Load sections -> groups per board.
	secToGroup := map[string]struct {
		boardSlug string
		name      string
	}{}
	sRows, err := db.Query(`SELECT id, board_id, COALESCE(name, 'General') FROM section`)
	if err == nil {
		for sRows.Next() {
			var sid, bid, name string
			if sRows.Scan(&sid, &bid, &name) == nil {
				bs := boardNames[bid]
				if bs == "" {
					bs = "main"
				}
				secToGroup[sid] = struct {
					boardSlug string
					name      string
				}{boardSlug: bs, name: name}
			}
		}
		_ = sRows.Close()
	}

	// Load items joined with item_layout & options.
	itemRows, err := db.Query(`
		SELECT i.id, i.board_id, i.kind, COALESCE(i.options, ''), COALESCE(il.section_id, ''), COALESCE(il.width, 3), COALESCE(il.height, 1)
		FROM item i
		LEFT JOIN item_layout il ON il.item_id = i.id
	`)
	if err == nil {
		boardGroups := map[string]map[string]*config.GroupConfig{}
		for itemRows.Next() {
			var id, bid, kind, optsJSON, secID string
			var w, h int
			if itemRows.Scan(&id, &bid, &kind, &optsJSON, &secID, &w, &h) != nil {
				continue
			}
			bs := boardNames[bid]
			if bs == "" {
				continue
			}
			gName := "Apps"
			if sg, ok := secToGroup[secID]; ok && sg.name != "" {
				gName = sg.name
			}
			if boardGroups[bs] == nil {
				boardGroups[bs] = map[string]*config.GroupConfig{}
			}
			grp := boardGroups[bs][gName]
			if grp == nil {
				grp = &config.GroupConfig{Name: gName}
				boardGroups[bs][gName] = grp
			}

			var opts map[string]any
			_ = json.Unmarshal([]byte(optsJSON), &opts)
			name := strAny(opts["name"])
			if name == "" {
				name = kind
			}
			it := config.ItemConfig{
				ID:   sanitizeKey(name + "_" + id[:minInt(4, len(id))]),
				Name: name,
				Href: strAny(opts["href"]),
				Icon: strAny(opts["iconUrl"]),
				W:    clampSpan(w, 3),
				H:    clampSpan(h, 1),
			}
			if kind != "app" && kind != "bookmark" {
				unsupported = append(unsupported, fmt.Sprintf("%s (%s)", name, kind))
			}
			grp.Items = append(grp.Items, it)
		}
		_ = itemRows.Close()
		for bs, gMap := range boardGroups {
			if cfg.Boards[bs] != nil {
				for _, g := range gMap {
					cfg.Boards[bs].Groups = append(cfg.Boards[bs].Groups, *g)
				}
			}
		}
	}

	// Detect encrypted integrations so user receives clean ${secret:...} placeholders.
	intRows, err := db.Query(`SELECT name, kind FROM integration`)
	if err == nil {
		for intRows.Next() {
			var name, kind string
			if intRows.Scan(&name, &kind) == nil {
				keyName := sanitizeKey(name + "_" + kind + "_secret")
				secrets[keyName] = ""
				warnings = append(warnings, fmt.Sprintf("Homarr integration %q (%s) secret is encrypted; fill ${secret:%s} in secrets.yaml", name, kind, keyName))
			}
		}
		_ = intRows.Close()
	}

	return finalizeResult("homarr-sqlite", cfg, secrets, "", unsupported, warnings)
}

func clampSpan(v, def int) int {
	if v <= 0 {
		return def
	}
	if v > 12 {
		return 12
	}
	return v
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
