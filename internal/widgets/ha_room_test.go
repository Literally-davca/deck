package widgets

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"deck/internal/config"
)

func TestHARoomEntityCountValidation(t *testing.T) {
	svc := NewService(t.TempDir())
	cfg := &config.DeckConfig{
		Integrations: config.IntegrationsConfig{
			HomeAssistant: &config.HomeAssistantConfig{
				URL:   "http://127.0.0.1:8123",
				Token: "tok",
			},
		},
	}

	// Nil options / missing entities
	res := svc.evalHARoom(context.Background(), cfg, nil, "main", "room-nil", &config.WidgetConfig{Type: "ha-room"}, false)
	if res.Error == "" {
		t.Fatal("expected error when options are nil")
	}

	// 0 entities
	res = svc.evalHARoom(context.Background(), cfg, nil, "main", "room-0", &config.WidgetConfig{
		Type:    "ha-room",
		Options: map[string]any{"entities": []any{}},
	}, false)
	if res.Error == "" {
		t.Fatal("expected error when options.entities is empty")
	}

	// >6 entities (7)
	seven := make([]any, 7)
	for i := 0; i < 7; i++ {
		seven[i] = map[string]any{"entity_id": "sensor.temp_" + string(rune('a'+i))}
	}
	res = svc.evalHARoom(context.Background(), cfg, nil, "main", "room-7", &config.WidgetConfig{
		Type:    "ha-room",
		Options: map[string]any{"entities": seven},
	}, false)
	if res.Error == "" || !strings.Contains(res.Error, "6") {
		t.Fatalf("expected >6 entities error, got %q", res.Error)
	}
}

func TestHARoomInvalidEntityIDAndKindRejection(t *testing.T) {
	svc := NewService(t.TempDir())
	cfg := &config.DeckConfig{
		Integrations: config.IntegrationsConfig{
			HomeAssistant: &config.HomeAssistantConfig{
				URL:   "http://127.0.0.1:8123",
				Token: "tok",
			},
		},
	}

	invalidIDs := []string{
		"",
		"nodot",
		"light.UpperCase",
		"light.bad-dash",
		"../etc/passwd",
		"light.a.b",
		"light.space here",
	}
	for _, bad := range invalidIDs {
		res := svc.evalHARoom(context.Background(), cfg, nil, "main", "room-bad-id", &config.WidgetConfig{
			Type: "ha-room",
			Options: map[string]any{
				"entities": []any{map[string]any{"entity_id": bad}},
			},
		}, false)
		if res.Error == "" {
			t.Fatalf("expected invalid entity_id %q to be rejected", bad)
		}
	}

	res := svc.evalHARoom(context.Background(), cfg, nil, "main", "room-bad-kind", &config.WidgetConfig{
		Type: "ha-room",
		Options: map[string]any{
			"entities": []any{map[string]any{"entity_id": "light.desk", "kind": "dimmer"}},
		},
	}, false)
	if res.Error == "" || !strings.Contains(res.Error, "kind") {
		t.Fatalf("expected unknown kind rejected, got %q", res.Error)
	}
}

func TestHARoomEvalAutoInferKindAndConcurrencyAndCache(t *testing.T) {
	var hits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ha-secret-tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		hits.Add(1)
		states := map[string]map[string]any{
			"/api/states/sensor.room_temp": {
				"entity_id": "sensor.room_temp",
				"state":     "22.4",
				"attributes": map[string]any{
					"friendly_name":       "Room Temp",
					"unit_of_measurement": "°C",
				},
			},
			"/api/states/binary_sensor.motion": {
				"entity_id": "binary_sensor.motion",
				"state":     "off",
				"attributes": map[string]any{
					"friendly_name": "Motion",
				},
			},
			"/api/states/light.ceiling": {
				"entity_id": "light.ceiling",
				"state":     "on",
				"attributes": map[string]any{
					"friendly_name": "Ceiling Light",
				},
			},
			"/api/states/switch.desk": {
				"entity_id": "switch.desk",
				"state":     "off",
			},
			"/api/states/scene.movie": {
				"entity_id": "scene.movie",
				"state":     "scening",
			},
			"/api/states/light.forced_sensor": {
				"entity_id": "light.forced_sensor",
				"state":     "on",
			},
		}
		payload, ok := states[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(payload)
	}))
	defer ts.Close()

	svc := NewService(t.TempDir())
	secrets := &config.Secrets{Keys: map[string]string{"ha_tok": "ha-secret-tok"}}
	cfg := &config.DeckConfig{
		Integrations: config.IntegrationsConfig{
			HomeAssistant: &config.HomeAssistantConfig{
				URL:   ts.URL,
				Token: "${secret:ha_tok}",
			},
		},
	}
	w := &config.WidgetConfig{
		Type:         "ha-room",
		AllowViewers: true,
		Confirm:      true,
		ConfirmText:  "Toggle room device?",
		Options: map[string]any{
			"entities": []any{
				map[string]any{"entity_id": "sensor.room_temp", "label": "Temp"},
				map[string]any{"entity_id": "binary_sensor.motion"},
				map[string]any{"entity_id": "light.ceiling", "icon": "mdi:ceiling-light"},
				map[string]any{"entity_id": "switch.desk"},
				map[string]any{"entity_id": "scene.movie"},
				map[string]any{"entity_id": "light.forced_sensor", "kind": "sensor"},
			},
		},
	}

	res := svc.evalHARoom(context.Background(), cfg, secrets, "main", "living-room", w, false)
	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	if hits.Load() != 6 {
		t.Fatalf("expected 6 HA state requests, got %d", hits.Load())
	}

	data, ok := res.Data.(map[string]any)
	if !ok {
		t.Fatalf("expected map data, got %T", res.Data)
	}
	if data["allow_viewers"] != true || data["confirm"] != true || data["confirm_text"] != "Toggle room device?" {
		t.Fatalf("expected tile action metadata preserved, got %#v", data)
	}
	entities, ok := data["entities"].([]haRoomEntityState)
	if !ok || len(entities) != 6 {
		t.Fatalf("expected 6 entity states, got %#v", data["entities"])
	}

	if entities[0].Kind != "sensor" || entities[0].Label != "Temp" || entities[0].State != "22.4" || entities[0].Unit != "°C" || !entities[0].Available {
		t.Fatalf("unexpected entity[0]: %+v", entities[0])
	}
	if entities[1].Kind != "sensor" || entities[1].Label != "Motion" || entities[1].Active {
		t.Fatalf("unexpected entity[1]: %+v", entities[1])
	}
	if entities[2].Kind != "toggle" || !entities[2].Active || entities[2].Icon != "mdi:ceiling-light" {
		t.Fatalf("unexpected entity[2]: %+v", entities[2])
	}
	if entities[3].Kind != "toggle" || entities[3].Label != "switch.desk" || entities[3].Active {
		t.Fatalf("unexpected entity[3]: %+v", entities[3])
	}
	if entities[4].Kind != "toggle" {
		t.Fatalf("expected scene.movie auto-inferred as toggle, got %+v", entities[4])
	}
	if entities[5].Kind != "sensor" {
		t.Fatalf("expected explicit kind=sensor override preserved, got %+v", entities[5])
	}

	// Second call with force=false should hit cache (no extra HA requests).
	res2 := svc.evalHARoom(context.Background(), cfg, secrets, "main", "living-room", w, false)
	if res2.Error != "" {
		t.Fatalf("unexpected cached error: %s", res2.Error)
	}
	if hits.Load() != 6 {
		t.Fatalf("expected cache hit with still 6 total requests, got %d", hits.Load())
	}
}

func TestHARoomSingleUnavailableEntityResilience(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/states/sensor.temp":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"entity_id": "sensor.temp",
				"state":     "21.5",
			})
		case "/api/states/light.missing":
			http.NotFound(w, r)
		case "/api/states/sensor.offline":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"entity_id": "sensor.offline",
				"state":     "unavailable",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	svc := NewService(t.TempDir())
	cfg := &config.DeckConfig{
		Integrations: config.IntegrationsConfig{
			HomeAssistant: &config.HomeAssistantConfig{URL: ts.URL, Token: "tok"},
		},
	}
	w := &config.WidgetConfig{
		Type: "ha-room",
		Options: map[string]any{
			"entities": []any{
				map[string]any{"entity_id": "sensor.temp"},
				map[string]any{"entity_id": "light.missing", "label": "Missing Light"},
				map[string]any{"entity_id": "sensor.offline"},
			},
		},
	}

	res := svc.evalHARoom(context.Background(), cfg, nil, "main", "room-resilience", w, false)
	if res.Error != "" {
		t.Fatalf("expected tile to succeed despite 404/unavailable entities, got error: %s", res.Error)
	}
	entities := res.Data.(map[string]any)["entities"].([]haRoomEntityState)
	if !entities[0].Available || entities[0].State != "21.5" {
		t.Fatalf("expected healthy entity[0], got %+v", entities[0])
	}
	if entities[1].Available || entities[1].State != "unavailable" || entities[1].Label != "Missing Light" {
		t.Fatalf("expected inline unavailable for 404 entity[1], got %+v", entities[1])
	}
	if entities[2].Available || entities[2].State != "unavailable" {
		t.Fatalf("expected inline unavailable for HA unavailable entity[2], got %+v", entities[2])
	}
}

func TestHARoomOriginBoundSecretAndSanitizedNetworkError(t *testing.T) {
	// Closed server to force dial error containing 127.0.0.1:<port>
	closed := httptest.NewServer(http.NewServeMux())
	closedURL := closed.URL
	closed.Close()

	svc := NewService(t.TempDir())
	secrets := &config.Secrets{Keys: map[string]string{"ha_tok": "global-secret"}}
	cfg := &config.DeckConfig{
		Integrations: config.IntegrationsConfig{
			HomeAssistant: &config.HomeAssistantConfig{
				URL:   "http://ha.internal:8123",
				Token: "${secret:ha_tok}",
			},
		},
	}

	// Origin-bound secret check: custom URL without widget token must be rejected.
	resCrossOrigin := svc.evalHARoom(context.Background(), cfg, secrets, "main", "room-origin", &config.WidgetConfig{
		Type: "ha-room",
		URL:  closedURL,
		Options: map[string]any{
			"entities": []any{map[string]any{"entity_id": "light.desk"}},
		},
	}, false)
	if resCrossOrigin.Error == "" || !strings.Contains(resCrossOrigin.Error, "cannot reuse the global Home Assistant token") {
		t.Fatalf("expected origin-bound secret error, got %q", resCrossOrigin.Error)
	}

	// Network error must be sanitized (no 127.0.0.1 or port leaked).
	resNet := svc.evalHARoom(context.Background(), cfg, secrets, "main", "room-neterr", &config.WidgetConfig{
		Type:  "ha-room",
		URL:   closedURL,
		Token: "widget-own-token",
		Options: map[string]any{
			"entities": []any{map[string]any{"entity_id": "light.desk"}},
		},
	}, false)
	if resNet.Error == "" {
		t.Fatal("expected network error")
	}
	if strings.Contains(resNet.Error, "127.0.0.1") {
		t.Fatalf("expected IP sanitized from error, got %q", resNet.Error)
	}
}

func TestHARoomActionIDORRejection(t *testing.T) {
	var postCount atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			postCount.Add(1)
		}
		http.Error(w, "should not be reached", http.StatusInternalServerError)
	}))
	defer ts.Close()

	svc := NewService(t.TempDir())
	cfg := &config.DeckConfig{
		Integrations: config.IntegrationsConfig{
			HomeAssistant: &config.HomeAssistantConfig{URL: ts.URL, Token: "tok"},
		},
	}
	item := &config.ItemConfig{
		ID: "room-idor",
		Widget: &config.WidgetConfig{
			Type: "ha-room",
			Options: map[string]any{
				"entities": []any{
					map[string]any{"entity_id": "light.desk"},
					map[string]any{"entity_id": "sensor.temp"},
					map[string]any{"entity_id": "light.readonly", "kind": "sensor"},
				},
			},
		},
	}

	cases := []struct {
		name     string
		entityID string
	}{
		{"empty", ""},
		{"invalid syntax", "light.desk/../evil"},
		{"unlisted entity", "light.other_room"},
		{"auto-inferred sensor", "sensor.temp"},
		{"explicit sensor override", "light.readonly"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := svc.execHARoomAction(context.Background(), cfg, nil, "main", item, tc.entityID); err == nil {
				t.Fatalf("expected IDOR/validation rejection for %q", tc.entityID)
			}
		})
	}
	if postCount.Load() != 0 {
		t.Fatalf("expected 0 POST calls to HA during IDOR rejections, got %d", postCount.Load())
	}
}

func TestHARoomActionToggleAndSceneTurnOnAndCacheInvalidation(t *testing.T) {
	var mu sync.Mutex
	lightState := "off"
	var calls []string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost {
			var body struct {
				EntityID string `json:"entity_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "bad body", http.StatusBadRequest)
				return
			}
			mu.Lock()
			calls = append(calls, r.URL.Path+":"+body.EntityID)
			if r.URL.Path == "/api/services/light/toggle" && body.EntityID == "light.desk" {
				if lightState == "off" {
					lightState = "on"
				} else {
					lightState = "off"
				}
			}
			mu.Unlock()
			_, _ = w.Write([]byte(`[]`))
			return
		}

		switch r.URL.Path {
		case "/api/states/light.desk":
			mu.Lock()
			st := lightState
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"entity_id": "light.desk", "state": st})
		case "/api/states/scene.night":
			_ = json.NewEncoder(w).Encode(map[string]any{"entity_id": "scene.night", "state": "scening"})
		case "/api/states/script.bedtime":
			_ = json.NewEncoder(w).Encode(map[string]any{"entity_id": "script.bedtime", "state": "off"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	svc := NewService(t.TempDir())
	cfg := &config.DeckConfig{
		Integrations: config.IntegrationsConfig{
			HomeAssistant: &config.HomeAssistantConfig{URL: ts.URL, Token: "tok"},
		},
	}
	item := &config.ItemConfig{
		ID: "room-act",
		Widget: &config.WidgetConfig{
			Type: "ha-room",
			Options: map[string]any{
				"entities": []any{
					map[string]any{"entity_id": "light.desk"},
					map[string]any{"entity_id": "scene.night"},
					map[string]any{"entity_id": "script.bedtime"},
				},
			},
		},
	}

	// Populate cache with initial state ("off").
	initial := svc.evalHARoom(context.Background(), cfg, nil, "main", item.ID, item.Widget, false)
	if initial.Error != "" {
		t.Fatalf("initial eval error: %s", initial.Error)
	}
	initEntities := initial.Data.(map[string]any)["entities"].([]haRoomEntityState)
	if initEntities[0].State != "off" {
		t.Fatalf("expected initial light.desk state=off, got %q", initEntities[0].State)
	}

	// Toggle light.desk -> should call /api/services/light/toggle and refresh state to "on".
	res, err := svc.execHARoomAction(context.Background(), cfg, nil, "main", item, "light.desk")
	if err != nil {
		t.Fatalf("execHARoomAction light.desk error: %v", err)
	}
	if res["ok"] != true || res["action"] != "light.toggle" || res["entity_id"] != "light.desk" {
		t.Fatalf("unexpected action result: %#v", res)
	}
	refreshedData := res["data"].(map[string]any)["entities"].([]haRoomEntityState)
	if refreshedData[0].State != "on" || !refreshedData[0].Active {
		t.Fatalf("expected refreshed state=on after toggle, got %+v", refreshedData[0])
	}

	// Cached read with force=false should also reflect "on".
	polled := svc.evalHARoom(context.Background(), cfg, nil, "main", item.ID, item.Widget, false)
	polledEntities := polled.Data.(map[string]any)["entities"].([]haRoomEntityState)
	if polledEntities[0].State != "on" {
		t.Fatalf("expected cached poll state=on after invalidation, got %q", polledEntities[0].State)
	}

	// Scene -> must call /api/services/scene/turn_on.
	resScene, err := svc.execHARoomAction(context.Background(), cfg, nil, "main", item, "scene.night")
	if err != nil {
		t.Fatalf("execHARoomAction scene.night error: %v", err)
	}
	if resScene["action"] != "scene.turn_on" {
		t.Fatalf("expected scene.turn_on, got %#v", resScene)
	}

	// Script -> must call /api/services/script/turn_on.
	resScript, err := svc.execHARoomAction(context.Background(), cfg, nil, "main", item, "script.bedtime")
	if err != nil {
		t.Fatalf("execHARoomAction script.bedtime error: %v", err)
	}
	if resScript["action"] != "script.turn_on" {
		t.Fatalf("expected script.turn_on, got %#v", resScript)
	}

	mu.Lock()
	defer mu.Unlock()
	expected := []string{
		"/api/services/light/toggle:light.desk",
		"/api/services/scene/turn_on:scene.night",
		"/api/services/script/turn_on:script.bedtime",
	}
	if len(calls) != len(expected) {
		t.Fatalf("expected calls %v, got %v", expected, calls)
	}
	for i := range expected {
		if calls[i] != expected[i] {
			t.Fatalf("call[%d]: expected %s, got %s", i, expected[i], calls[i])
		}
	}
}
