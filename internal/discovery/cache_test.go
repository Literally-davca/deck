package discovery

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"deck/internal/config"
)

func TestDiscoveryCacheSingleflightBoundedWaitAndSanitizedErrors(t *testing.T) {
	ResetCache()
	defer ResetCache()

	// 1. Docker discovery caches /containers/json (5 calls = 1 upstream request) & strips javascript: hrefs.
	var dockerHits atomic.Int32
	dockerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/containers/json" {
			dockerHits.Add(1)
			_, _ = w.Write([]byte(`[
				{"Id":"abc123456789","Names":["/evil-app"],"Image":"nginx","State":"running","Status":"Up","Labels":{
					"deck.enable":"true",
					"deck.name":"Evil App",
					"deck.group":"Apps",
					"deck.href":"javascript:alert(1)"
				}}
			]`))
			return
		}
		http.NotFound(w, r)
	}))
	defer dockerSrv.Close()

	dockerCfg := &config.DeckConfig{
		Discovery: config.DiscoveryConfig{
			Docker: []config.DockerSourceConfig{{Name: "local", Host: dockerSrv.URL}},
		},
	}
	for i := 0; i < 5; i++ {
		groups, warn := DiscoverGroups(context.Background(), dockerCfg, nil)
		if warn != "" {
			t.Fatalf("unexpected docker warn: %s", warn)
		}
		if len(groups) != 1 || len(groups[0].Items) != 1 {
			t.Fatalf("expected 1 discovered docker item, got %+v", groups)
		}
		if groups[0].Items[0].Href != "" {
			t.Fatalf("expected javascript: href stripped server-side, got %q", groups[0].Items[0].Href)
		}
	}
	if hits := dockerHits.Load(); hits != 1 {
		t.Fatalf("expected Docker /containers/json cached to 1 hit across 5 calls, got %d", hits)
	}

	// 2. Hanging Kubernetes API: 10 parallel DiscoverKubernetesGroups calls finish in < 2.5s (bounded cold wait),
	// fire only 1 singleflight fan-out (<= 3 requests total), and never leak internal host:port in warning!
	var k8sHits atomic.Int32
	blockCh := make(chan struct{})
	hangingK8s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k8sHits.Add(1)
		select {
		case <-blockCh:
		case <-r.Context().Done():
		}
	}))
	defer func() {
		close(blockCh)
		hangingK8s.Close()
	}()

	k8sCfg := &config.DeckConfig{
		Discovery: config.DiscoveryConfig{
			Kubernetes: []config.KubernetesSourceConfig{{Name: "lab-k8s", APIServer: hangingK8s.URL}},
		},
	}

	start := time.Now()
	var wg sync.WaitGroup
	warns := make([]string, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, warns[idx] = DiscoverKubernetesGroups(context.Background(), k8sCfg, nil)
		}(i)
	}
	wg.Wait()
	elapsed := time.Since(start)
	if elapsed > 2800*time.Millisecond {
		t.Fatalf("expected bounded cold-miss discovery wait (<= ~1.5s), took %v", elapsed)
	}
	if hits := k8sHits.Load(); hits > 3 {
		t.Fatalf("expected singleflight to limit 10 parallel K8s calls to <= 3 upstream requests, got %d", hits)
	}
	for _, w := range warns {
		if strings.Contains(w, "127.0.0.1") || strings.Contains(w, hangingK8s.URL) {
			t.Fatalf("k8s warning leaked internal URL/IP: %q", w)
		}
	}

	// 3. Unreachable Moorage unix socket error must NOT leak http://unix/... or filesystem socket path.
	_, mErr := FetchMoorageSummary(context.Background(), "/nonexistent/secret-dir/moorage-widget.sock", "", "")
	if mErr == nil {
		t.Fatal("expected error for nonexistent moorage socket")
	}
	if strings.Contains(mErr.Error(), "http://unix") || strings.Contains(mErr.Error(), "secret-dir") || strings.Contains(mErr.Error(), "moorage-widget.sock") {
		t.Fatalf("moorage error leaked internal socket/url details: %q", mErr.Error())
	}

	// 4. Unreachable Docker socket warning must NOT leak socket path.
	badDockerCfg := &config.DeckConfig{
		Discovery: config.DiscoveryConfig{
			Docker: []config.DockerSourceConfig{{Name: "broken", Socket: "/var/run/secret-path/docker.sock"}},
		},
	}
	_, dWarn := DiscoverGroups(context.Background(), badDockerCfg, nil)
	if dWarn == "" {
		t.Fatal("expected docker warning for missing socket")
	}
	if strings.Contains(dWarn, "secret-path") || strings.Contains(dWarn, "docker.sock") || strings.Contains(dWarn, "http://docker") {
		t.Fatalf("docker warning leaked internal path/url: %q", dWarn)
	}
}
