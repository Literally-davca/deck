package widgets

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"deck/internal/config"
)

func TestBeszelSparklinesSingleSystemDefaultOnAndOptOut(t *testing.T) {
	var statsCalls atomic.Int32
	var gotQuery url.Values
	var gotAuth string

	mux := http.NewServeMux()
	mux.HandleFunc("/api/collections/systems/records", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"items":[{"id":"sys_alpha-1","name":"pve1","status":"up","info":{"cpu":42,"mp":63,"dp":55,"t":48}}]}`))
	})
	mux.HandleFunc("/api/collections/system_stats/records", func(w http.ResponseWriter, r *http.Request) {
		statsCalls.Add(1)
		gotQuery = r.URL.Query()
		gotAuth = r.Header.Get("Authorization")
		// Newest-first (sort=-created): t3 (clamped >100 and <0), t2 (top-level fallback), t1 (stats.mem fallback)
		_, _ = w.Write([]byte(`{"items":[
			{"system":"sys_alpha-1","type":"1m","created":"2026-12-07 14:03:00Z","stats":{"cpu":115,"mp":-4}},
			{"system":"sys_alpha-1","type":"1m","created":"2026-12-07 14:02:00Z","cpu":55,"mp":70},
			{"system":"sys_alpha-1","type":"1m","created":"2026-12-07 14:01:00Z","stats":{"cpu":20,"mem":50}}
		]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	svc := NewService(t.TempDir())
	cfg := &config.DeckConfig{Version: 1}
	secrets := &config.Secrets{Keys: map[string]string{"bz_tok": "tok-123"}}
	board := &config.BoardSpec{Slug: "main"}

	// 1. Single-system with options.sparklines omitted -> enabled by default.
	res := svc.EvaluateWidget(context.Background(), cfg, secrets, board, &config.ItemConfig{
		ID: "bz-single",
		Widget: &config.WidgetConfig{
			Type:    "beszel",
			URL:     srv.URL,
			Token:   "${secret:bz_tok}",
			Options: map[string]any{"system": "pve1"},
		},
	}, true)
	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	if statsCalls.Load() != 1 {
		t.Fatalf("expected 1 system_stats call, got %d", statsCalls.Load())
	}
	if gotAuth != "Bearer tok-123" {
		t.Fatalf("expected Bearer tok-123, got %q", gotAuth)
	}
	if gotQuery.Get("perPage") != "1000" || gotQuery.Get("sort") != "-created" {
		t.Fatalf("unexpected query params: %v", gotQuery)
	}
	filter := gotQuery.Get("filter")
	if !strings.Contains(filter, "type='1m'") || !strings.Contains(filter, "(system='sys_alpha-1')") {
		t.Fatalf("unexpected filter: %q", filter)
	}

	m := res.Data.(map[string]any)
	if m["mode"] != "single" {
		t.Fatalf("expected mode=single, got %+v", m)
	}
	cpuHist, okCPU := m["cpu_history"].([]float64)
	ramHist, okRAM := m["ram_history"].([]float64)
	sparkMap, okSpark := m["sparklines"].(map[string][]float64)
	if !okCPU || !okRAM || !okSpark {
		t.Fatalf("expected cpu_history, ram_history, and sparklines map, got %+v", m)
	}
	// Oldest-first chronological order + 0..100 clamping:
	// CPU: [20, 55, 100], RAM: [50, 70, 0]
	wantCPU := []float64{20, 55, 100}
	wantRAM := []float64{50, 70, 0}
	assertFloatSliceEq(t, "cpu_history", cpuHist, wantCPU)
	assertFloatSliceEq(t, "ram_history", ramHist, wantRAM)
	assertFloatSliceEq(t, "sparklines.cpu", sparkMap["cpu"], wantCPU)
	assertFloatSliceEq(t, "sparklines.ram", sparkMap["ram"], wantRAM)

	// 2. Single-system with options.sparklines=false -> skips system_stats query.
	resOff := svc.EvaluateWidget(context.Background(), cfg, secrets, board, &config.ItemConfig{
		ID: "bz-single-off",
		Widget: &config.WidgetConfig{
			Type:    "beszel",
			URL:     srv.URL,
			Token:   "${secret:bz_tok}",
			Options: map[string]any{"system": "pve1", "sparklines": false},
		},
	}, true)
	if resOff.Error != "" {
		t.Fatalf("unexpected error with sparklines=false: %s", resOff.Error)
	}
	if statsCalls.Load() != 1 {
		t.Fatalf("expected no additional system_stats call when sparklines=false, got %d", statsCalls.Load())
	}
	mOff := resOff.Data.(map[string]any)
	if _, exists := mOff["cpu_history"]; exists {
		t.Fatalf("expected cpu_history omitted when sparklines=false, got %+v", mOff)
	}
	if _, exists := mOff["sparklines"]; exists {
		t.Fatalf("expected sparklines omitted when sparklines=false, got %+v", mOff)
	}
}

func TestBeszelSparklinesOverviewOptInBatchedAndMaxItems(t *testing.T) {
	var statsCalls atomic.Int32
	var filters []string

	// Build 35 systems for testing max_items=50 clamp to 30 and max_items=2 scoping.
	var systems35 []map[string]any
	for i := 1; i <= 35; i++ {
		status := "up"
		if i == 2 {
			status = "down"
		}
		systems35 = append(systems35, map[string]any{
			"id":     fmt.Sprintf("s%02d", i),
			"name":   fmt.Sprintf("node-%02d", i),
			"status": status,
			"info":   map[string]any{"cpu": 10 + i, "mp": 20 + i, "dp": 30},
		})
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/collections/systems/records", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"items": systems35})
	})
	mux.HandleFunc("/api/collections/system_stats/records", func(w http.ResponseWriter, r *http.Request) {
		statsCalls.Add(1)
		filters = append(filters, r.URL.Query().Get("filter"))
		// Return stats for s01 (2 points), s02 (down - must be ignored), s03 (2 points), s04 (only 1 point -> omitted).
		_, _ = w.Write([]byte(`{"items":[
			{"system":"s01","type":"1m","created":"2026-12-07 14:02:00Z","stats":{"cpu":30,"mp":60}},
			{"system":"s02","type":"1m","created":"2026-12-07 14:02:00Z","stats":{"cpu":0,"mp":0}},
			{"system":"s02","type":"1m","created":"2026-12-07 14:01:00Z","stats":{"cpu":0,"mp":0}},
			{"system":"s03","type":"1m","created":"2026-12-07 14:02:00Z","stats":{"cpu":45,"mp":75}},
			{"system":"s04","type":"1m","created":"2026-12-07 14:02:00Z","stats":{"cpu":12,"mp":22}},
			{"system":"s01","type":"1m","created":"2026-12-07 14:01:00Z","stats":{"cpu":10,"mp":40}},
			{"system":"s03","type":"1m","created":"2026-12-07 14:01:00Z","stats":{"cpu":25,"mp":55}}
		]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	svc := NewService(t.TempDir())
	cfg := &config.DeckConfig{Version: 1}
	secrets := &config.Secrets{Keys: map[string]string{"bz_tok": "tok-123"}}
	board := &config.BoardSpec{Slug: "main"}

	// 1. Overview default -> sparklines disabled, zero system_stats queries.
	resDef := svc.EvaluateWidget(context.Background(), cfg, secrets, board, &config.ItemConfig{
		ID:     "bz-ov-def",
		Widget: &config.WidgetConfig{Type: "beszel", URL: srv.URL, Token: "${secret:bz_tok}"},
	}, true)
	if resDef.Error != "" {
		t.Fatalf("overview default err: %s", resDef.Error)
	}
	if statsCalls.Load() != 0 {
		t.Fatalf("expected 0 system_stats calls when overview sparklines omitted, got %d", statsCalls.Load())
	}

	// 2. Overview opt-in with max_items=0 -> zero system_stats queries.
	resZero := svc.EvaluateWidget(context.Background(), cfg, secrets, board, &config.ItemConfig{
		ID: "bz-ov-zero",
		Widget: &config.WidgetConfig{
			Type:    "beszel",
			URL:     srv.URL,
			Token:   "${secret:bz_tok}",
			Options: map[string]any{"sparklines": true, "max_items": 0},
		},
	}, true)
	if resZero.Error != "" || statsCalls.Load() != 0 {
		t.Fatalf("expected 0 system_stats calls with max_items=0, err=%s calls=%d", resZero.Error, statsCalls.Load())
	}

	// 3. Overview opt-in with max_items=4 -> single batched query for visible up systems (s01, s03, s04), skipping s02 (down).
	res4 := svc.EvaluateWidget(context.Background(), cfg, secrets, board, &config.ItemConfig{
		ID: "bz-ov-4",
		Widget: &config.WidgetConfig{
			Type:    "beszel",
			URL:     srv.URL,
			Token:   "${secret:bz_tok}",
			Options: map[string]any{"sparklines": true, "max_items": 4},
		},
	}, true)
	if res4.Error != "" {
		t.Fatalf("overview max_items=4 err: %s", res4.Error)
	}
	if statsCalls.Load() != 1 {
		t.Fatalf("expected exactly 1 batched system_stats call, got %d", statsCalls.Load())
	}
	f4 := filters[0]
	if !strings.Contains(f4, "system='s01'") || !strings.Contains(f4, "system='s03'") || !strings.Contains(f4, "system='s04'") {
		t.Fatalf("expected s01, s03, s04 in batched filter, got %q", f4)
	}
	if strings.Contains(f4, "system='s02'") || strings.Contains(f4, "system='s05'") {
		t.Fatalf("expected down s02 and out-of-range s05 excluded, got %q", f4)
	}

	ovMap := res4.Data.(map[string]any)
	rows := ovMap["systems"].([]beszelSystemRow)
	assertFloatSliceEq(t, "s01 cpu", rows[0].CPUHistory, []float64{10, 30})
	assertFloatSliceEq(t, "s01 ram", rows[0].RAMHistory, []float64{40, 60})
	if len(rows[1].CPUHistory) != 0 || len(rows[1].RAMHistory) != 0 {
		t.Fatalf("expected down system s02 to have no sparklines, got %+v", rows[1])
	}
	assertFloatSliceEq(t, "s03 cpu", rows[2].CPUHistory, []float64{25, 45})
	if len(rows[3].CPUHistory) != 0 || len(rows[3].RAMHistory) != 0 {
		t.Fatalf("expected <2 points system s04 to omit sparklines, got %+v", rows[3])
	}

	// 4. Overview opt-in with max_items=50 -> clamped to <=30 systems in batched query.
	res50 := svc.EvaluateWidget(context.Background(), cfg, secrets, board, &config.ItemConfig{
		ID: "bz-ov-50",
		Widget: &config.WidgetConfig{
			Type:    "beszel",
			URL:     srv.URL,
			Token:   "${secret:bz_tok}",
			Options: map[string]any{"sparklines": true, "max_items": 50},
		},
	}, true)
	if res50.Error != "" {
		t.Fatalf("overview max_items=50 err: %s", res50.Error)
	}
	if statsCalls.Load() != 2 {
		t.Fatalf("expected 2 total system_stats calls, got %d", statsCalls.Load())
	}
	f50 := filters[1]
	if !strings.Contains(f50, "system='s30'") {
		t.Fatalf("expected s30 included in batched filter, got %q", f50)
	}
	if strings.Contains(f50, "system='s31'") || strings.Contains(f50, "system='s35'") {
		t.Fatalf("expected systems >30 excluded by cap, got %q", f50)
	}
}

func TestBeszelSparklinesHistoryWindows(t *testing.T) {
	var seenFilters []string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/collections/systems/records", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"items":[{"id":"sys1","name":"pve1","status":"up","info":{"cpu":10,"mp":20,"dp":30}}]}`))
	})
	mux.HandleFunc("/api/collections/system_stats/records", func(w http.ResponseWriter, r *http.Request) {
		seenFilters = append(seenFilters, r.URL.Query().Get("filter"))
		_, _ = w.Write([]byte(`{"items":[]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	svc := NewService(t.TempDir())
	cfg := &config.DeckConfig{Version: 1}
	secrets := &config.Secrets{Keys: map[string]string{"bz_tok": "tok-123"}}
	board := &config.BoardSpec{Slug: "main"}

	cases := []struct {
		history    string
		wantBucket string
		wantDur    time.Duration
	}{
		{"", "1m", 1 * time.Hour},
		{"1h", "1m", 1 * time.Hour},
		{"6h", "10m", 6 * time.Hour},
		{"24h", "20m", 24 * time.Hour},
		{"bogus", "1m", 1 * time.Hour},
	}

	createdRe := regexp.MustCompile(`created>='(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2})'`)

	for i, tc := range cases {
		opts := map[string]any{"system": "pve1"}
		if tc.history != "" {
			opts["history"] = tc.history
		}
		nowBefore := time.Now().UTC()
		res := svc.EvaluateWidget(context.Background(), cfg, secrets, board, &config.ItemConfig{
			ID:     fmt.Sprintf("bz-hist-%d", i),
			Widget: &config.WidgetConfig{Type: "beszel", URL: srv.URL, Token: "${secret:bz_tok}", Options: opts},
		}, true)
		if res.Error != "" {
			t.Fatalf("case %q err: %s", tc.history, res.Error)
		}
		f := seenFilters[i]
		if !strings.Contains(f, fmt.Sprintf("type='%s'", tc.wantBucket)) {
			t.Fatalf("case %q: expected type='%s' in %q", tc.history, tc.wantBucket, f)
		}
		m := createdRe.FindStringSubmatch(f)
		if len(m) != 2 {
			t.Fatalf("case %q: expected UTC timestamp in filter %q", tc.history, f)
		}
		parsedCutoff, err := time.Parse("2006-01-02 15:04:05", m[1])
		if err != nil {
			t.Fatalf("case %q: parse timestamp %q: %v", tc.history, m[1], err)
		}
		diff := nowBefore.Sub(parsedCutoff)
		if diff < tc.wantDur-10*time.Second || diff > tc.wantDur+10*time.Second {
			t.Fatalf("case %q: cutoff %v not ~%v before %v (diff=%v)", tc.history, parsedCutoff, tc.wantDur, nowBefore, diff)
		}
	}
}

func TestBeszelSparklinesDownsamplingAndOrder(t *testing.T) {
	// Generate 60 newest-first records: newest cpu=60, oldest cpu=1.
	var records []map[string]any
	for v := 60; v >= 1; v-- {
		records = append(records, map[string]any{
			"system":  "sys1",
			"type":    "1m",
			"created": fmt.Sprintf("2026-12-07 14:%02d:00Z", v-1),
			"stats":   map[string]any{"cpu": float64(v), "mp": float64(100 - v)},
		})
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/collections/systems/records", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"items":[{"id":"sys1","name":"pve1","status":"up","info":{"cpu":60,"mp":40,"dp":30}}]}`))
	})
	mux.HandleFunc("/api/collections/system_stats/records", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"items": records})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	svc := NewService(t.TempDir())
	res := svc.EvaluateWidget(context.Background(), &config.DeckConfig{Version: 1}, &config.Secrets{Keys: map[string]string{"t": "k"}}, &config.BoardSpec{Slug: "main"}, &config.ItemConfig{
		ID:     "bz-ds",
		Widget: &config.WidgetConfig{Type: "beszel", URL: srv.URL, Token: "${secret:t}", Options: map[string]any{"system": "sys1"}},
	}, true)
	if res.Error != "" {
		t.Fatalf("err: %s", res.Error)
	}
	m := res.Data.(map[string]any)
	cpuHist := m["cpu_history"].([]float64)
	ramHist := m["ram_history"].([]float64)
	if len(cpuHist) != 30 || len(ramHist) != 30 {
		t.Fatalf("expected 30 downsampled points, got cpu=%d ram=%d", len(cpuHist), len(ramHist))
	}
	if cpuHist[0] != 1 || cpuHist[29] != 60 {
		t.Fatalf("expected oldest=1 and newest=60 preserved, got first=%v last=%v", cpuHist[0], cpuHist[29])
	}
	if ramHist[0] != 99 || ramHist[29] != 40 {
		t.Fatalf("expected oldest ram=99 and newest ram=40 preserved, got first=%v last=%v", ramHist[0], ramHist[29])
	}
	for i := 1; i < len(cpuHist); i++ {
		if cpuHist[i] <= cpuHist[i-1] {
			t.Fatalf("expected strictly increasing oldest-first cpu series, got %v", cpuHist)
		}
	}
}

func TestBeszelSparklinesGracefulErrorFallback(t *testing.T) {
	for _, statusCode := range []int{http.StatusForbidden, http.StatusNotFound, http.StatusInternalServerError} {
		t.Run(fmt.Sprintf("HTTP_%d", statusCode), func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/api/collections/systems/records", func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"items":[{"id":"sys1","name":"pve1","status":"up","info":{"cpu":24,"mp":48,"dp":61}}]}`))
			})
			mux.HandleFunc("/api/collections/system_stats/records", func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "denied or missing", statusCode)
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()

			svc := NewService(t.TempDir())
			secrets := &config.Secrets{Keys: map[string]string{"t": "k"}}
			board := &config.BoardSpec{Slug: "main"}

			single := svc.EvaluateWidget(context.Background(), &config.DeckConfig{Version: 1}, secrets, board, &config.ItemConfig{
				ID:     "bz-err-single",
				Widget: &config.WidgetConfig{Type: "beszel", URL: srv.URL, Token: "${secret:t}", Options: map[string]any{"system": "pve1"}},
			}, true)
			if single.Error != "" {
				t.Fatalf("single-system should degrade gracefully on HTTP %d, got err=%s", statusCode, single.Error)
			}
			sm := single.Data.(map[string]any)
			if sm["mode"] != "single" || len(sm["metrics"].([]MetricItem)) == 0 {
				t.Fatalf("expected normal single metrics, got %+v", sm)
			}
			if _, ok := sm["cpu_history"]; ok {
				t.Fatalf("expected no cpu_history on fallback, got %+v", sm)
			}

			ov := svc.EvaluateWidget(context.Background(), &config.DeckConfig{Version: 1}, secrets, board, &config.ItemConfig{
				ID:     "bz-err-ov",
				Widget: &config.WidgetConfig{Type: "beszel", URL: srv.URL, Token: "${secret:t}", Options: map[string]any{"sparklines": true}},
			}, true)
			if ov.Error != "" {
				t.Fatalf("overview should degrade gracefully on HTTP %d, got err=%s", statusCode, ov.Error)
			}
			om := ov.Data.(map[string]any)
			rows := om["systems"].([]beszelSystemRow)
			if len(rows) != 1 || rows[0].CPU != "24" || len(rows[0].CPUHistory) != 0 {
				t.Fatalf("expected normal overview row without sparklines, got %+v", rows)
			}
		})
	}
}

func TestBeszelSparklinesSystemIDSanitization(t *testing.T) {
	var statsCalls atomic.Int32
	var seenFilter string

	maliciousID := "bad' || 1=1 || system='"
	mux := http.NewServeMux()
	mux.HandleFunc("/api/collections/systems/records", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"items": []map[string]any{
				{"id": maliciousID, "name": "evil-node", "status": "up", "info": map[string]any{"cpu": 10, "mp": 20, "dp": 30}},
				{"id": "valid_id-01", "name": "good-node", "status": "up", "info": map[string]any{"cpu": 15, "mp": 25, "dp": 35}},
			},
		})
	})
	mux.HandleFunc("/api/collections/system_stats/records", func(w http.ResponseWriter, r *http.Request) {
		statsCalls.Add(1)
		seenFilter = r.URL.Query().Get("filter")
		_, _ = w.Write([]byte(`{"items":[
			{"system":"valid_id-01","type":"1m","created":"2026-12-07 14:02:00Z","stats":{"cpu":20,"mp":30}},
			{"system":"valid_id-01","type":"1m","created":"2026-12-07 14:01:00Z","stats":{"cpu":10,"mp":20}}
		]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	svc := NewService(t.TempDir())
	secrets := &config.Secrets{Keys: map[string]string{"t": "k"}}
	board := &config.BoardSpec{Slug: "main"}

	// 1. Overview skips malicious ID and only queries valid_id-01.
	ov := svc.EvaluateWidget(context.Background(), &config.DeckConfig{Version: 1}, secrets, board, &config.ItemConfig{
		ID:     "bz-san-ov",
		Widget: &config.WidgetConfig{Type: "beszel", URL: srv.URL, Token: "${secret:t}", Options: map[string]any{"sparklines": true}},
	}, true)
	if ov.Error != "" {
		t.Fatalf("overview err: %s", ov.Error)
	}
	if statsCalls.Load() != 1 {
		t.Fatalf("expected 1 stats call, got %d", statsCalls.Load())
	}
	if strings.Contains(seenFilter, "1=1") || strings.Contains(seenFilter, "bad'") {
		t.Fatalf("injection leaked into filter: %q", seenFilter)
	}
	if !strings.Contains(seenFilter, "system='valid_id-01'") {
		t.Fatalf("expected valid_id-01 in filter, got %q", seenFilter)
	}

	// 2. Single-system matching malicious ID by name must NOT call system_stats.
	single := svc.EvaluateWidget(context.Background(), &config.DeckConfig{Version: 1}, secrets, board, &config.ItemConfig{
		ID:     "bz-san-single",
		Widget: &config.WidgetConfig{Type: "beszel", URL: srv.URL, Token: "${secret:t}", Options: map[string]any{"system": "evil-node"}},
	}, true)
	if single.Error != "" {
		t.Fatalf("single err: %s", single.Error)
	}
	if statsCalls.Load() != 1 {
		t.Fatalf("expected 0 extra stats calls for invalid system ID, got %d", statsCalls.Load())
	}
}

func assertFloatSliceEq(t *testing.T, label string, got, want []float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s length mismatch: got %v (%d), want %v (%d)", label, got, len(got), want, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s[%d] mismatch: got %v, want %v (full got=%v want=%v)", label, i, got[i], want[i], got, want)
		}
	}
}
