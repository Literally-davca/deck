package discovery

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"time"

	"deck/internal/config"
)

const (
	discoveryCacheTTL     = 15 * time.Second
	discoveryErrorTTL     = 10 * time.Second
	discoveryStaleMax     = 2 * time.Minute
	discoveryBoardWaitMax = 1500 * time.Millisecond
)

type cachedGroupResult struct {
	groups    []config.GroupConfig
	warn      string
	fetchedAt time.Time
	ttl       time.Duration
}

type groupInFlight struct {
	done      chan struct{}
	startedAt time.Time
	groups    []config.GroupConfig
	warn      string
}

var (
	groupCacheMu sync.Mutex
	groupCache   = map[string]cachedGroupResult{}
	groupFlight  = map[string]*groupInFlight{}
)

// ResetCache clears cached Docker/Kubernetes discovery and container results (e.g. on config reload or in tests).
func ResetCache() {
	groupCacheMu.Lock()
	groupCache = map[string]cachedGroupResult{}
	groupFlight = map[string]*groupInFlight{}
	groupCacheMu.Unlock()

	dockerCacheMu.Lock()
	dockerCache = map[string]dockerStatsCacheEntry{}
	dockerCacheMu.Unlock()
}

func cloneGroups(in []config.GroupConfig) []config.GroupConfig {
	if len(in) == 0 {
		return nil
	}
	out := make([]config.GroupConfig, len(in))
	for i, g := range in {
		gc := g
		gc.Items = append([]config.ItemConfig(nil), g.Items...)
		out[i] = gc
	}
	return out
}

// fetchGroupsCached deduplicates concurrent discovery calls with singleflight, serves fresh/stale cache
// immediately (SWR), and bounds cold-miss wait so an unreachable API never stalls board loads.
func fetchGroupsCached(
	ctx context.Context,
	key string,
	timeoutLabel string,
	bgTimeout time.Duration,
	fetchFn func(bgCtx context.Context) ([]config.GroupConfig, string),
) ([]config.GroupConfig, string) {
	now := time.Now()
	groupCacheMu.Lock()
	entry, hasCache := groupCache[key]
	if hasCache && now.Sub(entry.fetchedAt) < entry.ttl {
		groups := cloneGroups(entry.groups)
		warn := entry.warn
		groupCacheMu.Unlock()
		return groups, warn
	}
	// Stale-while-revalidate: serve stale groups immediately and refresh once in background.
	if hasCache && now.Sub(entry.fetchedAt) < discoveryStaleMax && len(entry.groups) > 0 {
		groups := cloneGroups(entry.groups)
		warn := entry.warn
		if _, running := groupFlight[key]; !running {
			startGroupFlightLocked(key, bgTimeout, fetchFn)
		}
		groupCacheMu.Unlock()
		return groups, warn
	}

	call, running := groupFlight[key]
	if !running {
		call = startGroupFlightLocked(key, bgTimeout, fetchFn)
	}
	remaining := discoveryBoardWaitMax - time.Since(call.startedAt)
	groupCacheMu.Unlock()

	if remaining <= 0 {
		return nil, timeoutLabel + ": discovery timed out (refreshing in background)"
	}
	timer := time.NewTimer(remaining)
	defer timer.Stop()

	select {
	case <-call.done:
		return cloneGroups(call.groups), call.warn
	case <-timer.C:
		return nil, timeoutLabel + ": discovery timed out (refreshing in background)"
	case <-ctx.Done():
		return nil, timeoutLabel + ": request canceled"
	}
}

func startGroupFlightLocked(
	key string,
	bgTimeout time.Duration,
	fetchFn func(bgCtx context.Context) ([]config.GroupConfig, string),
) *groupInFlight {
	call := &groupInFlight{
		done:      make(chan struct{}),
		startedAt: time.Now(),
	}
	groupFlight[key] = call
	go func() {
		bgCtx, cancel := context.WithTimeout(context.Background(), bgTimeout)
		defer cancel()

		groups, warn := fetchFn(bgCtx)
		ttl := discoveryCacheTTL
		if warn != "" && len(groups) == 0 {
			ttl = discoveryErrorTTL
		}

		groupCacheMu.Lock()
		call.groups = cloneGroups(groups)
		call.warn = warn
		groupCache[key] = cachedGroupResult{
			groups:    cloneGroups(groups),
			warn:      warn,
			fetchedAt: time.Now(),
			ttl:       ttl,
		}
		if groupFlight[key] == call {
			delete(groupFlight, key)
		}
		close(call.done)
		groupCacheMu.Unlock()
	}()
	return call
}

// SanitizeDiscoveryError strips internal URLs, host:port addresses, unix socket paths, and
// filesystem paths from discovery/Moorage errors before surfacing them to viewers.
func SanitizeDiscoveryError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "connection timed out"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "connection timed out"
	}
	msg := strings.TrimSpace(err.Error())
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "moorage rejected widget token"):
		return "moorage rejected widget token (401/403)"
	case strings.Contains(low, "moorage socket or url must be configured"):
		return "moorage socket or url must be configured"
	case strings.Contains(low, "missing secret/env:"):
		return msg
	case strings.Contains(low, "invalid kubernetes api_server url"):
		return "invalid kubernetes api_server url"
	case strings.Contains(low, "kubernetes api_server, kubeconfig, or in-cluster environment is required"):
		return "kubernetes source is not configured"
	case strings.Contains(low, "docker socket or host is required"):
		return "docker source is not configured"
	case strings.Contains(low, "moorage http "):
		return msg
	case strings.Contains(low, "docker api http "):
		return msg
	case strings.HasPrefix(msg, "HTTP ") && len(msg) <= 12:
		return msg
	case strings.Contains(low, "timeout") || strings.Contains(low, "deadline exceeded"):
		return "connection timed out"
	case strings.Contains(low, "x509:") || strings.Contains(low, "tls:"):
		return "TLS verification failed"
	case strings.Contains(low, "permission denied"):
		return "socket or file permission denied"
	case strings.Contains(low, "dial ") || strings.Contains(low, "connection refused") || strings.Contains(low, "no such file") || strings.Contains(low, "no such host") || strings.Contains(low, "connect:"):
		return "endpoint unreachable"
	case strings.Contains(low, "invalid character") || strings.Contains(low, "unexpected end of json") || strings.Contains(low, "cannot unmarshal"):
		return "invalid response from upstream"
	case strings.Contains(low, "kubeconfig"):
		return "invalid kubeconfig configuration"
	default:
		return "upstream request failed"
	}
}
