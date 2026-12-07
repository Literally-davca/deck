package widgets

import (
	"container/list"
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	MaxUpstreamBodyBytes = 5 * 1024 * 1024 // 5 MiB strict upstream response cap
	DefaultTimeout       = 5 * time.Second
	DefaultCacheEntries  = 512
	MaxConcurrentFetch   = 16
)

// CacheResult holds a widget payload plus SWR metadata.
type CacheResult struct {
	Data      any       `json:"data"`
	FetchedAt time.Time `json:"fetched_at"`
	Stale     bool      `json:"stale,omitempty"`
	Error     string    `json:"error,omitempty"`
}

type lruItem struct {
	key       string
	data      any
	fetchedAt time.Time
	expiresAt time.Time
}

// EngineCache provides bounded LRU+TTL caching, singleflight deduplication, SWR fallback, and bounded concurrency.
type EngineCache struct {
	mu      sync.Mutex
	maxSize int
	rev     string
	ll      *list.List
	items   map[string]*list.Element
	sf      singleflight.Group
	sem     chan struct{}
	client  *http.Client
}

// NewEngineCache creates a bounded widget cache and HTTP client.
func NewEngineCache(maxSize int) *EngineCache {
	if maxSize <= 0 {
		maxSize = DefaultCacheEntries
	}
	return &EngineCache{
		maxSize: maxSize,
		ll:      list.New(),
		items:   make(map[string]*list.Element),
		sem:     make(chan struct{}, MaxConcurrentFetch),
		client: &http.Client{
			Timeout: DefaultTimeout,
			Transport: &http.Transport{
				MaxIdleConnsPerHost: 10,
				IdleConnTimeout:     60 * time.Second,
			},
		},
	}
}

// GetOrFetch returns fresh cached data, or refreshes via singleflight with SWR fallback on error.
func (c *EngineCache) GetOrFetch(ctx context.Context, key string, ttl time.Duration, force bool, fn func(context.Context) (any, error)) CacheResult {
	now := time.Now()
	if !force {
		if entry, ok := c.peek(key); ok && now.Before(entry.expiresAt) {
			return CacheResult{Data: entry.data, FetchedAt: entry.fetchedAt}
		}
	}

	v, err, _ := c.sf.Do(key, func() (any, error) {
		select {
		case c.sem <- struct{}{}:
			defer func() { <-c.sem }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		fCtx, cancel := context.WithTimeout(ctx, DefaultTimeout*2)
		defer cancel()
		data, err := fn(fCtx)
		if err != nil {
			return nil, err
		}
		c.put(key, data, ttl)
		return data, nil
	})
	if err == nil {
		return CacheResult{Data: v, FetchedAt: time.Now()}
	}

	// Stale-while-revalidate fallback when prior data exists.
	if stale, ok := c.peek(key); ok {
		return CacheResult{
			Data:      stale.data,
			FetchedAt: stale.fetchedAt,
			Stale:     true,
			Error:     err.Error(),
		}
	}
	return CacheResult{Error: err.Error(), FetchedAt: now}
}

func (c *EngineCache) SetRevision(rev string) {
	if rev == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rev == "" {
		c.rev = rev
		return
	}
	if c.rev != rev {
		c.rev = rev
		for k := range c.items {
			delete(c.items, k)
		}
		c.ll.Init()
	}
}

func (c *EngineCache) Invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.items {
		delete(c.items, k)
	}
	c.ll.Init()
}

func (c *EngineCache) peek(key string) (lruItem, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.ll.MoveToFront(el)
		return el.Value.(lruItem), true
	}
	return lruItem{}, false
}

func (c *EngineCache) put(key string, data any, ttl time.Duration) {
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	now := time.Now()
	entry := lruItem{key: key, data: data, fetchedAt: now, expiresAt: now.Add(ttl)}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		el.Value = entry
		c.ll.MoveToFront(el)
		return
	}
	el := c.ll.PushFront(entry)
	c.items[key] = el
	for c.ll.Len() > c.maxSize {
		oldest := c.ll.Back()
		if oldest == nil {
			break
		}
		it := oldest.Value.(lruItem)
		delete(c.items, it.key)
		c.ll.Remove(oldest)
	}
}

// FetchLimited performs an HTTP request capped at maxBytes (default MaxUpstreamBodyBytes).
func (c *EngineCache) FetchLimited(ctx context.Context, req *http.Request, maxBytes int64) ([]byte, http.Header, int, error) {
	if maxBytes <= 0 {
		maxBytes = MaxUpstreamBodyBytes
	}
	resp, err := c.client.Do(req.WithContext(ctx))
	if err != nil {
		return nil, nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, resp.Header, resp.StatusCode, err
	}
	if int64(len(body)) > maxBytes {
		return nil, resp.Header, resp.StatusCode, fmt.Errorf("upstream response exceeded %d bytes", maxBytes)
	}
	return body, resp.Header, resp.StatusCode, nil
}
