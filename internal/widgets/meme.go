package widgets

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mmcdole/gofeed"

	"deck/internal/config"
)

const (
	MaxMemeBytes    = 5 * 1024 * 1024
	memeCooldown    = 10 * time.Second
	maxMemeAttempts = 3
)

var allowedMemeMIMEs = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/webp": true,
	"image/gif":  true,
}

// MemeEntry represents one resolved, server-proxied meme card.
type MemeEntry struct {
	Title     string    `json:"title"`
	Source    string    `json:"source"`
	PostURL   string    `json:"post_url,omitempty"`
	Author    string    `json:"author,omitempty"`
	ImageURL  string    `json:"image_url"`
	MimeType  string    `json:"-"`
	ImageData []byte    `json:"-"`
	BucketKey string    `json:"bucket_key"`
	FetchedAt time.Time `json:"fetched_at"`
}

// MemeService implements the strictly opt-in Meme a Day / Hour widget.
type MemeService struct {
	dataDir     string
	cache       *EngineCache
	mu          sync.Mutex
	active      map[string]MemeEntry
	lastNextAt  map[string]time.Time
	localCursor map[string]int
	localSeen   map[string]map[string]bool
}

// NewMemeService creates a MemeService.
func NewMemeService(dataDir string, cache *EngineCache) *MemeService {
	return &MemeService{
		dataDir:     dataDir,
		cache:       cache,
		active:      map[string]MemeEntry{},
		lastNextAt:  map[string]time.Time{},
		localCursor: map[string]int{},
		localSeen:   map[string]map[string]bool{},
	}
}

// GetActive returns the active meme for the current cadence bucket (with SWR fallback).
func (m *MemeService) GetActive(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, force bool) CacheResult {
	key := boardSlug + ":" + itemID
	bucket := cadenceBucketKey(w.Cadence, time.Now())

	m.mu.Lock()
	cur, hasCur := m.active[key]
	m.mu.Unlock()

	if !force && hasCur && cur.BucketKey == bucket {
		return CacheResult{Data: cur, FetchedAt: cur.FetchedAt}
	}

	entry, err := m.fetchCandidate(ctx, boardSlug, itemID, w, bucket)
	if err == nil {
		m.mu.Lock()
		m.active[key] = entry
		m.mu.Unlock()
		return CacheResult{Data: entry, FetchedAt: entry.FetchedAt}
	}

	if hasCur {
		return CacheResult{
			Data:      cur,
			FetchedAt: cur.FetchedAt,
			Stale:     true,
			Error:     err.Error(),
		}
	}
	return CacheResult{Error: err.Error(), FetchedAt: time.Now()}
}

// Next forces a new meme with a strict 10s per-widget cooldown.
func (m *MemeService) Next(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig) (CacheResult, bool) {
	key := boardSlug + ":" + itemID
	m.mu.Lock()
	last := m.lastNextAt[key]
	if !last.IsZero() && time.Since(last) < memeCooldown {
		m.mu.Unlock()
		return CacheResult{Error: "please wait a few seconds before loading another meme"}, true
	}
	m.lastNextAt[key] = time.Now()
	m.mu.Unlock()

	return m.GetActive(ctx, boardSlug, itemID, w, true), false
}

// PreviewMeme fetches one meme for Widget Studio live preview without persisting state,
// returning an inline data URI for instant rendering prior to saving.
func (m *MemeService) PreviewMeme(ctx context.Context, w *config.WidgetConfig) CacheResult {
	bucket := cadenceBucketKey(w.Cadence, time.Now())
	entry, err := m.fetchCandidate(ctx, "_preview", "draft", w, bucket)
	if err != nil {
		return CacheResult{Error: err.Error(), FetchedAt: time.Now()}
	}
	if len(entry.ImageData) > 0 && entry.MimeType != "" {
		entry.ImageURL = "data:" + entry.MimeType + ";base64," + base64.StdEncoding.EncodeToString(entry.ImageData)
	}
	return CacheResult{Data: entry, FetchedAt: entry.FetchedAt}
}

// ActiveImage returns the cached image bytes and MIME type for safe server-side delivery.
func (m *MemeService) ActiveImage(boardSlug, itemID string) ([]byte, string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.active[boardSlug+":"+itemID]
	if !ok || len(cur.ImageData) == 0 {
		return nil, "", false
	}
	return cur.ImageData, cur.MimeType, true
}

func (m *MemeService) fetchCandidate(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, bucket string) (MemeEntry, error) {
	src := strings.ToLower(strings.TrimSpace(w.Source))
	if src == "" {
		src = "xkcd"
	}

	if src == "local" {
		return m.pickLocal(boardSlug, itemID, bucket)
	}

	var lastErr error
	for attempt := 0; attempt < maxMemeAttempts; attempt++ {
		var meta MemeEntry
		var remoteImg string
		var err error

		switch src {
		case "meme-api":
			meta, remoteImg, err = m.fetchMemeAPI(ctx, w)
		case "lemmy":
			meta, remoteImg, err = m.fetchLemmy(ctx, w)
		case "xkcd":
			meta, remoteImg, err = m.fetchXKCD(ctx)
		case "rss", "json":
			meta, remoteImg, err = m.fetchGenericFeed(ctx, src, w)
		default:
			return MemeEntry{}, fmt.Errorf("unsupported meme source %q", src)
		}
		if err != nil {
			lastErr = err
			continue
		}
		imgBytes, mime, err := m.downloadAndValidateImage(ctx, remoteImg)
		if err != nil {
			lastErr = err
			continue
		}
		meta.ImageData = imgBytes
		meta.MimeType = mime
		meta.BucketKey = bucket
		meta.FetchedAt = time.Now()
		meta.ImageURL = memeImageURL(boardSlug, itemID, bucket, meta.FetchedAt)
		return meta, nil
	}
	if lastErr == nil {
		lastErr = errors.New("no valid SFW meme found")
	}
	return MemeEntry{}, lastErr
}

func (m *MemeService) pickLocal(boardSlug, itemID, bucket string) (MemeEntry, error) {
	dir := filepath.Join(m.dataDir, "memes")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return MemeEntry{}, errors.New("no memes found in <dataDir>/memes/")
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext == ".jpg" || ext == ".jpeg" || ext == ".png" || ext == ".webp" || ext == ".gif" {
			files = append(files, e.Name())
		}
	}
	if len(files) == 0 {
		return MemeEntry{}, errors.New("<dataDir>/memes/ has no supported images")
	}

	key := boardSlug + ":" + itemID
	m.mu.Lock()
	seen := m.localSeen[key]
	if seen == nil {
		seen = map[string]bool{}
		m.localSeen[key] = seen
	}
	var unseen []string
	for _, f := range files {
		if !seen[f] {
			unseen = append(unseen, f)
		}
	}
	if len(unseen) == 0 {
		seen = map[string]bool{}
		m.localSeen[key] = seen
		unseen = files
	}
	pick := unseen[cryptoRandInt(len(unseen))]
	seen[pick] = true
	m.mu.Unlock()

	raw, err := os.ReadFile(filepath.Join(dir, pick))
	if err != nil {
		return MemeEntry{}, err
	}
	if len(raw) > MaxMemeBytes {
		return MemeEntry{}, errors.New("local meme image exceeds 5 MiB")
	}
	mime := detectAllowedImageMIME(raw)
	if mime == "" {
		return MemeEntry{}, errors.New("unsupported local image format")
	}
	title := strings.TrimSuffix(pick, filepath.Ext(pick))
	return MemeEntry{
		Title:     title,
		Source:    "local",
		ImageData: raw,
		MimeType:  mime,
		BucketKey: bucket,
		FetchedAt: time.Now(),
		ImageURL:  memeImageURL(boardSlug, itemID, bucket, time.Now()),
	}, nil
}

var memeVersion atomic.Int64

// v changes with every fetch: the browser keeps showing an <img> whose address did not change.
// Coarse clocks can repeat a timestamp, so it only ever moves forward.
func memeImageURL(boardSlug, itemID, bucket string, at time.Time) string {
	v := at.UnixNano()
	for {
		last := memeVersion.Load()
		v = max(v, last+1)
		if memeVersion.CompareAndSwap(last, v) {
			break
		}
	}
	return fmt.Sprintf("/api/boards/%s/widgets/%s/image?b=%s&v=%d", url.PathEscape(boardSlug), url.PathEscape(itemID), url.QueryEscape(bucket), v)
}

func (m *MemeService) fetchMemeAPI(ctx context.Context, w *config.WidgetConfig) (MemeEntry, string, error) {
	sub := "programmerhumor"
	if len(w.Subreddits) > 0 {
		sub = w.Subreddits[cryptoRandInt(len(w.Subreddits))]
	}
	u := "https://meme-api.com/gimme/" + url.PathEscape(strings.TrimSpace(sub))
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	body, _, status, err := m.cache.FetchLimited(ctx, req, 512*1024)
	if err != nil || status != http.StatusOK {
		return MemeEntry{}, "", fmt.Errorf("meme-api unavailable (%v / %d)", err, status)
	}
	var res struct {
		Title     string `json:"title"`
		URL       string `json:"url"`
		PostLink  string `json:"postLink"`
		Author    string `json:"author"`
		Subreddit string `json:"subreddit"`
		NSFW      bool   `json:"nsfw"`
		Spoiler   bool   `json:"spoiler"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return MemeEntry{}, "", err
	}
	if res.NSFW && !w.AllowNSFW {
		return MemeEntry{}, "", errors.New("filtered NSFW meme")
	}
	return MemeEntry{
		Title:   res.Title,
		Source:  "r/" + res.Subreddit,
		PostURL: res.PostLink,
		Author:  res.Author,
	}, res.URL, nil
}

func (m *MemeService) fetchLemmy(ctx context.Context, w *config.WidgetConfig) (MemeEntry, string, error) {
	base := strings.TrimRight(optStr(w.Options, "instance", "https://lemmy.world"), "/")
	comm := optStr(w.Options, "community", "memes")
	u := fmt.Sprintf("%s/api/v3/post/list?community_name=%s&sort=Hot&limit=20", base, url.QueryEscape(comm))
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	body, _, status, err := m.cache.FetchLimited(ctx, req, 1024*1024)
	if err != nil || status != http.StatusOK {
		return MemeEntry{}, "", fmt.Errorf("lemmy HTTP %d", status)
	}
	var res struct {
		Posts []struct {
			Post struct {
				Name string `json:"name"`
				URL  string `json:"url"`
				APID string `json:"ap_id"`
				NSFW bool   `json:"nsfw"`
			} `json:"post"`
		} `json:"posts"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return MemeEntry{}, "", err
	}
	var candidates []int
	for i, p := range res.Posts {
		if p.Post.URL != "" && (!p.Post.NSFW || w.AllowNSFW) {
			candidates = append(candidates, i)
		}
	}
	if len(candidates) == 0 {
		return MemeEntry{}, "", errors.New("no SFW lemmy image posts")
	}
	pick := res.Posts[candidates[cryptoRandInt(len(candidates))]].Post
	return MemeEntry{
		Title:   pick.Name,
		Source:  "lemmy/" + comm,
		PostURL: pick.APID,
	}, pick.URL, nil
}

func (m *MemeService) fetchXKCD(ctx context.Context) (MemeEntry, string, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://xkcd.com/info.0.json", nil)
	body, _, status, err := m.cache.FetchLimited(ctx, req, 256*1024)
	if err != nil || status != http.StatusOK {
		return MemeEntry{}, "", fmt.Errorf("xkcd HTTP %d", status)
	}
	var res struct {
		Num       int    `json:"num"`
		SafeTitle string `json:"safe_title"`
		Img       string `json:"img"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.Img == "" {
		return MemeEntry{}, "", errors.New("invalid xkcd response")
	}
	return MemeEntry{
		Title:   res.SafeTitle,
		Source:  "xkcd",
		PostURL: fmt.Sprintf("https://xkcd.com/%d/", res.Num),
	}, res.Img, nil
}

func (m *MemeService) fetchGenericFeed(ctx context.Context, kind string, w *config.WidgetConfig) (MemeEntry, string, error) {
	if strings.TrimSpace(w.URL) == "" {
		return MemeEntry{}, "", errors.New("feed url required")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.URL, nil)
	if err != nil {
		return MemeEntry{}, "", err
	}
	body, _, status, err := m.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
	if err != nil || status != http.StatusOK {
		return MemeEntry{}, "", fmt.Errorf("feed HTTP %d", status)
	}
	if kind == "json" {
		var payload struct {
			Title string `json:"title"`
			URL   string `json:"url"`
			Image string `json:"image"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return MemeEntry{}, "", err
		}
		img := payload.Image
		if img == "" {
			img = payload.URL
		}
		return MemeEntry{Title: payload.Title, Source: "json", PostURL: w.URL}, img, nil
	}
	feed, err := gofeed.NewParser().ParseString(string(body))
	if err != nil || len(feed.Items) == 0 {
		return MemeEntry{}, "", errors.New("empty rss meme feed")
	}
	for _, it := range feed.Items {
		if it.Image != nil && it.Image.URL != "" {
			return MemeEntry{Title: it.Title, Source: feed.Title, PostURL: it.Link}, it.Image.URL, nil
		}
		for _, enc := range it.Enclosures {
			if strings.HasPrefix(enc.Type, "image/") && enc.URL != "" {
				return MemeEntry{Title: it.Title, Source: feed.Title, PostURL: it.Link}, enc.URL, nil
			}
		}
	}
	return MemeEntry{}, "", errors.New("no image entries in rss feed")
}

func (m *MemeService) downloadAndValidateImage(ctx context.Context, rawURL string) ([]byte, string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, "", errors.New("invalid image url")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "Deck/1.0")
	body, _, status, err := m.cache.FetchLimited(ctx, req, MaxMemeBytes)
	if err != nil {
		return nil, "", err
	}
	if status != http.StatusOK {
		return nil, "", fmt.Errorf("image HTTP %d", status)
	}
	mime := detectAllowedImageMIME(body)
	if mime == "" {
		return nil, "", errors.New("disallowed or non-image content type")
	}
	return body, mime, nil
}

func detectAllowedImageMIME(data []byte) string {
	ct := http.DetectContentType(data)
	// Never allow SVG, HTML, or video in meme cards.
	if allowedMemeMIMEs[ct] {
		return ct
	}
	return ""
}

func cadenceBucketKey(cadence string, now time.Time) string {
	switch strings.ToLower(strings.TrimSpace(cadence)) {
	case "", "daily":
		return now.Format("2006-01-02")
	case "hourly":
		return now.Format("2006-01-02-15")
	default:
		d, err := time.ParseDuration(cadence)
		if err != nil || d <= 0 {
			return now.Format("2006-01-02-15")
		}
		slot := now.Unix() / int64(d.Seconds())
		return fmt.Sprintf("slot-%d", slot)
	}
}

func cryptoRandInt(max int) int {
	if max <= 1 {
		return 0
	}
	var b [8]byte
	_, _ = rand.Read(b[:])
	return int(binary.BigEndian.Uint64(b[:]) % uint64(max))
}
