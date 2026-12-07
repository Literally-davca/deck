package widgets

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

// Limits for compressed uploads. Each unpacked icon still obeys MaxIconUploadBytes.
const (
	MaxIconArchiveBytes   = 5 * 1024 * 1024
	maxIconsPerArchive    = 100
	maxIconLibraryEntries = 400 // a backup bundle restores at most 500 files
	maxZipIconAttempts    = 2 * maxIconsPerArchive
	maxSkippedReported    = 20
)

// IconUpload is the first icon saved from an upload, plus what else the upload held.
type IconUpload struct {
	IconInfo
	Count   int      `json:"count"`
	Skipped []string `json:"skipped,omitempty"` // the first maxSkippedReported reasons

	SkippedCount int `json:"skipped_count,omitempty"`
}

// SaveIconUpload stores one icon, a gzipped icon (.svgz, .png.gz) or every icon in a .zip.
func (s *Service) SaveIconUpload(filename string, raw []byte) (IconUpload, error) {
	name := path.Base(strings.ReplaceAll(strings.TrimSpace(filename), `\`, "/"))
	switch low := strings.ToLower(name); {
	case strings.HasSuffix(low, ".zip"):
		return s.saveIconZip(raw)
	case strings.HasSuffix(low, ".svgz"):
		name = name[:len(name)-1] // .svg
	case strings.HasSuffix(low, ".gz"):
		name = name[:len(name)-3]
	default:
		info, err := s.SaveCustomIcon(name, raw)
		return IconUpload{IconInfo: info, Count: 1}, err
	}
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return IconUpload{}, errors.New("not a valid gzip file")
	}
	plain, err := readIcon(gz)
	if err != nil {
		return IconUpload{}, err
	}
	info, err := s.SaveCustomIcon(name, plain)
	return IconUpload{IconInfo: info, Count: 1}, err
}

// readIcon stops just past the limit, so a decompression bomb costs no memory.
func readIcon(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxIconUploadBytes+1))
	if err != nil {
		return nil, errors.New("compressed file is damaged")
	}
	if len(b) > MaxIconUploadBytes {
		return nil, fmt.Errorf("icon exceeds %d KB limit", MaxIconUploadBytes/1024)
	}
	return b, nil
}

func (s *Service) saveIconZip(raw []byte) (IconUpload, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return IconUpload{}, errors.New("not a valid ZIP file")
	}
	have, err := s.ListCustomIcons()
	if err != nil {
		return IconUpload{}, err
	}
	room := min(maxIconsPerArchive, maxIconLibraryEntries-len(have))
	var out IconUpload
	tried, more := 0, 0
	skip := func(msg string) {
		if len(out.Skipped) < maxSkippedReported {
			out.Skipped = append(out.Skipped, msg)
		} else {
			more++
		}
	}
	for _, f := range zr.File {
		name := path.Base(f.Name)
		// folders, macOS metadata, readmes and licences are not worth reporting
		if f.FileInfo().IsDir() || strings.HasPrefix(name, ".") || iconType(path.Ext(name)) == "" {
			continue
		}
		// Every attempt costs a decompression, so rejected files count against a limit too.
		if out.Count >= room || tried >= maxZipIconAttempts {
			skip(name + ": too many icons")
			continue
		}
		tried++
		var info IconInfo
		rc, err := f.Open()
		if err == nil {
			var plain []byte
			plain, err = readIcon(rc)
			rc.Close()
			if err == nil {
				info, err = s.SaveCustomIcon(name, plain)
			}
		}
		if err != nil {
			skip(name + ": " + err.Error())
			continue
		}
		if out.Count == 0 {
			out.IconInfo = info
		}
		out.Count++
	}
	if out.Count == 0 {
		if len(out.Skipped) > 0 {
			return IconUpload{}, errors.New(out.Skipped[0])
		}
		return IconUpload{}, errors.New("no icons found in the ZIP file")
	}
	out.SkippedCount = len(out.Skipped) + more
	return out, nil
}
