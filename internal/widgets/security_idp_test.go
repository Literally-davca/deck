package widgets

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"deck/internal/config"
)

func TestCrowdSecWidget(t *testing.T) {
	t.Run("filters CAPI by default, includes with option, respects max_items and warn_threshold", func(t *testing.T) {
		sawUnfiltered := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Api-Key") != "cs-bouncer-secret" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			switch r.URL.Path {
			case "/v1/decisions":
				// Without the origins filter a real LAPI sends the whole community list (megabytes).
				if o := r.URL.Query().Get("origins"); o != "" && o != "crowdsec,cscli,cscli-import,console,lists" {
					t.Errorf("unexpected origins filter %q", o)
				}
				if r.URL.Query().Get("origins") == "" {
					sawUnfiltered++
				}
				_, _ = w.Write([]byte(`[
					{"id":1,"origin":"crowdsec","type":"ban","scope":"Ip","value":"198.51.100.10","duration":"3h59m","scenario":"crowdsecurity/ssh-bf"},
					{"id":2,"origin":"cscli","type":"ban","scope":"Ip","value":"203.0.113.20","duration":"24h","scenario":"crowdsecurity/http-probing"},
					{"id":3,"origin":"CAPI","type":"ban","scope":"Ip","value":"192.0.2.50","duration":"72h","scenario":"crowdsecurity/capi-spam"},
					{"id":4,"origin":"capi","type":"ban","scope":"Ip","value":"192.0.2.51","duration":"72h","scenario":"crowdsecurity/capi-spam"}
				]`))
			case "/v1/alerts":
				if r.URL.Query().Get("since") != "24h" || r.URL.Query().Get("limit") != "20" {
					http.Error(w, "unexpected query", http.StatusBadRequest)
					return
				}
				_, _ = w.Write([]byte(`[
					{"id":10,"scenario":"crowdsecurity/http-probing","created_at":"2026-12-07T12:00:00Z","events_count":9,"source":{"scope":"Ip","value":"203.0.113.20","cn":"DE"}},
					{"id":11,"scenario":"crowdsecurity/http-probing","created_at":"2026-12-07T11:30:00Z","events_count":5,"source":{"scope":"Ip","value":"203.0.113.21","cn":"FR"}},
					{"id":12,"scenario":"crowdsecurity/ssh-bf","created_at":"2026-12-07T11:00:00Z","events_count":4,"source":{"scope":"Ip","value":"198.51.100.10","cn":"US"}}
				]`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		svc := NewService(t.TempDir())
		secrets := &config.Secrets{Keys: map[string]string{"cs_key": "cs-bouncer-secret"}}

		// Default: exclude CAPI, max_items=2, warn_threshold=5
		res := svc.evalCrowdSec(context.Background(), "main", "cs1", &config.WidgetConfig{
			Type:   "crowdsec",
			URL:    srv.URL,
			APIKey: "${secret:cs_key}",
			Options: map[string]any{
				"max_items":      2,
				"warn_threshold": 5,
			},
		}, secrets, true)
		if res.Error != "" {
			t.Fatalf("unexpected error: %s", res.Error)
		}
		data, ok := res.Data.(map[string]any)
		if !ok {
			t.Fatalf("expected map data, got %T", res.Data)
		}
		if data["active_bans"] != 2 {
			t.Fatalf("expected active_bans=2 (CAPI excluded), got %v", data["active_bans"])
		}
		if data["alerts_24h"] != 3 {
			t.Fatalf("expected alerts_24h=3, got %v", data["alerts_24h"])
		}
		if data["top_scenario"] != "crowdsecurity/http-probing" {
			t.Fatalf("expected top_scenario=crowdsecurity/http-probing, got %v", data["top_scenario"])
		}
		if data["warn_threshold"] != 5 {
			t.Fatalf("expected warn_threshold=5, got %v", data["warn_threshold"])
		}
		items, ok := data["items"].([]crowdsecItem)
		if !ok || len(items) != 2 {
			t.Fatalf("expected 2 items, got %#v", data["items"])
		}
		if items[0].Country != "DE" || items[0].Source != "203.0.113.20" {
			t.Fatalf("unexpected first item: %+v", items[0])
		}

		// With include_capi: true and token fallback + max_items=0
		resCAPI := svc.evalCrowdSec(context.Background(), "main", "cs2", &config.WidgetConfig{
			Type:  "crowdsec",
			URL:   srv.URL,
			Token: "${secret:cs_key}",
			Options: map[string]any{
				"include_capi": true,
				"max_items":    0,
			},
		}, secrets, true)
		if resCAPI.Error != "" {
			t.Fatalf("unexpected error with include_capi: %s", resCAPI.Error)
		}
		if sawUnfiltered != 1 {
			t.Fatalf("only include_capi may request the unfiltered list, saw %d such requests", sawUnfiltered)
		}
		dataCAPI := resCAPI.Data.(map[string]any)
		if dataCAPI["active_bans"] != 4 {
			t.Fatalf("expected active_bans=4 with include_capi, got %v", dataCAPI["active_bans"])
		}
		if itemsZero, ok := dataCAPI["items"].([]crowdsecItem); !ok || len(itemsZero) != 0 {
			t.Fatalf("expected 0 items when max_items=0, got %#v", dataCAPI["items"])
		}
	})

	t.Run("handles JSON null decisions and alerts cleanly as zero", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/decisions":
				_, _ = w.Write([]byte("null\n"))
			case "/v1/alerts":
				_, _ = w.Write([]byte("null"))
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		svc := NewService(t.TempDir())
		res := svc.evalCrowdSec(context.Background(), "main", "cs-null", &config.WidgetConfig{
			Type:   "crowdsec",
			URL:    srv.URL,
			APIKey: "raw-key",
		}, &config.Secrets{}, true)
		if res.Error != "" {
			t.Fatalf("expected no error on JSON null, got: %s", res.Error)
		}
		data := res.Data.(map[string]any)
		if data["active_bans"] != 0 {
			t.Fatalf("expected active_bans=0, got %v", data["active_bans"])
		}
		if data["alerts_24h"] != 0 {
			t.Fatalf("expected alerts_24h=0, got %v", data["alerts_24h"])
		}
		if _, hasTop := data["top_scenario"]; hasTop {
			t.Fatalf("expected top_scenario omitted when empty, got %v", data["top_scenario"])
		}
	})

	t.Run("gracefully degrades on 401/403 bouncer-only key for alerts", func(t *testing.T) {
		for _, statusCode := range []int{http.StatusUnauthorized, http.StatusForbidden} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/decisions":
					_, _ = w.Write([]byte(`[
						{"id":1,"origin":"crowdsec","type":"ban","scope":"Ip","value":"198.51.100.77","duration":"3h","scenario":"crowdsecurity/ssh-bf"},
						{"id":2,"origin":"CAPI","type":"ban","scope":"Ip","value":"192.0.2.99","duration":"72h","scenario":"crowdsecurity/capi"}
					]`))
				case "/v1/alerts":
					http.Error(w, "forbidden for bouncer", statusCode)
				default:
					http.NotFound(w, r)
				}
			}))

			svc := NewService(t.TempDir())
			res := svc.evalCrowdSec(context.Background(), "main", "cs-bouncer", &config.WidgetConfig{
				Type:   "crowdsec",
				URL:    srv.URL,
				APIKey: "bouncer-key",
			}, &config.Secrets{}, true)
			srv.Close()

			if res.Error != "" {
				t.Fatalf("status %d: expected graceful degradation, got error: %s", statusCode, res.Error)
			}
			data := res.Data.(map[string]any)
			if data["active_bans"] != 1 {
				t.Fatalf("status %d: expected active_bans=1, got %v", statusCode, data["active_bans"])
			}
			if _, hasAlerts := data["alerts_24h"]; hasAlerts {
				t.Fatalf("status %d: expected alerts_24h omitted when restricted, got %v", statusCode, data["alerts_24h"])
			}
			if data["alerts_restricted"] != true {
				t.Fatalf("status %d: expected alerts_restricted=true, got %v", statusCode, data["alerts_restricted"])
			}
			if data["top_scenario"] != "crowdsecurity/ssh-bf" {
				t.Fatalf("status %d: expected fallback top_scenario from decisions, got %v", statusCode, data["top_scenario"])
			}
			items := data["items"].([]crowdsecItem)
			if len(items) != 1 || items[0].Source != "198.51.100.77" {
				t.Fatalf("status %d: expected fallback items from decisions, got %+v", statusCode, items)
			}
		}
	})

	t.Run("honors insecure_tls option on self-signed TLS server", func(t *testing.T) {
		tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/decisions":
				_, _ = w.Write([]byte(`null`))
			case "/v1/alerts":
				_, _ = w.Write([]byte(`null`))
			}
		}))
		defer tlsSrv.Close()

		svc := NewService(t.TempDir())
		resFail := svc.evalCrowdSec(context.Background(), "main", "cs-tls-fail", &config.WidgetConfig{
			Type:   "crowdsec",
			URL:    tlsSrv.URL,
			APIKey: "k",
		}, &config.Secrets{}, true)
		if resFail.Error == "" {
			t.Fatal("expected TLS verification failure when insecure_tls is false")
		}

		resOK := svc.evalCrowdSec(context.Background(), "main", "cs-tls-ok", &config.WidgetConfig{
			Type:    "crowdsec",
			URL:     tlsSrv.URL,
			APIKey:  "k",
			Options: map[string]any{"insecure_tls": true},
		}, &config.Secrets{}, true)
		if resOK.Error != "" {
			t.Fatalf("expected success with insecure_tls=true, got: %s", resOK.Error)
		}
	})
}

func TestAuthentikWidget(t *testing.T) {
	t.Run("returns aggregate counts and outpost name+healthy only with zero PII", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer ak-secret-token" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			switch r.URL.Path {
			case "/api/v3/core/users/":
				if r.URL.Query().Get("is_active") != "true" || r.URL.Query().Get("page_size") != "1" {
					http.Error(w, "bad query", http.StatusBadRequest)
					return
				}
				_, _ = w.Write([]byte(`{
					"pagination": {"count": 42},
					"results": [{"pk": 1, "username": "alice_secret_user", "email": "alice@example.org", "name": "Alice Doe"}]
				}`))
			case "/api/v3/events/events/":
				// Real API: no date filter, newest first, 100 per page.
				q := r.URL.Query()
				if q.Get("action") != "login_failed" || q.Get("ordering") != "-created" {
					http.Error(w, "bad query", http.StatusBadRequest)
					return
				}
				at := func(age time.Duration) string { return time.Now().UTC().Add(-age).Format(time.RFC3339Nano) }
				ev := func(age time.Duration) string {
					return `{"pk":"ev","created":"` + at(age) + `","client_ip":"198.51.100.88","user":{"username":"bob_attacker","email":"bob@evil.test"}}`
				}
				rows, next := []string{ev(time.Hour), ev(2 * time.Hour), ev(3 * time.Hour), ev(4 * time.Hour)}, 2
				if q.Get("page") == "2" {
					rows, next = []string{ev(5 * time.Hour), ev(6 * time.Hour), ev(23 * time.Hour), ev(25 * time.Hour), ev(720 * time.Hour)}, 3
				} else if q.Get("page") != "1" {
					t.Errorf("kept paging past the 24h boundary: page=%s", q.Get("page"))
				}
				fmt.Fprintf(w, `{"pagination":{"count":900,"next":%d},"results":[%s]}`, next, strings.Join(rows, ","))
			case "/api/v3/outposts/instances/":
				if r.URL.Query().Get("page_size") != "10" {
					http.Error(w, "bad query", http.StatusBadRequest)
					return
				}
				_, _ = w.Write([]byte(`{
					"pagination": {"count": 2},
					"results": [
						{"pk": "op-1", "name": "Proxy Outpost", "config": {"authentik_host": "internal-secret.lan"}},
						{"pk": "op-2", "name": "LDAP Outpost"}
					]
				}`))
			case "/api/v3/outposts/instances/op-1/health/":
				_, _ = w.Write([]byte(`[{"uid":"a","last_seen":"2026-12-07T12:00:00Z","hostname":"internal-secret.lan"}]`))
			case "/api/v3/outposts/instances/op-2/health/":
				_, _ = w.Write([]byte(`[]`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		svc := NewService(t.TempDir())
		secrets := &config.Secrets{Keys: map[string]string{"ak_tok": "ak-secret-token"}}

		res := svc.evalAuthentik(context.Background(), "main", "ak1", &config.WidgetConfig{
			Type:  "authentik",
			URL:   srv.URL,
			Token: "${secret:ak_tok}",
			Options: map[string]any{
				"warn_failed_logins": 3,
			},
		}, secrets, true)
		if res.Error != "" {
			t.Fatalf("unexpected error: %s", res.Error)
		}

		rawJSON, err := json.Marshal(res.Data)
		if err != nil {
			t.Fatalf("failed to marshal response: %v", err)
		}
		payload := string(rawJSON)

		// Strict privacy check: no PII or internal outpost config leaked.
		for _, forbidden := range []string{
			"alice_secret_user",
			"alice@example.org",
			"Alice Doe",
			"198.51.100.88",
			"bob_attacker",
			"bob@evil.test",
			"internal-secret.lan",
			"op-1",
			"op-2",
		} {
			if strings.Contains(payload, forbidden) {
				t.Fatalf("PII/internal field %q leaked in payload: %s", forbidden, payload)
			}
		}

		data := res.Data.(map[string]any)
		if data["active_users"] != 42 {
			t.Fatalf("expected active_users=42, got %v", data["active_users"])
		}
		if data["failed_logins_24h"] != 7 {
			t.Fatalf("expected failed_logins_24h=7, got %v", data["failed_logins_24h"])
		}
		if data["warn_failed_logins"] != 3 {
			t.Fatalf("expected warn_failed_logins=3, got %v", data["warn_failed_logins"])
		}
		if data["outposts_healthy"] != 1 || data["outposts_total"] != 2 {
			t.Fatalf("expected 1/2 outposts healthy, got %v/%v", data["outposts_healthy"], data["outposts_total"])
		}
		outposts, ok := data["outposts"].([]authentikOutpost)
		if !ok || len(outposts) != 2 {
			t.Fatalf("expected 2 outposts, got %#v", data["outposts"])
		}
		if outposts[0].Name != "Proxy Outpost" || !outposts[0].Healthy {
			t.Fatalf("unexpected outpost[0]: %+v", outposts[0])
		}
		if outposts[1].Name != "LDAP Outpost" || outposts[1].Healthy {
			t.Fatalf("unexpected outpost[1]: %+v", outposts[1])
		}
	})

	t.Run("gracefully omits 403 sub-endpoints and omits empty outposts", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v3/core/users/":
				_, _ = w.Write([]byte(`{"pagination":{"count":15},"results":[]}`))
			case "/api/v3/events/events/":
				http.Error(w, "forbidden", http.StatusForbidden)
			case "/api/v3/outposts/instances/":
				_, _ = w.Write([]byte(`{"pagination":{"count":0},"results":[]}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		svc := NewService(t.TempDir())
		res := svc.evalAuthentik(context.Background(), "main", "ak-partial", &config.WidgetConfig{
			Type:   "authentik",
			URL:    srv.URL,
			APIKey: "tok-via-apikey",
		}, &config.Secrets{}, true)
		if res.Error != "" {
			t.Fatalf("expected graceful degradation on 403 events, got: %s", res.Error)
		}
		data := res.Data.(map[string]any)
		if data["active_users"] != 15 {
			t.Fatalf("expected active_users=15, got %v", data["active_users"])
		}
		if _, exists := data["failed_logins_24h"]; exists {
			t.Fatalf("expected failed_logins_24h omitted on 403, got %v", data["failed_logins_24h"])
		}
		if _, exists := data["outposts"]; exists {
			t.Fatalf("expected outposts omitted when empty, got %v", data["outposts"])
		}
		metrics := data["metrics"].([]MetricItem)
		if len(metrics) != 1 || metrics[0].Label != "Active users" {
			t.Fatalf("expected only Active users metric, got %+v", metrics)
		}
	})

	t.Run("does not report outpost health it may not read", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v3/core/users/":
				_, _ = w.Write([]byte(`{"pagination":{"count":1},"results":[]}`))
			case "/api/v3/events/events/":
				_, _ = w.Write([]byte(`{"pagination":{"count":0},"results":[]}`))
			case "/api/v3/outposts/instances/":
				_, _ = w.Write([]byte(`{"results":[{"pk":"op-1","name":"Proxy"}]}`))
			default:
				http.Error(w, "forbidden", http.StatusForbidden)
			}
		}))
		defer srv.Close()

		res := NewService(t.TempDir()).evalAuthentik(context.Background(), "main", "ak-nohealth", &config.WidgetConfig{Type: "authentik", URL: srv.URL, Token: "t"}, &config.Secrets{}, true)
		if res.Error != "" {
			t.Fatalf("unexpected error: %s", res.Error)
		}
		data := res.Data.(map[string]any)
		if _, ok := data["outposts"]; ok {
			t.Fatalf("outposts reported without health: %v", data["outposts"])
		}
		if data["failed_logins_24h"] != 0 {
			t.Fatalf("expected 0 failed logins, got %v", data["failed_logins_24h"])
		}
	})

	t.Run("fails when all sub-endpoints return 403", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "forbidden", http.StatusForbidden)
		}))
		defer srv.Close()

		svc := NewService(t.TempDir())
		res := svc.evalAuthentik(context.Background(), "main", "ak-all403", &config.WidgetConfig{
			Type:  "authentik",
			URL:   srv.URL,
			Token: "bad-scope",
		}, &config.Secrets{}, true)
		if res.Error == "" || !strings.Contains(res.Error, "403") {
			t.Fatalf("expected 403 error when all sub-endpoints forbidden, got: %q", res.Error)
		}
	})

	t.Run("honors insecure_tls option on self-signed TLS server", func(t *testing.T) {
		tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v3/core/users/":
				_, _ = w.Write([]byte(`{"pagination":{"count":3},"results":[]}`))
			case "/api/v3/events/events/":
				_, _ = w.Write([]byte(`{"pagination":{"count":0},"results":[]}`))
			case "/api/v3/outposts/instances/":
				_, _ = w.Write([]byte(`{"pagination":{"count":0},"results":[]}`))
			}
		}))
		defer tlsSrv.Close()

		svc := NewService(t.TempDir())
		resFail := svc.evalAuthentik(context.Background(), "main", "ak-tls-fail", &config.WidgetConfig{
			Type:  "authentik",
			URL:   tlsSrv.URL,
			Token: "tok",
		}, &config.Secrets{}, true)
		if resFail.Error == "" {
			t.Fatal("expected TLS verification failure when insecure_tls is false")
		}

		resOK := svc.evalAuthentik(context.Background(), "main", "ak-tls-ok", &config.WidgetConfig{
			Type:    "authentik",
			URL:     tlsSrv.URL,
			Token:   "tok",
			Options: map[string]any{"insecure_tls": true},
		}, &config.Secrets{}, true)
		if resOK.Error != "" {
			t.Fatalf("expected success with insecure_tls=true, got: %s", resOK.Error)
		}
	})
}
