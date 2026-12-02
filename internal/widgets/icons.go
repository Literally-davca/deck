package widgets

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var safeIconNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// ResolveIcon serves a locally cached service icon (dashboard-icons, selfh.st, or local SVG/PNG)
// with a deterministic 2-letter SVG monogram fallback when offline or missing.
func (s *Service) ResolveIcon(ctx context.Context, name string) ([]byte, string) {
	clean := strings.TrimSpace(name)
	clean = strings.TrimPrefix(clean, "si-")
	clean = strings.TrimPrefix(clean, "sh-")
	base := strings.TrimSuffix(clean, filepath.Ext(clean))
	if !safeIconNameRe.MatchString(clean) || clean == "" {
		return monogramSVG("DK"), "image/svg+xml; charset=utf-8"
	}

	iconsDir := filepath.Join(s.dataDir, "icons")
	// Check exact local file first (custom SVG/PNG).
	for _, ext := range []string{"", ".svg", ".png", ".webp"} {
		candidate := clean
		if ext != "" && !strings.HasSuffix(clean, ext) {
			candidate = base + ext
		}
		p := filepath.Join(iconsDir, candidate)
		if b, err := os.ReadFile(p); err == nil && len(b) > 0 {
			return b, contentTypeForExt(filepath.Ext(p))
		}
	}

	// Fetch once from dashboard-icons CDN and cache to config/icons/.
	cdnURL := fmt.Sprintf("https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/svg/%s.svg", base)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cdnURL, nil)
	if err == nil {
		fCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if body, _, status, err := s.cache.FetchLimited(fCtx, req, 512*1024); err == nil && status == http.StatusOK && len(body) > 0 {
			_ = os.MkdirAll(iconsDir, 0o750)
			_ = os.WriteFile(filepath.Join(iconsDir, base+".svg"), body, 0o640)
			return body, "image/svg+xml; charset=utf-8"
		}
	}

	return monogramSVG(base), "image/svg+xml; charset=utf-8"
}

func contentTypeForExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".svg":
		return "image/svg+xml; charset=utf-8"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	default:
		return "application/octet-stream"
	}
}

func monogramSVG(name string) []byte {
	letters := strings.ToUpper(strings.TrimSpace(name))
	if len(letters) >= 2 {
		letters = letters[:2]
	} else if len(letters) == 0 {
		letters = "DK"
	}
	esc := html.EscapeString(letters)
	return []byte(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><rect width="40" height="40" rx="8" fill="#1C2D34"/><text x="50%%" y="54%%" dominant-baseline="middle" text-anchor="middle" fill="#2CC5C0" font-family="sans-serif" font-weight="600" font-size="15">%s</text></svg>`,
		esc,
	))
}
