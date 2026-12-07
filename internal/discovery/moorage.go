package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// MoorageSummary mirrors Moorage's /api/integrations/summary response payload.
type MoorageSummary struct {
	GeneratedAt string         `json:"generatedAt"`
	Summary     MoorageTotals  `json:"summary"`
	Hosts       []MoorageHost  `json:"hosts"`
	Stacks      []MoorageStack `json:"stacks"`
	Checks      []MoorageCheck `json:"checks"`
}

type MoorageTotals struct {
	HostsOnline      int `json:"hostsOnline"`
	HostsTotal       int `json:"hostsTotal"`
	StacksRunning    int `json:"stacksRunning"`
	StacksPartial    int `json:"stacksPartial"`
	StacksStopped    int `json:"stacksStopped"`
	StacksTotal      int `json:"stacksTotal"`
	UpdatesAvailable int `json:"updatesAvailable"`
	ChecksUp         int `json:"checksUp"`
	ChecksDown       int `json:"checksDown"`
	ChecksTotal      int `json:"checksTotal"`
}

type MoorageHost struct {
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	Online           bool    `json:"online"`
	CPUPercent       float64 `json:"cpuPercent"`
	RAMPercent       float64 `json:"ramPercent"`
	DiskPercent      float64 `json:"diskPercent"`
	RunningStacks    int     `json:"runningStacks"`
	UpdatesAvailable int     `json:"updatesAvailable"`
}

type MoorageStack struct {
	HostName        string  `json:"hostName"`
	Name            string  `json:"name"`
	State           string  `json:"state"`
	UpdateAvailable bool    `json:"updateAvailable"`
	CPUPercent      float64 `json:"cpuPercent"`
	RAMMB           float64 `json:"ramMb"`
}

type MoorageCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // up | down, where down only means "not up"
	// up | down | pending | paused | silenced | maintenance | unknown
	MonitorStatus string `json:"monitorStatus,omitempty"`
}

// MoorageTimeout is generous: Moorage samples container stats while it builds the summary.
const MoorageTimeout = 20 * time.Second

// FetchMoorageSummary fetches Moorage's read-only integration summary either over a local
// Unix domain socket (moorage.sock / widget.sock) or HTTP Bearer endpoint.
func FetchMoorageSummary(ctx context.Context, socketPath, baseURL, token string) (MoorageSummary, error) {
	var (
		client *http.Client
		target string
	)
	if strings.TrimSpace(socketPath) != "" {
		tr := &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socketPath)
			},
		}
		client = &http.Client{Timeout: MoorageTimeout, Transport: tr}
		target = "http://unix/api/integrations/summary"
	} else if strings.TrimSpace(baseURL) != "" {
		client = &http.Client{Timeout: MoorageTimeout}
		target = strings.TrimRight(strings.TrimSpace(baseURL), "/") + "/api/integrations/summary"
	} else {
		return MoorageSummary{}, errors.New("moorage socket or url must be configured")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return MoorageSummary{}, err
	}
	req.Header.Set("Accept", "application/json")
	if strings.TrimSpace(token) != "" && strings.TrimSpace(socketPath) == "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	}

	resp, err := client.Do(req)
	if err != nil {
		return MoorageSummary{}, errors.New("moorage " + SanitizeDiscoveryError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return MoorageSummary{}, errors.New("moorage rejected widget token (401/403)")
	}
	if resp.StatusCode != http.StatusOK {
		return MoorageSummary{}, fmt.Errorf("moorage HTTP %d", resp.StatusCode)
	}
	var out MoorageSummary
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2*1024*1024)).Decode(&out); err != nil {
		return MoorageSummary{}, errors.New("moorage " + SanitizeDiscoveryError(err))
	}
	return out, nil
}
