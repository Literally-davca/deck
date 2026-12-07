package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/argon2"

	"deck/internal/config"
)

const (
	MaxBundleBytes = 32 * 1024 * 1024
	MaxBundleFiles = 500
	bundleMagicHdr = "DECKENC1"
)

// RestorePreview lists files in an uploaded backup bundle before applying.
type RestorePreview struct {
	Files           []string `json:"files"`
	HasEncryptedSec bool     `json:"has_encrypted_secrets"`
	NeedsPassphrase bool     `json:"needs_passphrase"`
}

// ExportBundle packs deck.yaml, boards/*.yaml, custom.css, icons/, and optionally passphrase-encrypted secrets.yaml.
func ExportBundle(dataDir, passphrase string) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	addFile := func(rel string, data []byte, mode int64) error {
		hdr := &tar.Header{
			Name: filepath.ToSlash(rel),
			Mode: mode,
			Size: int64(len(data)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}

	for _, rel := range []string{"deck.yaml", "custom.css"} {
		if b, err := os.ReadFile(filepath.Join(dataDir, rel)); err == nil {
			if err := addFile(rel, b, 0o640); err != nil {
				return nil, err
			}
		}
	}
	for _, sub := range []string{"boards", "icons"} {
		dir := filepath.Join(dataDir, sub)
		_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(dataDir, p)
			if err != nil {
				return nil
			}
			if b, err := os.ReadFile(p); err == nil {
				_ = addFile(rel, b, 0o640)
			}
			return nil
		})
	}

	if strings.TrimSpace(passphrase) != "" {
		if secBytes, err := os.ReadFile(config.SecretsPath(dataDir)); err == nil {
			enc, err := encryptWithPassphrase(secBytes, passphrase)
			if err != nil {
				return nil, err
			}
			if err := addFile("secrets.yaml.enc", enc, 0o600); err != nil {
				return nil, err
			}
		}
	}

	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// PreviewBundle inspects a .tar.gz bundle safely without writing anything to disk.
func PreviewBundle(raw []byte) (RestorePreview, error) {
	files, err := unpackBundle(raw)
	if err != nil {
		return RestorePreview{}, err
	}
	var out RestorePreview
	for name := range files {
		out.Files = append(out.Files, name)
		if name == "secrets.yaml.enc" {
			out.HasEncryptedSec = true
			out.NeedsPassphrase = true
		}
	}
	return out, nil
}

// RestoreBundle validates the entire .tar.gz bundle in an isolated staging dir before modifying dataDir.
func RestoreBundle(mgr *config.Manager, raw []byte, passphrase string) (*config.Snapshot, error) {
	files, err := unpackBundle(raw)
	if err != nil {
		return nil, err
	}
	deckYAML, ok := files["deck.yaml"]
	if !ok {
		return nil, errors.New("backup bundle is missing deck.yaml")
	}

	var parsedSec *config.Secrets
	if encSec, hasEnc := files["secrets.yaml.enc"]; hasEnc {
		if strings.TrimSpace(passphrase) == "" {
			return nil, errors.New("passphrase required to decrypt secrets.yaml.enc")
		}
		plainSec, err := decryptWithPassphrase(encSec, passphrase)
		if err != nil {
			return nil, fmt.Errorf("decrypt secrets.yaml.enc: %w", err)
		}
		var tmpSecDir = ""
		var parseErr error
		if tmpSecDir, parseErr = os.MkdirTemp("", "deck-sec-check-*"); parseErr == nil {
			_ = os.WriteFile(config.SecretsPath(tmpSecDir), plainSec, 0o600)
			parsedSec, parseErr = config.LoadSecrets(tmpSecDir)
			_ = os.RemoveAll(tmpSecDir)
		}
		if parseErr != nil {
			return nil, fmt.Errorf("invalid secrets.yaml in bundle: %w", parseErr)
		}
	}

	// Stage and validate full config (+ any included files) before modifying live dataDir.
	stageDir, err := os.MkdirTemp("", "deck-restore-stage-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stageDir)
	for rel, content := range files {
		if rel == "secrets.yaml.enc" || rel == "secrets.yaml" {
			continue
		}
		target := filepath.Join(stageDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return nil, err
		}
		if err := os.WriteFile(target, content, 0o640); err != nil {
			return nil, err
		}
	}
	if parsedSec != nil {
		_ = config.SaveSecrets(stageDir, parsedSec)
	}
	if _, err := config.NewManager(stageDir).Load(); err != nil {
		return nil, fmt.Errorf("invalid backup configuration: %w", err)
	}

	// Only after staging validation passes, write auxiliary files and atomically swap main files.
	for rel, content := range files {
		if rel == "deck.yaml" || rel == "secrets.yaml.enc" || rel == "secrets.yaml" {
			continue
		}
		target := filepath.Join(mgr.DataDir(), filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return nil, err
		}
		if err := os.WriteFile(target, content, 0o640); err != nil {
			return nil, err
		}
	}

	return mgr.ReplaceMainFiles(deckYAML, parsedSec)
}

func unpackBundle(raw []byte) (map[string][]byte, error) {
	if len(raw) > MaxBundleBytes {
		return nil, errors.New("backup bundle exceeds 32 MiB limit")
	}
	gr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("invalid gzip bundle: %w", err)
	}
	defer gr.Close()

	tr := tar.NewReader(io.LimitReader(gr, MaxBundleBytes*2))
	out := map[string][]byte{}
	count := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		count++
		if count > MaxBundleFiles {
			return nil, errors.New("backup bundle exceeds file limit")
		}
		clean := filepath.ToSlash(filepath.Clean(hdr.Name))
		if strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") || strings.ContainsRune(clean, ':') {
			return nil, fmt.Errorf("unsafe archive path %q", hdr.Name)
		}
		data, err := io.ReadAll(io.LimitReader(tr, MaxBundleBytes))
		if err != nil {
			return nil, err
		}
		out[clean] = data
	}
	return out, nil
}

func encryptWithPassphrase(plain []byte, pass string) ([]byte, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	key := argon2.IDKey([]byte(pass), salt, 1, 46*1024, 1, 32)
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	ct := gcm.Seal(nil, nonce, plain, nil)
	out := make([]byte, 0, len(bundleMagicHdr)+len(salt)+len(nonce)+len(ct))
	out = append(out, []byte(bundleMagicHdr)...)
	out = append(out, salt...)
	out = append(out, nonce...)
	out = append(out, ct...)
	return out, nil
}

func decryptWithPassphrase(enc []byte, pass string) ([]byte, error) {
	minLen := len(bundleMagicHdr) + 16 + 12
	if len(enc) < minLen || string(enc[:len(bundleMagicHdr)]) != bundleMagicHdr {
		return nil, errors.New("invalid encrypted secrets header")
	}
	p := len(bundleMagicHdr)
	salt := enc[p : p+16]
	p += 16
	key := argon2.IDKey([]byte(pass), salt, 1, 46*1024, 1, 32)
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	ns := gcm.NonceSize()
	if len(enc) < p+ns {
		return nil, errors.New("corrupt encrypted payload")
	}
	return gcm.Open(nil, enc[p:p+ns], enc[p+ns:], nil)
}
