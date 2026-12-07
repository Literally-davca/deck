package widgets

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// MaxIconUploadBytes limits uploaded custom icon size to 512 KB.
const MaxIconUploadBytes = 512 * 1024

var (
	ErrIconNotFound = errors.New("icon not found")
	safeIconNameRe  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	safeMDINameRe   = regexp.MustCompile(`^[a-z0-9-]+$`)
	svgDangerousRe  = regexp.MustCompile(`(?is)<\s*!(?:doctype|entity)\b|<\s*(?:[\w.-]+:)?(script|foreignObject|iframe|object|embed)\b|javascript:|vbscript:|data:text/html|(?:[\s/]|^)on[a-z]+\s*=`)
)

// IconInfo describes an icon stored in <dataDir>/icons/.
type IconInfo struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	Custom bool   `json:"custom"`
}

// ResolveIcon serves a locally cached service icon (custom upload, mdi:*, dashboard-icons)
// with a deterministic 2-letter SVG monogram fallback when offline or missing.
func (s *Service) ResolveIcon(ctx context.Context, name string) ([]byte, string) {
	clean := strings.TrimSpace(name)
	iconsDir := filepath.Join(s.dataDir, "icons")

	// Support Home Assistant Material Design Icons (mdi:<name>).
	if strings.HasPrefix(strings.ToLower(clean), "mdi:") {
		mdiSlug := strings.ToLower(strings.TrimPrefix(clean[4:], "mdi-"))
		mdiSlug = strings.TrimSuffix(mdiSlug, ".svg")
		if !safeMDINameRe.MatchString(mdiSlug) {
			return monogramSVG("MD"), "image/svg+xml; charset=utf-8"
		}
		cachedName := "mdi-" + mdiSlug + ".svg"
		localPath := filepath.Join(iconsDir, cachedName)
		if b, err := os.ReadFile(localPath); err == nil && len(b) > 0 {
			return b, "image/svg+xml; charset=utf-8"
		}
		cdnURL := fmt.Sprintf("https://cdn.jsdelivr.net/npm/@mdi/svg/svg/%s.svg", mdiSlug)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, cdnURL, nil)
		if err == nil {
			fCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			if body, _, status, err := s.cache.FetchLimited(fCtx, req, MaxIconUploadBytes); err == nil && status == http.StatusOK && len(body) > 0 {
				if err := validateSVGBytes(body); err == nil {
					_ = os.MkdirAll(iconsDir, 0o750)
					_ = os.WriteFile(localPath, body, 0o640)
					return body, "image/svg+xml; charset=utf-8"
				}
			}
		}
		return monogramSVG(mdiSlug), "image/svg+xml; charset=utf-8"
	}

	clean = strings.TrimPrefix(clean, "si-")
	clean = strings.TrimPrefix(clean, "sh-")
	base := strings.TrimSuffix(clean, filepath.Ext(clean))
	if !safeIconNameRe.MatchString(clean) || clean == "" || strings.Contains(clean, "..") {
		return monogramSVG("DK"), "image/svg+xml; charset=utf-8"
	}

	// Check exact local file first (custom SVG/PNG/WebP/ICO).
	for _, ext := range []string{"", ".svg", ".png", ".webp", ".ico", ".jpg", ".jpeg", ".gif", ".avif", ".bmp"} {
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
		if body, _, status, err := s.cache.FetchLimited(fCtx, req, MaxIconUploadBytes); err == nil && status == http.StatusOK && len(body) > 0 {
			_ = os.MkdirAll(iconsDir, 0o750)
			_ = os.WriteFile(filepath.Join(iconsDir, base+".svg"), body, 0o640)
			return body, "image/svg+xml; charset=utf-8"
		}
	}

	return monogramSVG(base), "image/svg+xml; charset=utf-8"
}

// ListCustomIcons lists locally uploaded and cached icon files in <dataDir>/icons/.
func (s *Service) ListCustomIcons() ([]IconInfo, error) {
	iconsDir := filepath.Join(s.dataDir, "icons")
	entries, err := os.ReadDir(iconsDir)
	if errors.Is(err, os.ErrNotExist) {
		return []IconInfo{}, nil
	}
	if err != nil {
		return nil, err
	}
	var out []IconInfo
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		if iconType(filepath.Ext(name)) == "" {
			continue
		}
		info, err := ent.Info()
		if err != nil {
			continue
		}
		out = append(out, IconInfo{
			Name:   name,
			URL:    "/api/icons/" + name,
			Size:   info.Size(),
			Custom: strings.HasPrefix(name, "custom-"),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Custom != out[j].Custom {
			return out[i].Custom
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// SaveCustomIcon validates magic bytes/SVG safety and stores a custom icon under <dataDir>/icons/.
func (s *Service) SaveCustomIcon(filename string, raw []byte) (IconInfo, error) {
	if len(raw) == 0 {
		return IconInfo{}, errors.New("empty icon file")
	}
	if len(raw) > MaxIconUploadBytes {
		return IconInfo{}, fmt.Errorf("icon exceeds %d KB limit", MaxIconUploadBytes/1024)
	}
	base := filepath.Base(strings.TrimSpace(filename))
	ext := strings.ToLower(filepath.Ext(base))
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	stem = strings.ToLower(regexp.MustCompile(`[^a-zA-Z0-9_-]+`).ReplaceAllString(stem, "-"))
	stem = strings.Trim(stem, "-")
	if len(stem) > 80 { // longer names fail in the filesystem; stem is ASCII here
		stem = strings.TrimRight(stem[:80], "-")
	}
	if stem == "" {
		stem = "icon"
	}
	switch ext {
	case ".svg":
		if err := validateSVGBytes(raw); err != nil {
			return IconInfo{}, err
		}
	case ".png":
		if len(raw) < 8 || !bytes.Equal(raw[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}) {
			return IconInfo{}, errors.New("invalid PNG file header")
		}
	case ".webp":
		if len(raw) < 12 || string(raw[:4]) != "RIFF" || string(raw[8:12]) != "WEBP" {
			return IconInfo{}, errors.New("invalid WebP file header")
		}
	case ".ico":
		if len(raw) < 4 || raw[0] != 0 || raw[1] != 0 || (raw[2] != 1 && raw[2] != 2) || raw[3] != 0 {
			return IconInfo{}, errors.New("invalid ICO file header")
		}
	case ".jpg", ".jpeg":
		if !bytes.HasPrefix(raw, []byte{0xff, 0xd8, 0xff}) {
			return IconInfo{}, errors.New("invalid JPEG file header")
		}
	case ".gif":
		if !bytes.HasPrefix(raw, []byte("GIF87a")) && !bytes.HasPrefix(raw, []byte("GIF89a")) {
			return IconInfo{}, errors.New("invalid GIF file header")
		}
	case ".avif":
		if len(raw) < 12 || (string(raw[4:12]) != "ftypavif" && string(raw[4:12]) != "ftypavis") {
			return IconInfo{}, errors.New("invalid AVIF file header")
		}
	case ".bmp":
		if !bytes.HasPrefix(raw, []byte("BM")) {
			return IconInfo{}, errors.New("invalid BMP file header")
		}
	default:
		return IconInfo{}, errors.New("unsupported icon format (allowed: svg, png, jpg, gif, webp, avif, bmp, ico; also .svgz, .gz and .zip)")
	}

	iconsDir := filepath.Join(s.dataDir, "icons")
	if err := os.MkdirAll(iconsDir, 0o750); err != nil {
		return IconInfo{}, err
	}
	targetName := "custom-" + stem + ext
	if !safeIconNameRe.MatchString(targetName) {
		return IconInfo{}, errors.New("invalid icon filename")
	}
	// never overwrite: tiles point at icons by name
	for n := 2; ; n++ {
		out, err := os.OpenFile(filepath.Join(iconsDir, targetName), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
		if errors.Is(err, os.ErrExist) {
			targetName = fmt.Sprintf("custom-%s-%d%s", stem, n, ext)
			continue
		}
		if err != nil {
			return IconInfo{}, err
		}
		_, err = out.Write(raw)
		if closeErr := out.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return IconInfo{}, err
		}
		break
	}
	return IconInfo{
		Name:   targetName,
		URL:    "/api/icons/" + targetName,
		Size:   int64(len(raw)),
		Custom: true,
	}, nil
}

// DeleteCustomIcon deletes an icon file from <dataDir>/icons/.
func (s *Service) DeleteCustomIcon(name string) error {
	clean := filepath.Base(strings.TrimSpace(name))
	if clean == "" || !safeIconNameRe.MatchString(clean) || strings.Contains(clean, "..") {
		return errors.New("invalid icon name")
	}
	p := filepath.Join(s.dataDir, "icons", clean)
	if err := os.Remove(p); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrIconNotFound
		}
		return err
	}
	return nil
}

func validateSVGBytes(raw []byte) error {
	lower := strings.ToLower(string(raw))
	if !strings.Contains(lower, "<svg") {
		return errors.New("invalid SVG: missing <svg> element")
	}
	if svgDangerousRe.Match(raw) {
		return errors.New("SVG rejected: DOCTYPE/ENTITY declarations, active scripts, event handlers, and foreignObject are disallowed")
	}
	return nil
}

// iconType is the content type of a supported icon extension, or "" for anything else.
func iconType(ext string) string {
	switch strings.ToLower(ext) {
	case ".svg":
		return "image/svg+xml; charset=utf-8"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".ico":
		return "image/x-icon"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".avif":
		return "image/avif"
	case ".bmp":
		return "image/bmp"
	default:
		return ""
	}
}

func contentTypeForExt(ext string) string {
	if t := iconType(ext); t != "" {
		return t
	}
	return "application/octet-stream"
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
