package discovery

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"deck/internal/config"
)

func TestDockerLabelDiscoveryAndYAMLMerge(t *testing.T) {
	dockerMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/containers/json" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`[
			{"Id":"aaa111222333","Names":["/jellyfin"],"Image":"jellyfin/jellyfin","State":"running","Status":"Up 2h","Labels":{"homepage.name":"Jellyfin","homepage.group":"Media","homepage.href":"https://jelly.lan"}},
			{"Id":"bbb111222333","Names":["/grafana"],"Image":"grafana/grafana","State":"running","Status":"Up 2h","Labels":{"deck.enable":"true","deck.name":"Grafana","deck.group":"Monitoring","deck.href":"https://grafana.lan"}}
		]`))
	}))
	defer dockerMock.Close()

	cfg := &config.DeckConfig{
		Discovery: config.DiscoveryConfig{
			Docker: []config.DockerSourceConfig{{Name: "local", Host: dockerMock.URL}},
		},
		Groups: []config.GroupConfig{{
			Name: "Media",
			Items: []config.ItemConfig{{
				ID:        "custom-jelly",
				Name:      "My Jellyfin Override",
				Container: "jellyfin",
				Href:      "https://override.lan",
			}},
		}},
	}

	disc, errMsg := DiscoverGroups(context.Background(), cfg, nil)
	if errMsg != "" {
		t.Fatalf("DiscoverGroups error: %s", errMsg)
	}
	merged := MergeBoardWithDiscovery(cfg.Groups, disc)
	if len(merged) != 2 {
		t.Fatalf("expected 2 groups (Media + Monitoring), got %d", len(merged))
	}
	if len(merged[0].Items) != 1 || merged[0].Items[0].Name != "My Jellyfin Override" {
		t.Fatalf("expected YAML entry to override discovered jellyfin without duplicate: %+v", merged[0].Items)
	}
	if merged[1].Name != "Monitoring" || merged[1].Items[0].Name != "Grafana" {
		t.Fatalf("expected Grafana discovered in Monitoring, got %+v", merged[1])
	}
}

func TestMoorageHTTPFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer mwg_test" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"summary":{"hostsOnline":1,"hostsTotal":1,"stacksRunning":4,"stacksTotal":4,"updatesAvailable":1}}`))
	}))
	defer srv.Close()

	sum, err := FetchMoorageSummary(context.Background(), "", srv.URL, "mwg_test")
	if err != nil {
		t.Fatalf("FetchMoorageSummary: %v", err)
	}
	if sum.Summary.StacksRunning != 4 || sum.Summary.UpdatesAvailable != 1 {
		t.Fatalf("unexpected Moorage summary: %+v", sum.Summary)
	}
}
