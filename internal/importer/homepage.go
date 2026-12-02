package importer

import (
	"fmt"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"

	"deck/internal/config"
)

var (
	hpVarRe  = regexp.MustCompile(`\{\{HOMEPAGE_VAR_([A-Za-z0-9_]+)\}\}`)
	hpFileRe = regexp.MustCompile(`\{\{HOMEPAGE_FILE_([A-Za-z0-9_]+)\}\}`)
)

var supportedHomepageWidgets = map[string]bool{
	"pihole": true, "adguard": true, "uptimekuma": true,
	"sonarr": true, "radarr": true, "jellyfin": true, "plex": true, "prometheus": true,
}

func parseHomepage(files map[string][]byte) (*Result, error) {
	cfg := &config.DeckConfig{Version: 1}
	secrets := map[string]string{}
	var unsupported, warnings []string

	if raw, ok := files["settings.yaml"]; ok {
		var s struct {
			Title string `yaml:"title"`
			Theme string `yaml:"theme"`
		}
		if yaml.Unmarshal(raw, &s) == nil {
			cfg.Title = s.Title
			if s.Theme == "light" || s.Theme == "dark" {
				cfg.Theme.Mode = s.Theme
			}
		}
	}

	if raw, ok := files["services.yaml"]; ok {
		// Homepage services.yaml is a list of single-key maps: - GroupName: [ { ServiceName: { ... } } ]
		var root []map[string][]map[string]map[string]any
		if err := yaml.Unmarshal(raw, &root); err != nil {
			return nil, fmt.Errorf("parse services.yaml: %w", err)
		}
		for _, grpMap := range root {
			for gName, svcList := range grpMap {
				grp := config.GroupConfig{Name: gName}
				for _, svcMap := range svcList {
					for sName, props := range svcMap {
						it := config.ItemConfig{
							ID:          sanitizeKey(gName + "_" + sName),
							Name:        sName,
							Href:        convertHomepageVars(strAny(props["href"]), &warnings),
							Icon:        strAny(props["icon"]),
							Description: strAny(props["description"]),
							Container:   strAny(props["container"]),
							Ping:        strAny(props["ping"]),
						}
						if wm, ok := props["widget"].(map[string]any); ok {
							wType := strings.ToLower(strAny(wm["type"]))
							wURL := convertHomepageVars(strAny(wm["url"]), &warnings)
							if supportedHomepageWidgets[wType] {
								wc := &config.WidgetConfig{Type: wType, URL: wURL}
								extractHomepageCreds(it.ID, wm, wc, secrets, &warnings)
								it.Widget = wc
							} else if wType != "" {
								unsupported = append(unsupported, fmt.Sprintf("%s (%s)", sName, wType))
								if it.Description == "" {
									it.Description = "imported: unsupported widget " + wType
								}
							}
						}
						grp.Items = append(grp.Items, it)
					}
				}
				cfg.Groups = append(cfg.Groups, grp)
			}
		}
	}

	if raw, ok := files["bookmarks.yaml"]; ok {
		var bRoot []map[string][]map[string][]map[string]any
		if yaml.Unmarshal(raw, &bRoot) == nil {
			for _, bmGrp := range bRoot {
				for gName, entries := range bmGrp {
					grp := config.GroupConfig{Name: gName}
					for _, entry := range entries {
						for bName, links := range entry {
							for _, ln := range links {
								grp.Items = append(grp.Items, config.ItemConfig{
									ID:   sanitizeKey(gName + "_" + bName),
									Name: bName,
									Href: strAny(ln["href"]),
									Icon: strAny(ln["abbr"]),
								})
							}
						}
					}
					cfg.Groups = append(cfg.Groups, grp)
				}
			}
		}
	}

	customCSS := string(files["custom.css"])
	return finalizeResult("homepage", cfg, secrets, customCSS, unsupported, warnings)
}

func extractHomepageCreds(itemID string, wm map[string]any, wc *config.WidgetConfig, secrets map[string]string, warnings *[]string) {
	if rawKey := strAny(wm["key"]); rawKey != "" {
		wc.APIKey = storeOrConvertSecret(itemID+"_api_key", rawKey, secrets, warnings)
	}
	if rawUser := strAny(wm["username"]); rawUser != "" {
		wc.Username = storeOrConvertSecret(itemID+"_user", rawUser, secrets, warnings)
	}
	if rawPass := strAny(wm["password"]); rawPass != "" {
		wc.Password = storeOrConvertSecret(itemID+"_pass", rawPass, secrets, warnings)
	}
}

func storeOrConvertSecret(secretName, raw string, secrets map[string]string, warnings *[]string) string {
	converted := convertHomepageVars(raw, warnings)
	if strings.Contains(converted, "${") {
		return converted
	}
	secrets[secretName] = converted
	return "${secret:" + secretName + "}"
}

func convertHomepageVars(s string, warnings *[]string) string {
	s = hpVarRe.ReplaceAllString(s, `${$1}`)
	s = hpFileRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := hpFileRe.FindStringSubmatch(m)
		key := "file_" + strings.ToLower(sub[1])
		*warnings = append(*warnings, fmt.Sprintf("fill %s in secrets.yaml (converted from %s)", key, m))
		return "${secret:" + key + "}"
	})
	return s
}

func strAny(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}
