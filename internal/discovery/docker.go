package discovery

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"deck/internal/config"
)

// ContainerInfo represents a read-only container discovered via Docker/Podman API.
type ContainerInfo struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Image      string            `json:"image"`
	State      string            `json:"state"`
	Status     string            `json:"status"`
	Source     string            `json:"source"`
	CPUPercent float64           `json:"cpu_percent,omitempty"`
	RAMMB      float64           `json:"ram_mb,omitempty"`
	Labels     map[string]string `json:"-"`
	Port       int               `json:"-"` // lowest published TCP port that could serve a web UI
}

// DiscoveredService holds a service tile extracted from container labels.
type DiscoveredService struct {
	Group string
	Item  config.ItemConfig
}

type dockerRawContainer struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	Image  string            `json:"Image"`
	State  string            `json:"State"`
	Status string            `json:"Status"`
	Labels map[string]string `json:"Labels"`
	Ports  []struct {
		PublicPort int    `json:"PublicPort"`
		Type       string `json:"Type"`
	} `json:"Ports"`
}

type dockerStatsCacheEntry struct {
	fetchedAt time.Time
	items     []ContainerInfo
}

var (
	dockerCacheMu sync.Mutex
	dockerCache   = map[string]dockerStatsCacheEntry{}
)

// CollectContainers queries configured Docker/Podman targets strictly read-only (with 15s cache).
func CollectContainers(ctx context.Context, cfg *config.DeckConfig, secrets *config.Secrets) ([]ContainerInfo, error) {
	if cfg == nil || len(cfg.Discovery.Docker) == 0 {
		return nil, nil
	}
	var all []ContainerInfo
	var firstErr error
	for _, src := range cfg.Discovery.Docker {
		cacheKey := fmt.Sprintf("%s|%s|%s|%v|%v", src.Name, src.Socket, src.Host, src.ShowStopped, src.IncludeStats)
		dockerCacheMu.Lock()
		entry, ok := dockerCache[cacheKey]
		dockerCacheMu.Unlock()
		if ok && time.Since(entry.fetchedAt) < discoveryCacheTTL {
			all = append(all, entry.items...)
			continue
		}
		list, err := queryDockerContainers(ctx, src, secrets, src.IncludeStats)
		if err != nil {
			if firstErr == nil {
				firstErr = errors.New(SanitizeDiscoveryError(err))
			}
			continue
		}
		dockerCacheMu.Lock()
		dockerCache[cacheKey] = dockerStatsCacheEntry{fetchedAt: time.Now(), items: append([]ContainerInfo(nil), list...)}
		dockerCacheMu.Unlock()
		all = append(all, list...)
	}
	if len(all) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return all, nil
}

func dockerDiscoveryCacheKey(sources []config.DockerSourceConfig) string {
	var b strings.Builder
	b.WriteString("docker:")
	for _, s := range sources {
		b.WriteString(s.Name)
		b.WriteByte('|')
		b.WriteString(s.Socket)
		b.WriteByte('|')
		b.WriteString(s.Host)
		b.WriteByte('|')
		b.WriteString(strconv.FormatBool(s.ShowStopped))
		b.WriteByte('|')
		b.WriteString(strconv.FormatBool(s.AllowWidgetLabels))
		b.WriteByte('|')
		b.WriteString(strings.Join(s.Namespaces, ","))
		b.WriteByte(';')
	}
	return b.String()
}

// DiscoverGroups converts container labels (deck.*, homepage.*, glance.*, traefik.*) into Deck groups
// using singleflight + 15s SWR cache without blocking on per-container Docker stats calls.
func DiscoverGroups(ctx context.Context, cfg *config.DeckConfig, secrets *config.Secrets) ([]config.GroupConfig, string) {
	if cfg == nil || len(cfg.Discovery.Docker) == 0 {
		return nil, ""
	}
	key := dockerDiscoveryCacheKey(cfg.Discovery.Docker)
	sources := append([]config.DockerSourceConfig(nil), cfg.Discovery.Docker...)
	return fetchGroupsCached(ctx, key, "docker", 4*time.Second, func(bgCtx context.Context) ([]config.GroupConfig, string) {
		var errs []string
		grouped := map[string][]config.ItemConfig{}
		var groupOrder []string

		for _, src := range sources {
			containers, err := queryDockerContainers(bgCtx, src, secrets, false)
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: %s", fallbackName(src.Name), SanitizeDiscoveryError(err)))
				continue
			}
			for _, c := range containers {
				svc, ok := parseContainerLabels(c, src.Namespaces, src.AllowWidgetLabels)
				if !ok {
					continue
				}
				svc.Item.Discovered = true
				if _, seen := grouped[svc.Group]; !seen {
					groupOrder = append(groupOrder, svc.Group)
				}
				grouped[svc.Group] = append(grouped[svc.Group], svc.Item)
			}
		}

		sort.Strings(groupOrder)
		out := make([]config.GroupConfig, 0, len(groupOrder))
		for _, g := range groupOrder {
			out = append(out, config.GroupConfig{
				Name:  g,
				Items: grouped[g],
			})
		}
		return out, strings.Join(errs, "; ")
	})
}

// MergeBoardWithDiscovery appends discovered items onto explicit board groups with YAML winning on id/container collisions.
func MergeBoardWithDiscovery(explicit []config.GroupConfig, discovered []config.GroupConfig) []config.GroupConfig {
	if len(discovered) == 0 {
		return explicit
	}
	seenID := map[string]bool{}
	seenCont := map[string]bool{}
	groupIdx := map[string]int{}
	out := make([]config.GroupConfig, len(explicit))
	for i, g := range explicit {
		gc := g
		gc.Items = append([]config.ItemConfig(nil), g.Items...)
		out[i] = gc
		groupIdx[strings.ToLower(g.Name)] = i
		for _, it := range g.Items {
			if it.ID != "" {
				seenID[it.ID] = true
			}
			if it.Container != "" {
				seenCont[it.Container] = true
			}
		}
	}

	for _, dg := range discovered {
		for _, it := range dg.Items {
			if (it.ID != "" && seenID[it.ID]) || (it.Container != "" && seenCont[it.Container]) {
				continue
			}
			k := strings.ToLower(dg.Name)
			if idx, ok := groupIdx[k]; ok {
				out[idx].Items = append(out[idx].Items, it)
			} else {
				groupIdx[k] = len(out)
				out = append(out, config.GroupConfig{Name: dg.Name, Items: []config.ItemConfig{it}})
			}
		}
	}
	return out
}

func parseContainerLabels(c ContainerInfo, namespaces []string, allowWidgetLabels bool) (DiscoveredService, bool) {
	l := c.Labels
	if len(l) == 0 {
		return DiscoveredService{}, false
	}
	allowNS := func(ns string) bool {
		if len(namespaces) == 0 {
			return true
		}
		for _, n := range namespaces {
			if strings.EqualFold(n, ns) {
				return true
			}
		}
		return false
	}

	var svc DiscoveredService
	svc.Item.Container = c.Name
	svc.Item.ID = "docker-" + c.Name

	switch {
	case allowNS("deck") && strings.EqualFold(l["deck.enable"], "true"):
		svc.Group = fallbackName(l["deck.group"], "Docker")
		svc.Item.Name = fallbackName(l["deck.name"], c.Name)
		svc.Item.Href = l["deck.href"]
		svc.Item.Icon = l["deck.icon"]
		svc.Item.Description = l["deck.description"]
		if wType := l["deck.widget.type"]; allowWidgetLabels && wType != "" {
			svc.Item.Widget = &config.WidgetConfig{
				Type:   wType,
				URL:    l["deck.widget.url"],
				APIKey: l["deck.widget.api_key"],
			}
		}
	case allowNS("homepage") && l["homepage.name"] != "" && l["homepage.group"] != "":
		svc.Group = l["homepage.group"]
		svc.Item.Name = l["homepage.name"]
		svc.Item.Href = l["homepage.href"]
		svc.Item.Icon = l["homepage.icon"]
		svc.Item.Description = l["homepage.description"]
		if wType := l["homepage.widget.type"]; allowWidgetLabels && wType != "" {
			svc.Item.Widget = &config.WidgetConfig{
				Type:   wType,
				URL:    l["homepage.widget.url"],
				APIKey: l["homepage.widget.key"],
			}
		}
	case allowNS("glance") && l["glance.name"] != "" && !strings.EqualFold(l["glance.hide"], "true"):
		svc.Group = fallbackName(l["glance.category"], "Docker")
		svc.Item.Name = l["glance.name"]
		svc.Item.Href = l["glance.url"]
		svc.Item.Icon = l["glance.icon"]
		svc.Item.Description = l["glance.description"]
	case allowNS("traefik") && strings.EqualFold(l["traefik.enable"], "true"):
		href := extractTraefikHostURL(l)
		if href == "" {
			return DiscoveredService{}, false
		}
		svc.Group = "Services"
		svc.Item.Name = c.Name
		svc.Item.Href = href
	default:
		return DiscoveredService{}, false
	}

	if svc.Item.Href == "" {
		svc.Item.Href = extractTraefikHostURL(l)
	}
	if svc.Item.Href != "" && !config.IsSafeHref(svc.Item.Href) {
		svc.Item.Href = ""
	}
	return svc, svc.Item.Name != ""
}

func extractTraefikHostURL(labels map[string]string) string {
	for k, v := range labels {
		if strings.HasPrefix(k, "traefik.http.routers.") && strings.HasSuffix(k, ".rule") {
			if idx := strings.Index(v, "Host(`"); idx >= 0 {
				rest := v[idx+len("Host(`"):]
				if end := strings.IndexByte(rest, '`'); end > 0 {
					return "https://" + rest[:end]
				}
			}
		}
	}
	return ""
}

func queryDockerContainers(ctx context.Context, src config.DockerSourceConfig, _ *config.Secrets, withStats bool) ([]ContainerInfo, error) {
	client, baseURL, err := dockerHTTPClient(src)
	if err != nil {
		return nil, err
	}
	q := "/containers/json"
	if src.ShowStopped {
		q += "?all=1"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+q, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("docker API HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}
	var raw []dockerRawContainer
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	out := make([]ContainerInfo, 0, len(raw))
	for _, rc := range raw {
		name := rc.ID[:minInt(12, len(rc.ID))]
		if len(rc.Names) > 0 {
			name = strings.TrimPrefix(rc.Names[0], "/")
		}
		port := 0
		for _, p := range rc.Ports {
			notWeb := p.PublicPort == 22 || p.PublicPort == 25 || p.PublicPort == 53
			if p.Type == "tcp" && p.PublicPort > 0 && !notWeb && (port == 0 || p.PublicPort < port) {
				port = p.PublicPort
			}
		}
		out = append(out, ContainerInfo{
			Port:   port,
			ID:     rc.ID[:minInt(12, len(rc.ID))],
			Name:   name,
			Image:  rc.Image,
			State:  rc.State,
			Status: rc.Status,
			Source: fallbackName(src.Name, "local"),
			Labels: rc.Labels,
		})
	}
	if withStats {
		populateDockerStatsBounded(ctx, client, baseURL, out)
	}
	return out, nil
}

func populateDockerStatsBounded(ctx context.Context, client *http.Client, baseURL string, items []ContainerInfo) {
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i := range items {
		if items[i].State != "running" {
			continue
		}
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			sCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
			defer cancel()
			req, _ := http.NewRequestWithContext(sCtx, http.MethodGet, baseURL+"/containers/"+items[idx].ID+"/stats?stream=false", nil)
			resp, err := client.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return
			}
			var st struct {
				MemoryStats struct {
					Usage uint64            `json:"usage"`
					Stats map[string]uint64 `json:"stats"`
				} `json:"memory_stats"`
				CPUStats struct {
					CPUUsage struct {
						TotalUsage  uint64   `json:"total_usage"`
						PercpuUsage []uint64 `json:"percpu_usage"`
					} `json:"cpu_usage"`
					SystemCPUUsage uint64 `json:"system_cpu_usage"`
					OnlineCPUs     uint64 `json:"online_cpus"`
				} `json:"cpu_stats"`
				PreCPUStats struct {
					CPUUsage struct {
						TotalUsage uint64 `json:"total_usage"`
					} `json:"cpu_usage"`
					SystemCPUUsage uint64 `json:"system_cpu_usage"`
				} `json:"precpu_stats"`
			}
			if json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&st) == nil {
				pageCache := st.MemoryStats.Stats["inactive_file"]
				if pageCache == 0 {
					pageCache = st.MemoryStats.Stats["total_inactive_file"]
				}
				if pageCache == 0 {
					pageCache = st.MemoryStats.Stats["cache"]
				}
				used := st.MemoryStats.Usage
				if pageCache < used {
					used -= pageCache
				}
				items[idx].RAMMB = float64(used) / (1024 * 1024)

				if st.CPUStats.CPUUsage.TotalUsage > st.PreCPUStats.CPUUsage.TotalUsage &&
					st.CPUStats.SystemCPUUsage > st.PreCPUStats.SystemCPUUsage {
					cpuDelta := float64(st.CPUStats.CPUUsage.TotalUsage - st.PreCPUStats.CPUUsage.TotalUsage)
					sysDelta := float64(st.CPUStats.SystemCPUUsage - st.PreCPUStats.SystemCPUUsage)
					cpus := float64(st.CPUStats.OnlineCPUs)
					if cpus <= 0 {
						cpus = float64(len(st.CPUStats.CPUUsage.PercpuUsage))
					}
					if cpus <= 0 {
						cpus = 1
					}
					items[idx].CPUPercent = (cpuDelta / sysDelta) * cpus * 100.0
				}
			}
		}(i)
	}
	wg.Wait()
}

func dockerHTTPClient(src config.DockerSourceConfig) (*http.Client, string, error) {
	if src.Socket != "" {
		tr := &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", src.Socket)
			},
		}
		return &http.Client{Timeout: 5 * time.Second, Transport: tr}, "http://docker", nil
	}
	if src.Host == "" {
		return nil, "", errors.New("docker socket or host is required")
	}
	u, err := url.Parse(src.Host)
	if err != nil {
		return nil, "", err
	}
	if u.Scheme == "tcp" {
		u.Scheme = "http"
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if src.TLSCA != "" {
		caPEM, err := os.ReadFile(src.TLSCA)
		if err != nil {
			return nil, "", err
		}
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM(caPEM)
		tlsCfg := &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
		if src.TLSCert != "" && src.TLSKey != "" {
			cert, err := tls.LoadX509KeyPair(src.TLSCert, src.TLSKey)
			if err != nil {
				return nil, "", err
			}
			tlsCfg.Certificates = []tls.Certificate{cert}
		}
		tr.TLSClientConfig = tlsCfg
		u.Scheme = "https"
	}
	return &http.Client{Timeout: 5 * time.Second, Transport: tr}, strings.TrimRight(u.String(), "/"), nil
}

func fallbackName(v string, d ...string) string {
	if strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	if len(d) > 0 {
		return d[0]
	}
	return "default"
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

var _ = strconv.Itoa
