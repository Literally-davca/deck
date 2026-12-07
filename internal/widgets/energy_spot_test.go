package widgets

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"deck/internal/config"
)

func energySpotFloatPtr(v float64) *float64 {
	return &v
}

func assertFloatClose(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("%s = %v, want %v", name, got, want)
	}
}

func withEnergySpotTestEnv(t *testing.T, baseURL string, fixedNow time.Time) {
	t.Helper()
	origURL := energyChartsBaseURL
	origNow := energyNow
	if baseURL != "" {
		energyChartsBaseURL = baseURL
	}
	if !fixedNow.IsZero() {
		energyNow = func() time.Time { return fixedNow }
	}
	t.Cleanup(func() {
		energyChartsBaseURL = origURL
		energyNow = origNow
	})
}

func TestEnergySpotAPIConversionFxAndCheapestWindow(t *testing.T) {
	day := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	now := day.Add(10*time.Hour + 15*time.Minute) // 10:15 UTC

	// 24 hourly EUR/MWh prices:
	// - Hour 01:00 is very cheap (10 EUR/MWh) but already in the past.
	// - Hour 10:00 (current) is 120 EUR/MWh -> 0.12 EUR/kWh -> 3.0 CZK/kWh (at fx_rate=25).
	// - Hours 13:00 & 14:00 are cheapest upcoming 2h window: 40 & 60 EUR/MWh -> avg 50 EUR/MWh -> 0.05 EUR/kWh -> 1.25 CZK/kWh.
	// - Hour 20:00 is max: 240 EUR/MWh -> 0.24 EUR/kWh -> 6.0 CZK/kWh.
	unixSec := make([]int64, 24)
	prices := make([]*float64, 24)
	for h := 0; h < 24; h++ {
		unixSec[h] = day.Add(time.Duration(h) * time.Hour).Unix()
		p := 100.0
		switch h {
		case 1, 2:
			p = 10.0 // past, should NOT be chosen as upcoming cheapest_window
		case 10:
			p = 120.0
		case 13:
			p = 40.0
		case 14:
			p = 60.0
		case 20:
			p = 240.0
		}
		prices[h] = energySpotFloatPtr(p)
	}

	var gotBzn string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/price" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		gotBzn = r.URL.Query().Get("bzn")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"unix_seconds": unixSec,
			"price":        prices,
		})
	}))
	defer ts.Close()
	withEnergySpotTestEnv(t, ts.URL, now)

	svc := NewService(t.TempDir())

	// 1. Default EUR/kWh with zone normalization ("cz" -> "CZ").
	res := svc.evalEnergySpot(context.Background(), &config.DeckConfig{}, nil, "main", "spot-eur", &config.WidgetConfig{
		Type: "energy-spot",
		Options: map[string]any{
			"zone": "cz",
		},
	}, true)
	if res.Error != "" {
		t.Fatalf("evalEnergySpot error: %s", res.Error)
	}
	if gotBzn != "CZ" {
		t.Fatalf("bzn query = %q, want CZ", gotBzn)
	}
	data, ok := res.Data.(energySpotData)
	if !ok {
		t.Fatalf("unexpected data type %T", res.Data)
	}
	if data.Unit != "EUR/kWh" || data.Currency != "EUR" || data.Zone != "CZ" {
		t.Fatalf("unexpected metadata: %+v", data)
	}
	if data.CurrentPrice == nil {
		t.Fatal("expected current_price")
	}
	assertFloatClose(t, "current_price", *data.CurrentPrice, 0.12)
	assertFloatClose(t, "today_min", *data.TodayMin, 0.01)
	assertFloatClose(t, "today_max", *data.TodayMax, 0.24)
	if len(data.Slots) != 24 {
		t.Fatalf("len(slots) = %d, want 24", len(data.Slots))
	}
	if data.Slots[0].Start != "2026-12-07T00:00:00Z" {
		t.Fatalf("slot[0].start = %q, want UTC ISO-8601", data.Slots[0].Start)
	}
	if data.CheapestWindow == nil {
		t.Fatal("expected cheapest_window")
	}
	if data.CheapestWindow.Start != "2026-12-07T13:00:00Z" || data.CheapestWindow.End != "2026-12-07T15:00:00Z" {
		t.Fatalf("cheapest_window = %+v, want 13:00Z..15:00Z", data.CheapestWindow)
	}
	assertFloatClose(t, "cheapest_window.avg_price", data.CheapestWindow.AvgPrice, 0.05)

	// 2. FX rate + custom currency (CZK/kWh).
	resFX := svc.evalEnergySpot(context.Background(), &config.DeckConfig{}, nil, "main", "spot-czk", &config.WidgetConfig{
		Type: "energy-spot",
		Options: map[string]any{
			"zone":         "DE-LU",
			"unit":         "kwh",
			"fx_rate":      25.0,
			"currency":     "CZK",
			"window_hours": 2,
		},
	}, true)
	if resFX.Error != "" {
		t.Fatalf("evalEnergySpot fx error: %s", resFX.Error)
	}
	dataFX := resFX.Data.(energySpotData)
	if dataFX.Unit != "CZK/kWh" || dataFX.Currency != "CZK" {
		t.Fatalf("unexpected fx metadata: %+v", dataFX)
	}
	assertFloatClose(t, "fx current_price", *dataFX.CurrentPrice, 3.0)
	assertFloatClose(t, "fx cheapest_window.avg_price", dataFX.CheapestWindow.AvgPrice, 1.25)

	// 3. MWh unit mode (no /1000 division).
	resMWh := svc.evalEnergySpot(context.Background(), &config.DeckConfig{}, nil, "main", "spot-mwh", &config.WidgetConfig{
		Type: "energy-spot",
		Options: map[string]any{
			"zone": "IT-North",
			"unit": "mwh",
		},
	}, true)
	if resMWh.Error != "" {
		t.Fatalf("evalEnergySpot mwh error: %s", resMWh.Error)
	}
	dataMWh := resMWh.Data.(energySpotData)
	if dataMWh.Unit != "EUR/MWh" {
		t.Fatalf("mwh unit = %q, want EUR/MWh", dataMWh.Unit)
	}
	assertFloatClose(t, "mwh current_price", *dataMWh.CurrentPrice, 120.0)
}

func TestEnergySpotNegativePricesAndNilGapSafety(t *testing.T) {
	day := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	now := day.Add(11 * time.Hour)

	// All prices are strictly negative (solar/wind surplus day), plus a nil gap at 13:00!
	// Slots:
	// 11:00 -> -20 EUR/MWh (-0.02 kWh)
	// 12:00 -> -80 EUR/MWh (-0.08 kWh)
	// 13:00 -> nil (missing!) -> must NOT pair 12:00 with 14:00 as consecutive!
	// 14:00 -> -120 EUR/MWh (-0.12 kWh)
	// 15:00 -> -60 EUR/MWh (-0.06 kWh)
	// 16:00 -> -50 EUR/MWh (-0.05 kWh)
	// 17:00 -> -10 EUR/MWh (-0.01 kWh)
	// Expected:
	// - today_min = -0.12
	// - today_max = -0.01 (must NOT be 0.0!)
	// - cheapest 2h consecutive window = 14:00..16:00 (avg -0.09)
	unixSec := []int64{
		day.Add(11 * time.Hour).Unix(),
		day.Add(12 * time.Hour).Unix(),
		day.Add(13 * time.Hour).Unix(),
		day.Add(14 * time.Hour).Unix(),
		day.Add(15 * time.Hour).Unix(),
		day.Add(16 * time.Hour).Unix(),
		day.Add(17 * time.Hour).Unix(),
	}
	prices := []*float64{
		energySpotFloatPtr(-20),
		energySpotFloatPtr(-80),
		nil,
		energySpotFloatPtr(-120),
		energySpotFloatPtr(-60),
		energySpotFloatPtr(-50),
		energySpotFloatPtr(-10),
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"unix_seconds": unixSec,
			"price":        prices,
		})
	}))
	defer ts.Close()
	withEnergySpotTestEnv(t, ts.URL, now)

	svc := NewService(t.TempDir())
	res := svc.evalEnergySpot(context.Background(), &config.DeckConfig{}, nil, "main", "neg", &config.WidgetConfig{
		Type: "energy-spot",
		Options: map[string]any{
			"zone":         "DE-LU",
			"window_hours": 2,
		},
	}, true)
	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	data := res.Data.(energySpotData)
	assertFloatClose(t, "current_price", *data.CurrentPrice, -0.02)
	assertFloatClose(t, "today_min", *data.TodayMin, -0.12)
	assertFloatClose(t, "today_max", *data.TodayMax, -0.01)
	if len(data.Slots) != 6 {
		t.Fatalf("len(slots) = %d, want 6 (nil skipped)", len(data.Slots))
	}
	if data.CheapestWindow == nil {
		t.Fatal("expected cheapest_window")
	}
	if data.CheapestWindow.Start != "2026-12-07T14:00:00Z" || data.CheapestWindow.End != "2026-12-07T16:00:00Z" {
		t.Fatalf("cheapest_window = %+v, want 14:00Z..16:00Z (skipping 12:00+14:00 across nil gap)", data.CheapestWindow)
	}
	assertFloatClose(t, "cheapest_window.avg_price", data.CheapestWindow.AvgPrice, -0.09)
}

func TestEnergySpotAllPositiveAndZeroJSONSerialization(t *testing.T) {
	day := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	now := day.Add(10 * time.Hour)

	unixSec := []int64{
		day.Add(10 * time.Hour).Unix(),
		day.Add(11 * time.Hour).Unix(),
		day.Add(12 * time.Hour).Unix(),
	}
	prices := []*float64{
		energySpotFloatPtr(0.0),
		energySpotFloatPtr(50.0),
		energySpotFloatPtr(100.0),
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"unix_seconds": unixSec,
			"price":        prices,
		})
	}))
	defer ts.Close()
	withEnergySpotTestEnv(t, ts.URL, now)

	svc := NewService(t.TempDir())
	res := svc.evalEnergySpot(context.Background(), &config.DeckConfig{}, nil, "main", "zero", &config.WidgetConfig{
		Type:    "energy-spot",
		Options: map[string]any{"zone": "CZ"},
	}, true)
	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	rawJSON, err := json.Marshal(res.Data)
	if err != nil {
		t.Fatalf("marshal error: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(rawJSON, &m); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	if _, ok := m["current_price"]; !ok {
		t.Fatalf("expected current_price=0 to be serialized in JSON, got %s", string(rawJSON))
	}
	if _, ok := m["today_min"]; !ok {
		t.Fatalf("expected today_min=0 to be serialized in JSON, got %s", string(rawJSON))
	}

	// Also verify strictly positive day does NOT initialize today_min to 0.0.
	prices[0] = energySpotFloatPtr(80.0)
	resPos := svc.evalEnergySpot(context.Background(), &config.DeckConfig{}, nil, "main", "pos", &config.WidgetConfig{
		Type:    "energy-spot",
		Options: map[string]any{"zone": "CZ"},
	}, true)
	if resPos.Error != "" {
		t.Fatalf("unexpected error: %s", resPos.Error)
	}
	dataPos := resPos.Data.(energySpotData)
	assertFloatClose(t, "positive today_min", *dataPos.TodayMin, 0.05)
	assertFloatClose(t, "positive today_max", *dataPos.TodayMax, 0.10)
}

func TestEnergySpotZoneAllowlistAndValidation(t *testing.T) {
	svc := NewService(t.TempDir())

	badZones := []string{"XX", "CZ&evil=1", "../etc/passwd", "http://127.0.0.1", "US-CA"}
	for _, z := range badZones {
		res := svc.evalEnergySpot(context.Background(), &config.DeckConfig{}, nil, "main", "bad-zone", &config.WidgetConfig{
			Type:    "energy-spot",
			Options: map[string]any{"zone": z},
		}, true)
		if res.Error == "" {
			t.Fatalf("expected zone %q to be rejected", z)
		}
	}

	resBadSrc := svc.evalEnergySpot(context.Background(), &config.DeckConfig{}, nil, "main", "bad-src", &config.WidgetConfig{
		Type:    "energy-spot",
		Options: map[string]any{"source": "ftp"},
	}, true)
	if resBadSrc.Error == "" {
		t.Fatal("expected unsupported source to be rejected")
	}

	resBadHA := svc.evalEnergySpot(context.Background(), &config.DeckConfig{}, nil, "main", "bad-ha", &config.WidgetConfig{
		Type: "energy-spot",
		Options: map[string]any{
			"source":    "ha",
			"entity_id": "sensor.Bad/../../secrets",
		},
	}, true)
	if resBadHA.Error == "" {
		t.Fatal("expected invalid entity_id to be rejected")
	}
}

func TestEnergySpotHAWithAndWithoutHourlyAttributes(t *testing.T) {
	day := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	now := day.Add(9*time.Hour + 30*time.Minute)
	withEnergySpotTestEnv(t, "", now)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ha-secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/states/sensor.spot_simple":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"entity_id": "sensor.spot_simple",
				"state":     "2.45",
				"attributes": map[string]any{
					"friendly_name":       "Spot Price Simple",
					"unit_of_measurement": "CZK/kWh",
				},
			})
		case "/api/states/sensor.nordpool_kwh":
			today := make([]float64, 24)
			for i := 0; i < 24; i++ {
				today[i] = 0.18
			}
			today[14] = -0.04
			today[15] = -0.02
			today[20] = 0.35
			_ = json.NewEncoder(w).Encode(map[string]any{
				"entity_id": "sensor.nordpool_kwh",
				"state":     "0.18",
				"attributes": map[string]any{
					"friendly_name":       "NordPool Spot",
					"unit_of_measurement": "EUR/kWh",
					"today":               today,
				},
			})
		case "/api/states/sensor.tibber_prices":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"entity_id": "sensor.tibber_prices",
				"state":     "0.15",
				"attributes": map[string]any{
					"unit_of_measurement": "EUR/kWh",
					"prices": []map[string]any{
						{"start": day.Add(10 * time.Hour).Format(time.RFC3339), "price": 0.20},
						{"start": day.Add(11 * time.Hour).Format(time.RFC3339), "price": 0.04},
						{"start": day.Add(12 * time.Hour).Format(time.RFC3339), "price": 0.06},
						{"start": day.Add(13 * time.Hour).Format(time.RFC3339), "price": 0.30},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	cfg := &config.DeckConfig{
		Integrations: config.IntegrationsConfig{
			HomeAssistant: &config.HomeAssistantConfig{
				URL:   ts.URL,
				Token: "${secret:ha_tok}",
			},
		},
	}
	secrets := &config.Secrets{Keys: map[string]string{"ha_tok": "ha-secret"}}
	svc := NewService(t.TempDir())

	// 1. HA sensor WITHOUT hourly attributes: current price + unit, no error, cheapest_window omitted.
	resSimple := svc.evalEnergySpot(context.Background(), cfg, secrets, "main", "ha-simple", &config.WidgetConfig{
		Type: "energy-spot",
		Options: map[string]any{
			"source":    "ha",
			"entity_id": "sensor.spot_simple",
			"currency":  "CZK",
		},
	}, true)
	if resSimple.Error != "" {
		t.Fatalf("ha simple error: %s", resSimple.Error)
	}
	dSimple := resSimple.Data.(energySpotData)
	if dSimple.Unit != "CZK/kWh" || dSimple.FriendlyName != "Spot Price Simple" {
		t.Fatalf("unexpected simple HA metadata: %+v", dSimple)
	}
	assertFloatClose(t, "simple current_price", *dSimple.CurrentPrice, 2.45)
	if dSimple.CheapestWindow != nil || dSimple.TodayMin != nil || len(dSimple.Slots) != 0 {
		t.Fatalf("expected no window/min/slots when hourly attributes absent, got %+v", dSimple)
	}

	// 2. HA sensor WITH NordPool `today` array including negative prices.
	resNP := svc.evalEnergySpot(context.Background(), cfg, secrets, "main", "ha-np", &config.WidgetConfig{
		Type: "energy-spot",
		Options: map[string]any{
			"source":       "ha",
			"entity_id":    "sensor.nordpool_kwh",
			"window_hours": 2,
		},
	}, true)
	if resNP.Error != "" {
		t.Fatalf("ha nordpool error: %s", resNP.Error)
	}
	dNP := resNP.Data.(energySpotData)
	assertFloatClose(t, "np current_price", *dNP.CurrentPrice, 0.18)
	assertFloatClose(t, "np today_min", *dNP.TodayMin, -0.04)
	assertFloatClose(t, "np today_max", *dNP.TodayMax, 0.35)
	if dNP.CheapestWindow == nil {
		t.Fatal("expected np cheapest_window")
	}
	assertFloatClose(t, "np cheapest_window.avg_price", dNP.CheapestWindow.AvgPrice, -0.03)

	// 3. HA sensor WITH `prices` object list.
	resTibber := svc.evalEnergySpot(context.Background(), cfg, secrets, "main", "ha-tibber", &config.WidgetConfig{
		Type: "energy-spot",
		Options: map[string]any{
			"source":       "ha",
			"entity_id":    "sensor.tibber_prices",
			"window_hours": 2,
		},
	}, true)
	if resTibber.Error != "" {
		t.Fatalf("ha tibber error: %s", resTibber.Error)
	}
	dTib := resTibber.Data.(energySpotData)
	if dTib.CheapestWindow == nil || dTib.CheapestWindow.Start != "2026-12-07T11:00:00Z" || dTib.CheapestWindow.End != "2026-12-07T13:00:00Z" {
		t.Fatalf("unexpected tibber cheapest_window: %+v", dTib.CheapestWindow)
	}
	assertFloatClose(t, "tibber cheapest_window.avg_price", dTib.CheapestWindow.AvgPrice, 0.05)

	// 4. Origin-bound secret isolation: custom URL without widget token must NOT reuse global HA token.
	resIsolation := svc.evalEnergySpot(context.Background(), cfg, secrets, "main", "ha-evil", &config.WidgetConfig{
		Type: "energy-spot",
		URL:  "https://attacker.example.com:8123",
		Options: map[string]any{
			"source":    "ha",
			"entity_id": "sensor.spot_simple",
		},
	}, true)
	if resIsolation.Error == "" || !strings.Contains(resIsolation.Error, "cannot reuse") {
		t.Fatalf("expected origin-bound HA secret isolation error, got %q", resIsolation.Error)
	}
}

func TestEnergySpotSWRStaleAndWindowClamping(t *testing.T) {
	day := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	now := day.Add(22 * time.Hour) // only 22:00 and 23:00 remaining

	unixSec := []int64{
		day.Add(22 * time.Hour).Unix(),
		day.Add(23 * time.Hour).Unix(),
	}
	prices := []*float64{
		energySpotFloatPtr(100),
		energySpotFloatPtr(80),
	}

	failNext := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failNext {
			http.Error(w, "rate limited", http.StatusTooManyRequests)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"unix_seconds": unixSec,
			"price":        prices,
		})
	}))
	defer ts.Close()
	withEnergySpotTestEnv(t, ts.URL, now)

	svc := NewService(t.TempDir())

	// window_hours=10 clamps to 6; since only 2 upcoming slots exist, cheapest_window is nil.
	res := svc.evalEnergySpot(context.Background(), &config.DeckConfig{}, nil, "main", "swr", &config.WidgetConfig{
		Type: "energy-spot",
		Options: map[string]any{
			"zone":         "CZ",
			"window_hours": 10,
		},
	}, true)
	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	data := res.Data.(energySpotData)
	if data.WindowHours != 6 {
		t.Fatalf("WindowHours = %d, want 6 (clamped)", data.WindowHours)
	}
	if data.CheapestWindow != nil {
		t.Fatalf("expected nil cheapest_window when only 2 upcoming slots exist for 6h window, got %+v", data.CheapestWindow)
	}

	// Subsequent upstream 429 serves stale cached payload.
	failNext = true
	staleRes := svc.evalEnergySpot(context.Background(), &config.DeckConfig{}, nil, "main", "swr", &config.WidgetConfig{
		Type: "energy-spot",
		Options: map[string]any{
			"zone":         "CZ",
			"window_hours": 10,
		},
	}, true)
	if !staleRes.Stale || staleRes.Data == nil {
		t.Fatalf("expected stale SWR fallback on upstream 429, got %+v", staleRes)
	}
}
