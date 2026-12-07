package widgets

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"deck/internal/config"
)

func TestProductivityAndNetworkWidgetPack(t *testing.T) {
	recentHandshake := time.Now().UTC().Add(-30 * time.Second).Format(time.RFC3339)
	oldHandshake := time.Now().UTC().Add(-15 * time.Minute).Format(time.RFC3339)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/server/statistics": // Immich
			if r.Header.Get("x-api-key") != "immich-k" {
				http.Error(w, "unauth", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"photos":1200,"videos":45,"usage":10737418240}`))
		case "/api/statistics/": // Paperless-ngx
			if r.Header.Get("Authorization") != "Token paper-k" {
				http.Error(w, "unauth", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"documents_total":512,"documents_inbox":4,"tag_count":19}`))
		case "/ocs/v2.php/apps/serverinfo/api/v1/info": // Nextcloud
			if r.Header.Get("NC-Token") != "nc-tok" || r.Header.Get("OCS-APIRequest") != "true" {
				http.Error(w, "unauth", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"ocs":{"data":{"nextcloud":{"system":{"version":"30.0.4","freespace":214748364800,"apps":{"num_updates_available":2}},"storage":{"num_users":5}},"activeUsers":{"last24hours":2}}}}`))
		case "/api/v1/user/repos": // Gitea / Forgejo
			if r.Header.Get("Authorization") != "token git-tok" {
				http.Error(w, "unauth", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`[{"open_issues_count":3},{"open_issues_count":2}]`))
		case "/api/v1/notifications": // Gitea notifications
			_, _ = w.Write([]byte(`[{"unread":true},{"unread":false}]`))
		case "/api/overview": // Traefik
			_, _ = w.Write([]byte(`{"http":{"routers":{"total":14,"errors":1},"services":{"total":11},"middlewares":{"total":6}}}`))
		case "/api/tokens": // NPM login
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["identity"] != "admin@lan" || body["secret"] != "npm-pass" {
				http.Error(w, "unauth", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"token":"npm-jwt-1"}`))
		case "/api/nginx/proxy-hosts": // NPM hosts
			if r.Header.Get("Authorization") != "Bearer npm-jwt-1" {
				http.Error(w, "unauth", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`[{"enabled":true,"certificate_id":3},{"enabled":false,"certificate_id":0}]`))
		case "/api/auth/login": // UniFi OS login
			http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "unifi-sess", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/proxy/network/api/s/default/stat/health": // UniFi health
			if c, err := r.Cookie("TOKEN"); err != nil || c.Value != "unifi-sess" {
				http.Error(w, "unauth", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"subsystem":"wan","status":"ok"},{"subsystem":"wlan","num_user":18,"num_adopted":3},{"subsystem":"lan","num_user":7,"num_adopted":2}]}`))
		case "/api/routes/gateway/status": // OPNsense
			want := "Basic " + base64.StdEncoding.EncodeToString([]byte("opn-key:opn-sec"))
			if r.Header.Get("Authorization") != want {
				http.Error(w, "unauth", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"items":[{"name":"WAN_DHCP","status":"none","status_translated":"Online","delay":"5.1 ms","loss":"0.0 %"},{"name":"WAN2","status":"down","status_translated":"Offline","delay":"~","loss":"100 %"}]}`))
		case "/api/session": // wg-easy login
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["password"] != "wg-pass" {
				http.Error(w, "unauth", http.StatusUnauthorized)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "connect.sid", Value: "wg-sess", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/wireguard/client": // wg-easy clients
			if c, err := r.Cookie("connect.sid"); err != nil || c.Value != "wg-sess" {
				http.Error(w, "unauth", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`[{"enabled":true,"latestHandshakeAt":"` + recentHandshake + `","transferRx":1048576,"transferTx":2097152},{"enabled":true,"latestHandshakeAt":"` + oldHandshake + `","transferRx":1048576,"transferTx":0}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := NewService(t.TempDir())
	secrets := &config.Secrets{Keys: map[string]string{
		"immich":  "immich-k",
		"paper":   "paper-k",
		"nc":      "nc-tok",
		"git":     "git-tok",
		"npm_u":   "admin@lan",
		"npm_p":   "npm-pass",
		"unifi_u": "ubnt",
		"unifi_p": "ubntpass",
		"opn_k":   "opn-key",
		"opn_s":   "opn-sec",
		"wg_p":    "wg-pass",
	}}
	board := &config.BoardSpec{Slug: "main"}
	cfg := &config.DeckConfig{}

	cases := []struct {
		id       string
		widget   *config.WidgetConfig
		wantText []string
	}{
		{
			id:       "immich",
			widget:   &config.WidgetConfig{Type: "immich", URL: srv.URL, APIKey: "${secret:immich}"},
			wantText: []string{"1200", "45", "10.0 GB"},
		},
		{
			id:       "paperless",
			widget:   &config.WidgetConfig{Type: "paperless", URL: srv.URL, Token: "${secret:paper}"},
			wantText: []string{"512", "4", "19"},
		},
		{
			id:       "nextcloud",
			widget:   &config.WidgetConfig{Type: "nextcloud", URL: srv.URL, Token: "${secret:nc}"},
			wantText: []string{"30.0.4", "200.0 GB", "2/5", "Updates"},
		},
		{
			id:       "gitea",
			widget:   &config.WidgetConfig{Type: "gitea", URL: srv.URL, Token: "${secret:git}"},
			wantText: []string{`"Repos","value":"2"`, `"Unread","value":"1"`, `"Issues","value":"5"`},
		},
		{
			id:       "traefik",
			widget:   &config.WidgetConfig{Type: "traefik", URL: srv.URL},
			wantText: []string{`"Routers","value":"14"`, `"Services","value":"11"`, `"Errors","value":"1"`},
		},
		{
			id:       "npm",
			widget:   &config.WidgetConfig{Type: "npm", URL: srv.URL, Username: "${secret:npm_u}", Password: "${secret:npm_p}"},
			wantText: []string{`"Hosts","value":"1/2"`, `"SSL","value":"1"`},
		},
		{
			id:       "unifi",
			widget:   &config.WidgetConfig{Type: "unifi", URL: srv.URL, Username: "${secret:unifi_u}", Password: "${secret:unifi_p}", Options: map[string]any{"site": "default"}},
			wantText: []string{`"WAN","value":"ok"`, `"Clients","value":"25"`, `"Devices","value":"5"`},
		},
		{
			id:       "opnsense",
			widget:   &config.WidgetConfig{Type: "opnsense", URL: srv.URL, Username: "${secret:opn_k}", Password: "${secret:opn_s}"},
			wantText: []string{`"Gateways","value":"1/2"`, `"RTT","value":"5.1 ms"`},
		},
		{
			id:       "wg-easy",
			widget:   &config.WidgetConfig{Type: "wg-easy", URL: srv.URL, Password: "${secret:wg_p}"},
			wantText: []string{`"Active","value":"1/2"`, `"RX","value":"2.0 MB"`, `"TX","value":"2.0 MB"`},
		},
	}

	for _, tc := range cases {
		res := svc.EvaluateWidget(context.Background(), cfg, secrets, board, &config.ItemConfig{ID: tc.id, Widget: tc.widget}, true)
		if res.Error != "" {
			t.Fatalf("%s failed: %s", tc.id, res.Error)
		}
		b, _ := json.Marshal(res.Data)
		s := string(b)
		for _, want := range tc.wantText {
			if !strings.Contains(s, want) {
				t.Fatalf("%s: expected %q in %s", tc.id, want, s)
			}
		}
	}

	// Discovered container item must still fail closed on secret interpolation.
	discRes := svc.EvaluateWidget(context.Background(), cfg, secrets, board, &config.ItemConfig{
		ID:         "docker-immich",
		Discovered: true,
		Widget:     &config.WidgetConfig{Type: "immich", URL: srv.URL, APIKey: "${secret:immich}"},
	}, true)
	if discRes.Error == "" {
		t.Fatalf("expected discovered immich widget to block secret interpolation, got %+v", discRes.Data)
	}
}
