package widgets

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"deck/internal/config"
)

func TestMediaArrDownloadsAndHTTPJSONPro(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/indexer": // Prowlarr
			if r.Header.Get("X-Api-Key") != "prow-k" {
				http.Error(w, "unauth", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`[{"enable":true},{"enable":true},{"enable":false}]`))
		case "/api/v1/indexerstats": // Prowlarr stats
			_, _ = w.Write([]byte(`{"indexers":[{"numberOfQueries":100,"numberOfGrabs":12},{"numberOfQueries":50,"numberOfGrabs":8}]}`))
		case "/api/episodes/wanted": // Bazarr series
			if r.Header.Get("X-API-KEY") != "baz-k" {
				http.Error(w, "unauth", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"total":11}`))
		case "/api/movies/wanted": // Bazarr movies
			_, _ = w.Write([]byte(`{"total":4}`))
		case "/api/v1/request/count": // Overseerr
			if r.Header.Get("X-Api-Key") != "ovs-k" {
				http.Error(w, "unauth", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"pending":3,"approved":9,"available":42}`))
		case "/api/v2": // Tautulli
			if r.URL.Query().Get("apikey") != "tau-k" || r.URL.Query().Get("cmd") != "get_activity" {
				http.Error(w, "unauth", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"response":{"data":{"stream_count":"2","stream_count_transcode":1,"total_bandwidth":18500}}}`))
		case "/api/v2/auth/login": // qBittorrent
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), "username=qbit") || !strings.Contains(string(b), "password=qpass") {
				_, _ = w.Write([]byte("Fails."))
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "qsid", Path: "/"})
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/transfer/info": // qBittorrent transfer
			if c, err := r.Cookie("SID"); err != nil || c.Value != "qsid" {
				http.Error(w, "unauth", http.StatusForbidden)
				return
			}
			_, _ = w.Write([]byte(`{"dl_info_speed":5242880,"up_info_speed":1048576}`))
		case "/api/v2/torrents/info": // qBittorrent active
			_, _ = w.Write([]byte(`[{"name":"ubuntu.iso"},{"name":"debian.iso"}]`))
		case "/api": // SABnzbd
			if r.URL.Query().Get("apikey") != "sab-k" {
				http.Error(w, "unauth", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"queue":{"speed":"32.4 M","sizeleft":"1.5 GB","noofslots":"3"}}`))
		case "/custom/post": // HTTP JSON Pro POST + secret header + body + formatters
			if r.Method != http.MethodPost || r.Header.Get("X-Custom-Token") != "pro-sec" {
				http.Error(w, "bad", http.StatusUnauthorized)
				return
			}
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), `"token":"pro-sec"`) {
				http.Error(w, "bad body", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"storage_bytes":5368709120,"ratio":94.25,"count":7}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := NewService(t.TempDir())
	secrets := &config.Secrets{Keys: map[string]string{
		"prow":  "prow-k",
		"baz":   "baz-k",
		"ovs":   "ovs-k",
		"tau":   "tau-k",
		"q_u":   "qbit",
		"q_p":   "qpass",
		"sab":   "sab-k",
		"pro_k": "pro-sec",
	}}
	board := &config.BoardSpec{Slug: "main"}
	cfg := &config.DeckConfig{}

	cases := []struct {
		id       string
		widget   *config.WidgetConfig
		wantText []string
	}{
		{
			id:       "prowlarr",
			widget:   &config.WidgetConfig{Type: "prowlarr", URL: srv.URL, APIKey: "${secret:prow}"},
			wantText: []string{`"Indexers","value":"2/3"`, `"Queries","value":"150"`, `"Grabs","value":"20"`},
		},
		{
			id:       "bazarr",
			widget:   &config.WidgetConfig{Type: "bazarr", URL: srv.URL, APIKey: "${secret:baz}"},
			wantText: []string{`"Series","value":"11"`, `"Movies","value":"4"`, `"Wanted","value":"15"`},
		},
		{
			id:       "overseerr",
			widget:   &config.WidgetConfig{Type: "overseerr", URL: srv.URL, APIKey: "${secret:ovs}"},
			wantText: []string{`"Pending","value":"3"`, `"Approved","value":"9"`, `"Available","value":"42"`},
		},
		{
			id:       "tautulli",
			widget:   &config.WidgetConfig{Type: "tautulli", URL: srv.URL, APIKey: "${secret:tau}"},
			wantText: []string{`"Streams","value":"2"`, `"Transcodes","value":"1"`, `"Bandwidth","value":"18.5","unit":" Mbps"`},
		},
		{
			id:       "qbittorrent",
			widget:   &config.WidgetConfig{Type: "qbittorrent", URL: srv.URL, Username: "${secret:q_u}", Password: "${secret:q_p}"},
			wantText: []string{`"Down","value":"5.0 MB/s"`, `"Up","value":"1.0 MB/s"`, `"Active","value":"2"`},
		},
		{
			id:       "sabnzbd",
			widget:   &config.WidgetConfig{Type: "sabnzbd", URL: srv.URL, APIKey: "${secret:sab}"},
			wantText: []string{`"Speed","value":"32.4 M"`, `"Left","value":"1.5 GB"`, `"Queue","value":"3"`},
		},
		{
			id: "http-json-pro",
			widget: &config.WidgetConfig{
				Type:    "http-json",
				URL:     srv.URL + "/custom/post",
				Method:  "POST",
				Body:    `{"token":"${secret:pro_k}"}`,
				Headers: map[string]string{"X-Custom-Token": "${secret:pro_k}"},
				Fields: []config.WidgetFieldSpec{
					{Label: "Used", Path: "storage_bytes", Format: "bytes"},
					{Label: "Hit", Path: "ratio", Unit: "%", Format: "percent"},
					{Label: "Jobs", Path: "count", Format: "number"},
				},
			},
			wantText: []string{`"Used","value":"5.0 GB"`, `"Hit","value":"94.2","unit":"%"`, `"Jobs","value":"7"`},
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
}

func TestMoorageWidgetSocketEnvFallback(t *testing.T) {
	sockPath := filepath.Join(t.TempDir(), "widget.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Skipf("unix socket unavailable on this host: %v", err)
	}
	defer ln.Close()

	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/integrations/summary" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"summary":{"hostsOnline":2,"hostsTotal":2,"stacksRunning":5,"stacksTotal":5,"updatesAvailable":1,"checksUp":4,"checksDown":0,"checksTotal":4}}`))
	})}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	t.Setenv("MOORAGE_WIDGET_SOCKET", sockPath)
	svc := NewService(t.TempDir())
	res := svc.EvaluateWidget(context.Background(), &config.DeckConfig{}, nil, &config.BoardSpec{Slug: "main"}, &config.ItemConfig{
		ID:     "moorage-zero",
		Widget: &config.WidgetConfig{Type: "moorage"},
	}, true)
	if res.Error != "" {
		t.Fatalf("MOORAGE_WIDGET_SOCKET fallback failed: %s", res.Error)
	}
	b, _ := json.Marshal(res.Data)
	if !strings.Contains(string(b), `"stacksRunning":5`) {
		t.Fatalf("unexpected moorage socket response: %s", string(b))
	}
}
