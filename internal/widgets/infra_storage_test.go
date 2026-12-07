package widgets

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"deck/internal/config"
)

func TestTrueNASPoolsAndAlerts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tn-secret-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v2.0/pool":
			_, _ = w.Write([]byte(`[
				{"name":"alpha","status":"ONLINE","healthy":true,"size":1000,"allocated":250},
				{"name":"zero","status":"ONLINE","healthy":true,"size":0,"allocated":0},
				{"name":"tank","status":"DEGRADED","healthy":false,"size":2000,"allocated":1800},
				{"name":"media","status":"ONLINE","healthy":true,"size":1000,"allocated":920}
			]`))
		case "/api/v2.0/alert/list":
			_, _ = w.Write([]byte(`[
				{"level":"INFO","formatted":"Dismissed info","dismissed":true},
				{"level":"WARNING","formatted":"Pool media is at 92%","dismissed":false},
				{"level":"CRITICAL","formatted":"Pool tank is DEGRADED","dismissed":false},
				{"level":"WARNING","formatted":"Dismissed warning","dismissed":true}
			]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := NewService(t.TempDir())
	secrets := &config.Secrets{Keys: map[string]string{"tn_key": "tn-secret-key"}}
	w := &config.WidgetConfig{
		Type:   "truenas",
		URL:    srv.URL,
		APIKey: "${secret:tn_key}",
		Options: map[string]any{
			"max_items": 2,
		},
	}

	res := svc.evalTrueNAS(context.Background(), "main", "tn1", w, secrets, true)
	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	m, ok := res.Data.(map[string]any)
	if !ok {
		t.Fatalf("expected map data, got %T", res.Data)
	}
	if m["pools_total"] != 4 || m["pools_healthy"] != 3 || m["unhealthy_pools"] != 1 {
		t.Fatalf("unexpected pool counts: %+v", m)
	}
	if m["active_alerts"] != 2 || m["critical_alerts"] != 1 || m["warning_alerts"] != 1 {
		t.Fatalf("unexpected alert counts (dismissed should be filtered): %+v", m)
	}

	pools := m["pools"].([]truenasPoolRow)
	if len(pools) != 2 {
		t.Fatalf("expected max_items=2 pools, got %d", len(pools))
	}
	if pools[0].Name != "tank" || pools[0].Status != "DEGRADED" || pools[0].Healthy {
		t.Fatalf("expected unhealthy pool sorted first, got %+v", pools[0])
	}
	if pools[1].Name != "media" || pools[1].UsagePct != 92 {
		t.Fatalf("expected highest usage healthy pool second, got %+v", pools[1])
	}

	alerts := m["alerts"].([]truenasAlertRow)
	if len(alerts) != 2 {
		t.Fatalf("expected 2 non-dismissed alerts, got %d", len(alerts))
	}
	if alerts[0].Level != "CRITICAL" {
		t.Fatalf("expected CRITICAL alert sorted first, got %+v", alerts[0])
	}

	// Verify zero-size pool does not produce NaN/Inf when max_items includes all pools.
	wAll := &config.WidgetConfig{
		Type:    "truenas",
		URL:     srv.URL,
		Token:   "${secret:tn_key}",
		Options: map[string]any{"max_items": 10},
	}
	resAll := svc.evalTrueNAS(context.Background(), "main", "tn-all", wAll, secrets, true)
	if resAll.Error != "" {
		t.Fatalf("unexpected error: %s", resAll.Error)
	}
	allPools := resAll.Data.(map[string]any)["pools"].([]truenasPoolRow)
	foundZero := false
	for _, p := range allPools {
		if p.Name == "zero" {
			foundZero = true
			if math.IsNaN(p.UsagePct) || math.IsInf(p.UsagePct, 0) || p.UsagePct != 0 {
				t.Fatalf("expected safe 0%% for zero-byte pool, got %v", p.UsagePct)
			}
		}
	}
	if !foundZero {
		t.Fatalf("expected zero pool in full list")
	}

	// Verify max_items: 0 returns empty slices while keeping summary counts.
	wZero := &config.WidgetConfig{
		Type:    "truenas",
		URL:     srv.URL,
		APIKey:  "${secret:tn_key}",
		Options: map[string]any{"max_items": 0},
	}
	resZero := svc.evalTrueNAS(context.Background(), "main", "tn-zero", wZero, secrets, true)
	mZero := resZero.Data.(map[string]any)
	if len(mZero["pools"].([]truenasPoolRow)) != 0 || mZero["pools_total"] != 4 {
		t.Fatalf("expected empty sliced pools with full pools_total, got %+v", mZero)
	}
}

func TestTrueNASEmptyAnd404And410(t *testing.T) {
	mode := "empty"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "404":
			http.NotFound(w, r)
		case "410":
			http.Error(w, "gone", http.StatusGone)
		case "401":
			http.Error(w, "unauth", http.StatusUnauthorized)
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer srv.Close()

	svc := NewService(t.TempDir())
	w := &config.WidgetConfig{Type: "truenas", URL: srv.URL, APIKey: "k"}

	resEmpty := svc.evalTrueNAS(context.Background(), "main", "tn-empty", w, nil, true)
	if resEmpty.Error != "" {
		t.Fatalf("unexpected error on empty pools: %s", resEmpty.Error)
	}
	m := resEmpty.Data.(map[string]any)
	if m["pools_total"] != 0 || m["pools_healthy"] != 0 || m["active_alerts"] != 0 {
		t.Fatalf("expected zero counters on empty TrueNAS, got %+v", m)
	}

	for _, tc := range []string{"404", "410", "401"} {
		mode = tc
		res := svc.evalTrueNAS(context.Background(), "main", "tn-"+tc, w, nil, true)
		if !strings.Contains(res.Error, tc) {
			t.Fatalf("expected %s in error, got %q", tc, res.Error)
		}
	}
}

func TestTrueNASInsecureTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	svc := NewService(t.TempDir())
	strict := &config.WidgetConfig{Type: "truenas", URL: srv.URL, APIKey: "k"}
	resStrict := svc.evalTrueNAS(context.Background(), "main", "tn-tls-strict", strict, nil, true)
	if resStrict.Error == "" {
		t.Fatalf("expected TLS verification error when insecure_tls is false")
	}

	insec := &config.WidgetConfig{
		Type:    "truenas",
		URL:     srv.URL,
		APIKey:  "k",
		Options: map[string]any{"insecure_tls": true},
	}
	resInsec := svc.evalTrueNAS(context.Background(), "main", "tn-tls-ok", insec, nil, true)
	if resInsec.Error != "" {
		t.Fatalf("expected insecure_tls=true to succeed, got %s", resInsec.Error)
	}
}

func TestPBSDatastoresDedupAndTasks(t *testing.T) {
	now := time.Now().Unix()
	old := time.Now().Add(-48 * time.Hour).Unix()

	var seenAuth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		seenAuth = append(seenAuth, auth)
		if auth != "PBSAPIToken=backup@pbs!deck:secret-val" {
			http.Error(w, "bad auth", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api2/json/status/datastore-usage":
			_, _ = w.Write([]byte(`{
				"data": [
					{
						"store": "slow-archive",
						"total": 1000,
						"used": 900,
						"avail": 100,
						"gc-status": {"disk-bytes": 900, "index-data-bytes": 2700}
					},
					{
						"store": "empty-store",
						"total": 0,
						"used": 0,
						"avail": 0
					},
					{
						"store": "fast-nvme",
						"total": 1000,
						"used": 300,
						"avail": 700,
						"gc-status": {"disk-bytes": 300, "index-data-bytes": 900}
					}
				]
			}`))
		case "/api2/json/nodes/localhost/tasks":
			if r.URL.Query().Get("limit") != "15" || r.URL.Query().Get("errors") != "1" {
				t.Fatalf("unexpected tasks query: %s", r.URL.RawQuery)
			}
			_, _ = fmt.Fprintf(w, `{
				"data": [
					{"worker_type":"backup","worker_id":"fast-nvme:vm/101","status":"command error: timeout","starttime":%d,"endtime":%d},
					{"worker_type":"verify","worker_id":"slow-archive:ct/202","status":"OK","starttime":%d,"endtime":%d},
					{"worker_type":"sync","worker_id":"old-job","status":"failed","starttime":%d,"endtime":%d}
				]
			}`, now-120, now-60, now-120, now-60, old-120, old-60)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := NewService(t.TempDir())
	secrets := &config.Secrets{Keys: map[string]string{
		"pbs_bare":  "backup@pbs!deck:secret-val",
		"pbs_lower": "pbsapitoken=backup@pbs!deck:secret-val",
	}}

	// Bare token auto-prefixed with exact-case PBSAPIToken=
	w := &config.WidgetConfig{
		Type:    "proxmox-backup-server",
		URL:     srv.URL,
		Token:   "${secret:pbs_bare}",
		Options: map[string]any{"max_items": 2},
	}
	res := svc.evalPBS(context.Background(), "main", "pbs1", w, secrets, true)
	if res.Error != "" {
		t.Fatalf("unexpected PBS error: %s", res.Error)
	}
	m := res.Data.(map[string]any)
	if m["datastores_total"] != 3 {
		t.Fatalf("expected 3 datastores_total, got %v", m["datastores_total"])
	}
	if m["used_pct"] != 60.0 {
		t.Fatalf("expected 60.0%% overall usage (1200/2000), got %v", m["used_pct"])
	}
	if m["max_usage_pct"] != 90.0 {
		t.Fatalf("expected 90.0%% max usage, got %v", m["max_usage_pct"])
	}
	if m["dedup_ratio"] != 3.0 {
		t.Fatalf("expected 3.0x dedup ratio (3600/1200), got %v", m["dedup_ratio"])
	}
	if m["failed_tasks_24h"] != 1 {
		t.Fatalf("expected 1 recent failed task (ignoring OK and >24h), got %v", m["failed_tasks_24h"])
	}
	stores := m["datastores"].([]pbsDatastoreRow)
	if len(stores) != 2 || stores[0].Name != "slow-archive" {
		t.Fatalf("expected 2 datastores sorted by usage desc, got %+v", stores)
	}

	// Lowercase pbsapitoken= normalized to exact PBSAPIToken=
	wLower := &config.WidgetConfig{
		Type:   "pbs",
		URL:    srv.URL,
		APIKey: "${secret:pbs_lower}",
	}
	resLower := svc.evalPBS(context.Background(), "main", "pbs-lower", wLower, secrets, true)
	if resLower.Error != "" {
		t.Fatalf("expected lowercase PBSAPIToken prefix to normalize cleanly, got %s", resLower.Error)
	}
	for _, h := range seenAuth {
		if h != "PBSAPIToken=backup@pbs!deck:secret-val" {
			t.Fatalf("expected exact PBSAPIToken= casing, got %q", h)
		}
	}
}

func TestPBS403TasksGracefulOmission(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api2/json/status/datastore-usage":
			_, _ = w.Write([]byte(`{"data":[{"store":"main","total":0,"used":0,"avail":0}]}`))
		case "/api2/json/nodes/localhost/tasks":
			http.Error(w, "forbidden", http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := NewService(t.TempDir())
	w := &config.WidgetConfig{Type: "proxmox-backup-server", URL: srv.URL, Token: "u@pbs!t:s"}
	res := svc.evalPBS(context.Background(), "main", "pbs-403", w, nil, true)
	if res.Error != "" {
		t.Fatalf("expected graceful degradation on 403 /tasks, got error: %s", res.Error)
	}
	m := res.Data.(map[string]any)
	if m["tasks_restricted"] != true {
		t.Fatalf("expected tasks_restricted=true, got %+v", m)
	}
	if _, exists := m["failed_tasks_24h"]; exists {
		t.Fatalf("expected failed_tasks_24h to be omitted on 403")
	}
	if _, exists := m["failed_tasks"]; exists {
		t.Fatalf("expected failed_tasks to be omitted on 403")
	}
	if m["used_pct"] != 0.0 {
		t.Fatalf("expected 0.0%% usage for zero-byte datastore, got %v", m["used_pct"])
	}
}

func TestPBSInsecureTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api2/json/status/datastore-usage":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case "/api2/json/nodes/localhost/tasks":
			_, _ = w.Write([]byte(`{"data":[]}`))
		}
	}))
	defer srv.Close()

	svc := NewService(t.TempDir())
	strict := &config.WidgetConfig{Type: "pbs", URL: srv.URL, Token: "u@pbs!t:s"}
	if res := svc.evalPBS(context.Background(), "main", "pbs-tls-strict", strict, nil, true); res.Error == "" {
		t.Fatalf("expected TLS error when insecure_tls is false")
	}

	insec := &config.WidgetConfig{
		Type:    "pbs",
		URL:     srv.URL,
		Token:   "u@pbs!t:s",
		Options: map[string]any{"insecure_tls": true},
	}
	if res := svc.evalPBS(context.Background(), "main", "pbs-tls-ok", insec, nil, true); res.Error != "" {
		t.Fatalf("expected insecure_tls=true to succeed, got %s", res.Error)
	}
}

func TestSyncthingConnectionsFoldersAndStates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "st-api-key" {
			http.Error(w, "unauth", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/rest/system/connections":
			_, _ = w.Write([]byte(`{
				"connections": {
					"DEV-1": {"connected": true, "paused": false},
					"DEV-2": {"connected": false, "paused": false},
					"DEV-3": {"connected": false, "paused": true}
				}
			}`))
		case "/rest/config/folders":
			_, _ = w.Write([]byte(`[
				{"id":"f-paused","label":"Paused Backup","paused":true},
				{"id":"f-ok","label":"Alpha Docs","paused":false},
				{"id":"f-sync","label":"Beta Media","paused":false},
				{"id":"f-oos","label":"Gamma Photos","paused":false},
				{"id":"f-err","label":"Delta Notes","paused":false}
			]`))
		case "/rest/db/status":
			switch r.URL.Query().Get("folder") {
			case "f-ok":
				_, _ = w.Write([]byte(`{"state":"idle","error":"","pullErrors":0,"needTotalItems":0}`))
			case "f-sync":
				_, _ = w.Write([]byte(`{"state":"syncing","error":"","pullErrors":0,"needTotalItems":4}`))
			case "f-oos":
				_, _ = w.Write([]byte(`{"state":"idle","error":"","pullErrors":0,"needTotalItems":7}`))
			case "f-err":
				_, _ = w.Write([]byte(`{"state":"idle","error":"permission denied","pullErrors":2,"needTotalItems":1}`))
			case "f-paused":
				t.Fatalf("paused folder must not be queried")
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := NewService(t.TempDir())
	secrets := &config.Secrets{Keys: map[string]string{"st_key": "st-api-key"}}
	w := &config.WidgetConfig{
		Type:   "syncthing",
		URL:    srv.URL,
		APIKey: "${secret:st_key}",
		Options: map[string]any{
			"max_items": 3,
		},
	}

	res := svc.evalSyncthing(context.Background(), "main", "st1", w, secrets, true)
	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	m := res.Data.(map[string]any)
	// Paused device DEV-3 excluded -> 1/2 connected.
	if m["devices_connected"] != 1 || m["devices_total"] != 2 {
		t.Fatalf("expected 1/2 non-paused devices, got %v/%v", m["devices_connected"], m["devices_total"])
	}
	if m["folders_total"] != 4 || m["folders_synced"] != 1 || m["folders_error"] != 1 || m["folders_out_of_sync"] != 1 {
		t.Fatalf("unexpected folder summary counts: %+v", m)
	}
	if m["need_items"] != int64(12) {
		t.Fatalf("expected need_items=12, got %v", m["need_items"])
	}

	folders := m["folders"].([]syncthingFolderRow)
	if len(folders) != 3 {
		t.Fatalf("expected max_items=3 folders, got %d", len(folders))
	}
	if folders[0].State != "error" || folders[1].State != "out-of-sync" || folders[2].State != "syncing" {
		t.Fatalf("expected problem/syncing folders sorted first (error, out-of-sync, syncing), got %+v", folders)
	}
}

func TestSyncthing12FolderCapAndWorkerBound(t *testing.T) {
	var inFlight int32
	var maxSeen int32
	var mu sync.Mutex
	var queried []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/system/connections":
			_, _ = w.Write([]byte(`{"connections":{}}`))
		case "/rest/config/folders":
			// 15 non-paused folders (unsorted) + 1 paused folder named "00-paused"
			type f struct {
				ID     string `json:"id"`
				Label  string `json:"label"`
				Paused bool   `json:"paused"`
			}
			list := []f{{ID: "p0", Label: "00-paused", Paused: true}}
			for i := 15; i >= 1; i-- {
				list = append(list, f{
					ID:    fmt.Sprintf("id-%02d", i),
					Label: fmt.Sprintf("Folder-%02d", i),
				})
			}
			_ = json.NewEncoder(w).Encode(list)
		case "/rest/db/status":
			cur := atomic.AddInt32(&inFlight, 1)
			for {
				prev := atomic.LoadInt32(&maxSeen)
				if cur <= prev || atomic.CompareAndSwapInt32(&maxSeen, prev, cur) {
					break
				}
			}
			time.Sleep(15 * time.Millisecond)
			mu.Lock()
			queried = append(queried, r.URL.Query().Get("folder"))
			mu.Unlock()
			atomic.AddInt32(&inFlight, -1)
			_, _ = w.Write([]byte(`{"state":"idle","error":"","pullErrors":0,"needTotalItems":0}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := NewService(t.TempDir())
	w := &config.WidgetConfig{
		Type:    "syncthing",
		URL:     srv.URL,
		APIKey:  "k",
		Options: map[string]any{"max_items": 20},
	}

	res := svc.evalSyncthing(context.Background(), "main", "st-cap", w, nil, true)
	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	m := res.Data.(map[string]any)
	if m["folders_total"] != 12 || m["folders_capped"] != true {
		t.Fatalf("expected 12 capped folders, got total=%v capped=%v", m["folders_total"], m["folders_capped"])
	}
	if len(queried) != 12 {
		t.Fatalf("expected exactly 12 /rest/db/status calls, got %d", len(queried))
	}
	if maxSeen > syncthingMaxWorkers {
		t.Fatalf("expected max %d concurrent workers, saw %d", syncthingMaxWorkers, maxSeen)
	}
	for _, q := range queried {
		if q == "id-13" || q == "id-14" || q == "id-15" || q == "p0" {
			t.Fatalf("unexpected folder queried beyond alphabetical 12-cap or paused: %s", q)
		}
	}
}

func TestSyncthingEmptyAndInsecureTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/system/connections":
			_, _ = w.Write([]byte(`{"connections":{}}`))
		case "/rest/config/folders":
			_, _ = w.Write([]byte(`[]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := NewService(t.TempDir())
	strict := &config.WidgetConfig{Type: "syncthing", URL: srv.URL, APIKey: "k"}
	if res := svc.evalSyncthing(context.Background(), "main", "st-tls-strict", strict, nil, true); res.Error == "" {
		t.Fatalf("expected TLS error when insecure_tls is false")
	}

	insec := &config.WidgetConfig{
		Type:    "syncthing",
		URL:     srv.URL,
		APIKey:  "k",
		Options: map[string]any{"insecure_tls": true},
	}
	res := svc.evalSyncthing(context.Background(), "main", "st-tls-ok", insec, nil, true)
	if res.Error != "" {
		t.Fatalf("expected insecure_tls=true to succeed, got %s", res.Error)
	}
	m := res.Data.(map[string]any)
	if m["folders_total"] != 0 || len(m["folders"].([]syncthingFolderRow)) != 0 {
		t.Fatalf("expected empty folders list, got %+v", m)
	}
}
