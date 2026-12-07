package widgets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"deck/internal/config"
)

const (
	haRoomDefaultRefresh = 15 * time.Second
	haRoomMaxEntities    = 6
	haRoomMaxWorkers     = 6
)

var haRoomEntityIDRe = regexp.MustCompile(`^[a-z0-9_]+\.[a-z0-9_]+$`)

type haRoomEntitySpec struct {
	EntityID string `json:"entity_id"`
	Label    string `json:"label,omitempty"`
	Kind     string `json:"kind,omitempty"`
	Icon     string `json:"icon,omitempty"`
	Domain   string `json:"-"`
}

type haRoomEntityState struct {
	EntityID     string `json:"entity_id"`
	Domain       string `json:"domain"`
	Kind         string `json:"kind"`
	Label        string `json:"label"`
	Icon         string `json:"icon,omitempty"`
	State        string `json:"state"`
	Unit         string `json:"unit,omitempty"`
	FriendlyName string `json:"friendly_name,omitempty"`
	Active       bool   `json:"active"`
	Available    bool   `json:"available"`
	LastChanged  string `json:"last_changed,omitempty"`
	Error        string `json:"error,omitempty"`
}

type haRoomFetchResult struct {
	state      haRoomEntityState
	netErr     error
	authErr    bool
	notFound   bool
	statusCode int
}

func haRoomCacheKey(boardSlug, itemID string) string {
	return fmt.Sprintf("widget:%s:%s:haroom", boardSlug, itemID)
}

func haRoomInvalidateCache(c *EngineCache, boardSlug, itemID string) {
	if c == nil {
		return
	}
	exact := haRoomCacheKey(boardSlug, itemID)
	tabPrefix := "widget:" + boardSlug + ":" + itemID + "_tab_"
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, el := range c.items {
		if k == exact || (strings.HasPrefix(k, tabPrefix) && strings.HasSuffix(k, ":haroom")) {
			delete(c.items, k)
			c.ll.Remove(el)
		}
	}
}

func haRoomIsToggleDomain(domain string) bool {
	switch domain {
	case "light", "switch", "fan", "input_boolean", "cover", "script", "scene":
		return true
	default:
		return false
	}
}

func haRoomResolveKind(domain, explicit string) (string, error) {
	k := strings.ToLower(strings.TrimSpace(explicit))
	switch k {
	case "":
		if haRoomIsToggleDomain(domain) {
			return "toggle", nil
		}
		return "sensor", nil
	case "sensor", "toggle":
		return k, nil
	default:
		return "", fmt.Errorf("invalid entity kind %q (must be \"sensor\" or \"toggle\")", explicit)
	}
}

func haRoomIsActiveState(state string) bool {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "on", "open", "unlocked", "home", "playing", "heating":
		return true
	default:
		return false
	}
}

func haRoomParseEntityEntry(raw any) (haRoomEntitySpec, error) {
	var spec haRoomEntitySpec
	switch v := raw.(type) {
	case haRoomEntitySpec:
		spec = v
	case *haRoomEntitySpec:
		if v == nil {
			return haRoomEntitySpec{}, errors.New("ha-room entity entry cannot be null")
		}
		spec = *v
	case string:
		spec.EntityID = v
	case map[string]any:
		if eid, ok := v["entity_id"].(string); ok {
			spec.EntityID = eid
		}
		if lbl, ok := v["label"].(string); ok {
			spec.Label = lbl
		}
		if knd, ok := v["kind"].(string); ok {
			spec.Kind = knd
		}
		if icn, ok := v["icon"].(string); ok {
			spec.Icon = icn
		}
	case map[string]string:
		spec.EntityID = v["entity_id"]
		spec.Label = v["label"]
		spec.Kind = v["kind"]
		spec.Icon = v["icon"]
	case map[any]any:
		if eid, ok := v["entity_id"].(string); ok {
			spec.EntityID = eid
		}
		if lbl, ok := v["label"].(string); ok {
			spec.Label = lbl
		}
		if knd, ok := v["kind"].(string); ok {
			spec.Kind = knd
		}
		if icn, ok := v["icon"].(string); ok {
			spec.Icon = icn
		}
	default:
		return haRoomEntitySpec{}, errors.New("each entry in options.entities must be an object with entity_id")
	}

	spec.EntityID = strings.TrimSpace(spec.EntityID)
	spec.Label = strings.TrimSpace(spec.Label)
	spec.Icon = strings.TrimSpace(spec.Icon)
	if spec.EntityID == "" {
		return haRoomEntitySpec{}, errors.New("entity_id is required for each ha-room entity")
	}
	if !haRoomEntityIDRe.MatchString(spec.EntityID) {
		return haRoomEntitySpec{}, fmt.Errorf("invalid Home Assistant entity_id %q", spec.EntityID)
	}
	dotIdx := strings.IndexByte(spec.EntityID, '.')
	spec.Domain = spec.EntityID[:dotIdx]
	resolvedKind, err := haRoomResolveKind(spec.Domain, spec.Kind)
	if err != nil {
		return haRoomEntitySpec{}, fmt.Errorf("%s: %w", spec.EntityID, err)
	}
	spec.Kind = resolvedKind
	return spec, nil
}

func haRoomParseEntities(options map[string]any) ([]haRoomEntitySpec, error) {
	if options == nil {
		return nil, errors.New("at least 1 Home Assistant entity is required in options.entities")
	}
	rawVal, ok := options["entities"]
	if !ok || rawVal == nil {
		return nil, errors.New("at least 1 Home Assistant entity is required in options.entities")
	}

	var rawItems []any
	switch s := rawVal.(type) {
	case []haRoomEntitySpec:
		rawItems = make([]any, len(s))
		for i := range s {
			rawItems[i] = s[i]
		}
	case []map[string]any:
		rawItems = make([]any, len(s))
		for i := range s {
			rawItems[i] = s[i]
		}
	case []string:
		rawItems = make([]any, len(s))
		for i := range s {
			rawItems[i] = s[i]
		}
	case []any:
		rawItems = s
	default:
		return nil, errors.New("options.entities must be a list of entities")
	}

	if len(rawItems) == 0 {
		return nil, errors.New("at least 1 Home Assistant entity is required in options.entities")
	}
	if len(rawItems) > haRoomMaxEntities {
		return nil, fmt.Errorf("ha-room supports at most %d entities (got %d)", haRoomMaxEntities, len(rawItems))
	}

	specs := make([]haRoomEntitySpec, 0, len(rawItems))
	for _, item := range rawItems {
		spec, err := haRoomParseEntityEntry(item)
		if err != nil {
			return nil, err
		}
		specs = append(specs, spec)
	}
	return specs, nil
}

func haRoomFetchEntityState(ctx context.Context, baseURL, tok string, cli *http.Client, spec haRoomEntitySpec) haRoomFetchResult {
	fallbackLabel := spec.Label
	if fallbackLabel == "" {
		fallbackLabel = spec.EntityID
	}
	baseRow := haRoomEntityState{
		EntityID: spec.EntityID,
		Domain:   spec.Domain,
		Kind:     spec.Kind,
		Label:    fallbackLabel,
		Icon:     spec.Icon,
		State:    "unavailable",
	}

	endpoint := baseURL + "/api/states/" + url.PathEscape(spec.EntityID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		baseRow.Error = "invalid request"
		return haRoomFetchResult{state: baseRow, netErr: err}
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")

	resp, err := cli.Do(req)
	if err != nil {
		sErr := sanitizeProxyError(err)
		baseRow.Error = sErr.Error()
		return haRoomFetchResult{state: baseRow, netErr: sErr}
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		baseRow.Error = "Home Assistant rejected the access token (HTTP 401/403)"
		return haRoomFetchResult{state: baseRow, authErr: true, statusCode: resp.StatusCode}
	}
	if resp.StatusCode == http.StatusNotFound {
		baseRow.Error = "entity not found"
		return haRoomFetchResult{state: baseRow, notFound: true, statusCode: resp.StatusCode}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		baseRow.Error = fmt.Sprintf("Home Assistant returned HTTP %d", resp.StatusCode)
		return haRoomFetchResult{
			state:      baseRow,
			netErr:     errors.New(baseRow.Error),
			statusCode: resp.StatusCode,
		}
	}

	var payload struct {
		EntityID    string         `json:"entity_id"`
		State       string         `json:"state"`
		Attributes  map[string]any `json:"attributes"`
		LastChanged string         `json:"last_changed"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&payload); err != nil {
		baseRow.Error = "invalid Home Assistant response"
		return haRoomFetchResult{state: baseRow, netErr: err}
	}

	fn, _ := payload.Attributes["friendly_name"].(string)
	fn = strings.TrimSpace(fn)
	unit, _ := payload.Attributes["unit_of_measurement"].(string)
	unit = strings.TrimSpace(unit)

	label := spec.Label
	if label == "" {
		if fn != "" {
			label = fn
		} else {
			label = spec.EntityID
		}
	}
	stateVal := strings.TrimSpace(payload.State)
	if stateVal == "" {
		stateVal = "unavailable"
	}
	lowState := strings.ToLower(stateVal)
	available := lowState != "unavailable" && lowState != "unknown"

	return haRoomFetchResult{
		state: haRoomEntityState{
			EntityID:     spec.EntityID,
			Domain:       spec.Domain,
			Kind:         spec.Kind,
			Label:        label,
			Icon:         spec.Icon,
			State:        stateVal,
			Unit:         unit,
			FriendlyName: fn,
			Active:       available && haRoomIsActiveState(stateVal),
			Available:    available,
			LastChanged:  payload.LastChanged,
		},
		statusCode: resp.StatusCode,
	}
}

func haRoomFetchAllEntities(ctx context.Context, baseURL, tok string, cli *http.Client, specs []haRoomEntitySpec) ([]haRoomEntityState, error) {
	results := make([]haRoomFetchResult, len(specs))
	workers := len(specs)
	if workers > haRoomMaxWorkers {
		workers = haRoomMaxWorkers
	}
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i, spec := range specs {
		wg.Add(1)
		go func(idx int, sp haRoomEntitySpec) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = haRoomFetchResult{
					state: haRoomEntityState{
						EntityID: sp.EntityID,
						Domain:   sp.Domain,
						Kind:     sp.Kind,
						Label:    sp.Label,
						Icon:     sp.Icon,
						State:    "unavailable",
						Error:    "upstream request timed out",
					},
					netErr: sanitizeProxyError(ctx.Err()),
				}
				return
			}
			results[idx] = haRoomFetchEntityState(ctx, baseURL, tok, cli, sp)
		}(i, spec)
	}
	wg.Wait()

	out := make([]haRoomEntityState, len(specs))
	var firstAuthErr bool
	var firstNetErr error
	hasHealthyOr404 := false
	for i, r := range results {
		out[i] = r.state
		if r.authErr {
			firstAuthErr = true
			continue
		}
		if r.netErr != nil {
			if firstNetErr == nil {
				firstNetErr = r.netErr
			}
			continue
		}
		// Either 200 OK or 404 (missing single entity) counts as reachable HA server.
		hasHealthyOr404 = true
	}

	if firstAuthErr {
		return nil, errors.New("Home Assistant rejected the access token (HTTP 401/403)")
	}
	if !hasHealthyOr404 && firstNetErr != nil {
		return nil, firstNetErr
	}
	return out, nil
}

func (s *Service) evalHARoom(ctx context.Context, cfg *config.DeckConfig, secrets *config.Secrets, boardSlug, itemID string, w *config.WidgetConfig, force bool) CacheResult {
	if w == nil {
		return CacheResult{Error: "widget is required", FetchedAt: time.Now()}
	}
	specs, err := haRoomParseEntities(w.Options)
	if err != nil {
		return CacheResult{Error: err.Error(), FetchedAt: time.Now()}
	}
	ttl := parseDurationOr(w.Refresh, haRoomDefaultRefresh)
	cacheKey := haRoomCacheKey(boardSlug, itemID)
	return s.cache.GetOrFetch(ctx, cacheKey, ttl, force, func(ctx context.Context) (any, error) {
		baseURL, tok, cli, err := resolveHARequest(cfg, w, secrets)
		if err != nil {
			return nil, err
		}
		entities, err := haRoomFetchAllEntities(ctx, baseURL, tok, cli, specs)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"entities":      entities,
			"confirm":       w.Confirm,
			"confirm_text":  w.ConfirmText,
			"allow_viewers": w.AllowViewers,
		}, nil
	})
}

func (s *Service) execHARoomAction(ctx context.Context, cfg *config.DeckConfig, secrets *config.Secrets, boardSlug string, item *config.ItemConfig, entityID string) (map[string]any, error) {
	if item == nil || item.Widget == nil {
		return nil, errors.New("widget is required")
	}
	w := item.Widget
	entityID = strings.TrimSpace(entityID)
	if entityID == "" || !haRoomEntityIDRe.MatchString(entityID) {
		return nil, errors.New("valid entity_id is required")
	}
	specs, err := haRoomParseEntities(w.Options)
	if err != nil {
		return nil, err
	}

	var matched *haRoomEntitySpec
	for i := range specs {
		if specs[i].EntityID == entityID {
			matched = &specs[i]
			break
		}
	}
	if matched == nil {
		return nil, fmt.Errorf("entity %q is not configured in this ha-room widget", entityID)
	}
	if matched.Kind != "toggle" {
		return nil, fmt.Errorf("entity %q has kind %q and cannot be toggled", entityID, matched.Kind)
	}

	serviceName := "toggle"
	if matched.Domain == "scene" || matched.Domain == "script" {
		serviceName = "turn_on"
	}

	baseURL, tok, cli, err := resolveHARequest(cfg, w, secrets)
	if err != nil {
		return nil, err
	}

	bodyBytes, _ := json.Marshal(map[string]any{"entity_id": entityID})
	endpoint := fmt.Sprintf("%s/api/services/%s/%s", baseURL, url.PathEscape(matched.Domain), url.PathEscape(serviceName))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")

	resp, err := cli.Do(req)
	if err != nil {
		return nil, sanitizeProxyError(err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	_ = resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, errors.New("Home Assistant rejected the access token (HTTP 401/403)")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Home Assistant service returned HTTP %d", resp.StatusCode)
	}

	haRoomInvalidateCache(s.cache, boardSlug, item.ID)
	refreshed := s.evalHARoom(ctx, cfg, secrets, boardSlug, item.ID, w, true)

	res := map[string]any{
		"ok":        true,
		"entity_id": entityID,
		"action":    matched.Domain + "." + serviceName,
		"data":      refreshed.Data,
	}
	if refreshed.Error != "" {
		res["refresh_error"] = refreshed.Error
	}
	return res, nil
}
