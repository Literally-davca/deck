package widgets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"deck/internal/config"
)

var (
	// energyChartsBaseURL can be overridden in tests to point at an httptest.Server.
	energyChartsBaseURL = "https://api.energy-charts.info"
	// energyNow can be overridden in tests for deterministic time-window calculations.
	energyNow = time.Now
)

var energyEntityIDRe = regexp.MustCompile(`^[a-z0-9_]+\.[a-z0-9_]+$`)

// energyAllowedZones maps uppercased bidding zone identifiers to their canonical
// energy-charts.info `bzn` query value.
var energyAllowedZones = map[string]string{
	"AT":              "AT",
	"BE":              "BE",
	"BG":              "BG",
	"CH":              "CH",
	"CZ":              "CZ",
	"DE-LU":           "DE-LU",
	"DK1":             "DK1",
	"DK2":             "DK2",
	"EE":              "EE",
	"ES":              "ES",
	"FI":              "FI",
	"FR":              "FR",
	"GB":              "GB",
	"GR":              "GR",
	"HR":              "HR",
	"HU":              "HU",
	"IT-CENTRE-NORTH": "IT-Centre-North",
	"IT-CENTRE-SOUTH": "IT-Centre-South",
	"IT-NORTH":        "IT-North",
	"IT-SARDINIA":     "IT-Sardinia",
	"IT-SICILY":       "IT-Sicily",
	"IT-SOUTH":        "IT-South",
	"LT":              "LT",
	"LV":              "LV",
	"NL":              "NL",
	"NO1":             "NO1",
	"NO2":             "NO2",
	"NO3":             "NO3",
	"NO4":             "NO4",
	"NO5":             "NO5",
	"PL":              "PL",
	"PT":              "PT",
	"RO":              "RO",
	"RS":              "RS",
	"SE1":             "SE1",
	"SE2":             "SE2",
	"SE3":             "SE3",
	"SE4":             "SE4",
	"SI":              "SI",
	"SK":              "SK",
}

type energySpotSlot struct {
	Start string  `json:"start"`
	Price float64 `json:"price"`
}

type energySpotWindow struct {
	Start    string  `json:"start"`
	End      string  `json:"end"`
	AvgPrice float64 `json:"avg_price"`
}

type energySpotData struct {
	Source         string            `json:"source"`
	Zone           string            `json:"zone,omitempty"`
	EntityID       string            `json:"entity_id,omitempty"`
	FriendlyName   string            `json:"friendly_name,omitempty"`
	State          string            `json:"state,omitempty"`
	Unit           string            `json:"unit"`
	Currency       string            `json:"currency"`
	CurrentPrice   *float64          `json:"current_price,omitempty"`
	TodayMin       *float64          `json:"today_min,omitempty"`
	TodayMax       *float64          `json:"today_max,omitempty"`
	CheapestWindow *energySpotWindow `json:"cheapest_window,omitempty"`
	Slots          []energySpotSlot  `json:"slots,omitempty"`
	WindowHours    int               `json:"window_hours"`
}

type energyTimedSlot struct {
	ts    time.Time
	price float64
}

func energyNormalizeZone(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "CZ", true
	}
	canonical, ok := energyAllowedZones[strings.ToUpper(trimmed)]
	return canonical, ok
}

// The current price is picked at fetch time, so a cached answer must not outlive its 15-minute slot.
func energyCacheTTL(ttl time.Duration, now time.Time) time.Duration {
	return min(ttl, now.Truncate(15*time.Minute).Add(15*time.Minute+time.Second).Sub(now))
}

func energyFloatPtr(v float64) *float64 {
	return &v
}

func (s *Service) evalEnergySpot(ctx context.Context, cfg *config.DeckConfig, secrets *config.Secrets, boardSlug, itemID string, w *config.WidgetConfig, force bool) CacheResult {
	if w == nil {
		return CacheResult{Error: "widget configuration is required"}
	}
	source := strings.ToLower(optStr(w.Options, "source", ""))
	if source == "" {
		source = strings.ToLower(strings.TrimSpace(w.Source))
	}
	if source == "" {
		source = "api"
	}
	if source != "api" && source != "ha" {
		return CacheResult{Error: fmt.Sprintf("unsupported energy-spot source %q (expected api or ha)", source)}
	}

	unit := strings.ToLower(optStr(w.Options, "unit", "kwh"))
	if unit != "kwh" && unit != "mwh" {
		return CacheResult{Error: fmt.Sprintf("unsupported energy-spot unit %q (expected kwh or mwh)", unit)}
	}
	currency := optStr(w.Options, "currency", "EUR")
	fxRate := optFloat(w.Options, "fx_rate", 1.0)
	if fxRate <= 0 {
		fxRate = 1.0
	}
	windowHours := optIntClamped(w.Options, "window_hours", 2, 1, 6)

	if source == "ha" {
		entityID := optStr(w.Options, "entity_id", "")
		if !energyEntityIDRe.MatchString(entityID) {
			return CacheResult{Error: "valid Home Assistant entity_id is required (e.g. sensor.spot_price)"}
		}
		ttl := parseDurationOr(w.Refresh, 5*time.Minute)
		cacheKey := fmt.Sprintf("widget:%s:%s:energy-spot:ha", boardSlug, itemID)
		return s.cache.GetOrFetch(ctx, cacheKey, ttl, force, func(ctx context.Context) (any, error) {
			return s.fetchEnergySpotHA(ctx, cfg, secrets, w, entityID, unit, currency, fxRate, windowHours)
		})
	}

	zone, ok := energyNormalizeZone(optStr(w.Options, "zone", "CZ"))
	if !ok {
		return CacheResult{Error: "unsupported bidding zone for energy-charts.info"}
	}
	ttl := energyCacheTTL(parseDurationOr(w.Refresh, 30*time.Minute), time.Now())
	cacheKey := fmt.Sprintf("widget:%s:%s:energy-spot:api", boardSlug, itemID)
	return s.cache.GetOrFetch(ctx, cacheKey, ttl, force, func(ctx context.Context) (any, error) {
		return s.fetchEnergySpotAPI(ctx, zone, unit, currency, fxRate, windowHours)
	})
}

func (s *Service) fetchEnergySpotAPI(ctx context.Context, zone, unit, currency string, fxRate float64, windowHours int) (any, error) {
	base := strings.TrimRight(strings.TrimSpace(energyChartsBaseURL), "/")
	targetURL := base + "/price?bzn=" + url.QueryEscape(zone)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Deck/1.0")

	body, _, status, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
	if err != nil {
		return nil, sanitizeProxyError(err)
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("energy-charts.info returned HTTP %d", status)
	}

	var parsed struct {
		UnixSeconds []int64    `json:"unix_seconds"`
		Price       []*float64 `json:"price"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("invalid energy-charts.info response: %w", err)
	}

	n := len(parsed.UnixSeconds)
	if len(parsed.Price) < n {
		n = len(parsed.Price)
	}
	divisor := 1000.0
	unitSuffix := "kWh"
	if unit == "mwh" {
		divisor = 1.0
		unitSuffix = "MWh"
	}

	slots := make([]energyTimedSlot, 0, n)
	for i := 0; i < n; i++ {
		if parsed.Price[i] == nil {
			continue
		}
		raw := *parsed.Price[i]
		if math.IsNaN(raw) || math.IsInf(raw, 0) {
			continue
		}
		converted := (raw / divisor) * fxRate
		slots = append(slots, energyTimedSlot{
			ts:    time.Unix(parsed.UnixSeconds[i], 0).UTC(),
			price: converted,
		})
	}
	if len(slots) == 0 {
		return nil, errors.New("energy-charts.info returned no valid price slots")
	}

	out := energyBuildSpotSummary(slots, nil, windowHours, energyNow())
	out.Source = "api"
	out.Zone = zone
	out.Currency = currency
	out.Unit = currency + "/" + unitSuffix
	return out, nil
}

func (s *Service) fetchEnergySpotHA(ctx context.Context, cfg *config.DeckConfig, secrets *config.Secrets, w *config.WidgetConfig, entityID, unit, currency string, fxRate float64, windowHours int) (any, error) {
	baseURL, tok, cli, err := resolveHARequest(cfg, w, secrets)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/states/"+url.PathEscape(entityID), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")

	resp, err := cli.Do(req)
	if err != nil {
		return nil, sanitizeProxyError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, errors.New("Home Assistant rejected the access token (HTTP 401/403)")
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("entity %q not found in Home Assistant", entityID)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Home Assistant returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxUpstreamBodyBytes+1))
	if err != nil {
		return nil, sanitizeProxyError(err)
	}
	if int64(len(body)) > MaxUpstreamBodyBytes {
		return nil, fmt.Errorf("upstream response exceeded %d bytes", MaxUpstreamBodyBytes)
	}

	var payload struct {
		EntityID   string         `json:"entity_id"`
		State      string         `json:"state"`
		Attributes map[string]any `json:"attributes"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("invalid Home Assistant entity response: %w", err)
	}

	var currentPtr *float64
	if parsedPrice, err := strconv.ParseFloat(strings.TrimSpace(payload.State), 64); err == nil && !math.IsNaN(parsedPrice) && !math.IsInf(parsedPrice, 0) {
		currentPtr = energyFloatPtr(parsedPrice * fxRate)
	}

	now := energyNow()
	haSlots := energyExtractHASlots(payload.Attributes, fxRate, now)

	unitLabel := ""
	if payload.Attributes != nil {
		if u, ok := payload.Attributes["unit_of_measurement"].(string); ok {
			unitLabel = strings.TrimSpace(u)
		}
	}
	if unitLabel == "" {
		if unit == "mwh" {
			unitLabel = currency + "/MWh"
		} else {
			unitLabel = currency + "/kWh"
		}
	}

	friendlyName := ""
	if payload.Attributes != nil {
		if fn, ok := payload.Attributes["friendly_name"].(string); ok {
			friendlyName = strings.TrimSpace(fn)
		}
	}

	out := energyBuildSpotSummary(haSlots, currentPtr, windowHours, now)
	out.Source = "ha"
	out.EntityID = entityID
	if payload.EntityID != "" {
		out.EntityID = payload.EntityID
	}
	out.FriendlyName = friendlyName
	out.State = payload.State
	out.Currency = currency
	out.Unit = unitLabel
	return out, nil
}

func energyBuildSpotSummary(rawSlots []energyTimedSlot, currentOverride *float64, windowHours int, now time.Time) energySpotData {
	out := energySpotData{
		WindowHours: windowHours,
	}
	if len(rawSlots) == 0 {
		out.CurrentPrice = currentOverride
		return out
	}

	slots := make([]energyTimedSlot, len(rawSlots))
	copy(slots, rawSlots)
	sort.Slice(slots, func(i, j int) bool {
		return slots[i].ts.Before(slots[j].ts)
	})

	// Deduplicate identical timestamps, keeping the latest occurrence.
	dedup := slots[:0]
	for _, sl := range slots {
		if len(dedup) > 0 && dedup[len(dedup)-1].ts.Equal(sl.ts) {
			dedup[len(dedup)-1] = sl
			continue
		}
		dedup = append(dedup, sl)
	}
	slots = dedup

	step := energyInferSlotStep(slots)

	if currentOverride != nil {
		out.CurrentPrice = currentOverride
	} else {
		var cur *float64
		for i := range slots {
			end := slots[i].ts.Add(step)
			if !slots[i].ts.After(now) && now.Before(end) {
				cur = energyFloatPtr(slots[i].price)
				break
			}
		}
		if cur == nil {
			for i := len(slots) - 1; i >= 0; i-- {
				if !slots[i].ts.After(now) {
					cur = energyFloatPtr(slots[i].price)
					break
				}
			}
		}
		if cur == nil {
			cur = energyFloatPtr(slots[0].price)
		}
		out.CurrentPrice = cur
	}

	todaySlots := energySelectTodaySlots(slots, now)
	if len(todaySlots) > 0 {
		// Initialize strictly from the first non-nil today price (never 0.0) so
		// negative-only or positive-only days compute accurate min/max.
		minV := todaySlots[0].price
		maxV := todaySlots[0].price
		outSlots := make([]energySpotSlot, 0, len(todaySlots))
		for i, sl := range todaySlots {
			if i > 0 {
				if sl.price < minV {
					minV = sl.price
				}
				if sl.price > maxV {
					maxV = sl.price
				}
			}
			outSlots = append(outSlots, energySpotSlot{
				Start: sl.ts.UTC().Format(time.RFC3339),
				Price: sl.price,
			})
		}
		out.TodayMin = energyFloatPtr(minV)
		out.TodayMax = energyFloatPtr(maxV)
		out.Slots = outSlots
	}

	out.CheapestWindow = energyFindCheapestWindow(slots, step, windowHours, now)
	return out
}

func energyInferSlotStep(slots []energyTimedSlot) time.Duration {
	if len(slots) < 2 {
		return time.Hour
	}
	var minStep time.Duration
	for i := 1; i < len(slots); i++ {
		d := slots[i].ts.Sub(slots[i-1].ts)
		if d >= 5*time.Minute && d <= 2*time.Hour {
			if minStep == 0 || d < minStep {
				minStep = d
			}
		}
	}
	if minStep == 0 {
		return time.Hour
	}
	return minStep
}

func energySelectTodaySlots(slots []energyTimedSlot, now time.Time) []energyTimedSlot {
	if len(slots) == 0 {
		return nil
	}
	nowLocal := now
	nowUTC := now.UTC()
	var localDay, utcDay []energyTimedSlot
	for _, sl := range slots {
		lt := sl.ts.In(nowLocal.Location())
		if lt.Year() == nowLocal.Year() && lt.Month() == nowLocal.Month() && lt.Day() == nowLocal.Day() {
			localDay = append(localDay, sl)
		}
		ut := sl.ts.UTC()
		if ut.Year() == nowUTC.Year() && ut.Month() == nowUTC.Month() && ut.Day() == nowUTC.Day() {
			utcDay = append(utcDay, sl)
		}
	}
	if len(localDay) > 0 && len(utcDay) > len(localDay) && slots[0].ts.UTC().Hour() == 0 {
		return utcDay
	}
	if len(localDay) > 0 {
		return localDay
	}
	if len(utcDay) > 0 {
		return utcDay
	}
	// Static/historical dataset fallback: return slots from the first slot's UTC day.
	ref := slots[0].ts.UTC()
	var fallback []energyTimedSlot
	for _, sl := range slots {
		ut := sl.ts.UTC()
		if ut.Year() == ref.Year() && ut.Month() == ref.Month() && ut.Day() == ref.Day() {
			fallback = append(fallback, sl)
		}
	}
	return fallback
}

func energyFindCheapestWindow(slots []energyTimedSlot, step time.Duration, windowHours int, now time.Time) *energySpotWindow {
	if len(slots) == 0 || step <= 0 || windowHours <= 0 {
		return nil
	}
	needed := int((time.Duration(windowHours) * time.Hour) / step)
	if needed < 1 {
		needed = 1
	}

	upcoming := make([]energyTimedSlot, 0, len(slots))
	for _, sl := range slots {
		if sl.ts.Add(step).After(now) {
			upcoming = append(upcoming, sl)
		}
	}
	if len(upcoming) < needed {
		return nil
	}

	var bestStart, bestEnd time.Time
	var bestAvg float64
	found := false

	for i := 0; i+needed <= len(upcoming); i++ {
		sum := upcoming[i].price
		consecutive := true
		for j := 1; j < needed; j++ {
			if upcoming[i+j].ts.Sub(upcoming[i+j-1].ts) != step {
				consecutive = false
				break
			}
			sum += upcoming[i+j].price
		}
		if !consecutive {
			continue
		}
		avg := sum / float64(needed)
		if !found || avg < bestAvg {
			found = true
			bestAvg = avg
			bestStart = upcoming[i].ts
			bestEnd = upcoming[i+needed-1].ts.Add(step)
		}
	}
	if !found {
		return nil
	}
	return &energySpotWindow{
		Start:    bestStart.UTC().Format(time.RFC3339),
		End:      bestEnd.UTC().Format(time.RFC3339),
		AvgPrice: bestAvg,
	}
}

func energyExtractHASlots(attrs map[string]any, fxRate float64, now time.Time) []energyTimedSlot {
	if len(attrs) == 0 {
		return nil
	}

	var out []energyTimedSlot
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())

	if todayArr, ok := attrs["today"].([]any); ok && len(todayArr) > 0 {
		out = append(out, energyParseHourlyArray(todayArr, dayStart, fxRate)...)
		if valid, _ := attrs["tomorrow_valid"].(bool); valid {
			if tomorrowArr, ok := attrs["tomorrow"].([]any); ok && len(tomorrowArr) > 0 {
				out = append(out, energyParseHourlyArray(tomorrowArr, dayStart.AddDate(0, 0, 1), fxRate)...)
			}
		}
		if len(out) > 0 {
			return out
		}
	}

	for _, key := range []string{"raw_today", "raw_tomorrow", "prices", "data"} {
		raw, exists := attrs[key]
		if !exists || raw == nil {
			continue
		}
		switch v := raw.(type) {
		case []any:
			parsed := energyParseSlotObjects(v, dayStart, fxRate)
			out = append(out, parsed...)
		case map[string]any:
			parsed := energyParseSlotMap(v, dayStart, fxRate)
			out = append(out, parsed...)
		}
	}

	return out
}

func energyParseHourlyArray(arr []any, dayStart time.Time, fxRate float64) []energyTimedSlot {
	step := time.Hour
	switch len(arr) {
	case 96:
		step = 15 * time.Minute
	case 48:
		step = 30 * time.Minute
	}
	out := make([]energyTimedSlot, 0, len(arr))
	for i, item := range arr {
		p, ok := energyAsFloat(item)
		if !ok {
			continue
		}
		out = append(out, energyTimedSlot{
			ts:    dayStart.Add(time.Duration(i) * step).UTC(),
			price: p * fxRate,
		})
	}
	return out
}

func energyParseSlotObjects(arr []any, dayStart time.Time, fxRate float64) []energyTimedSlot {
	var out []energyTimedSlot
	for i, item := range arr {
		if num, ok := energyAsFloat(item); ok {
			out = append(out, energyTimedSlot{
				ts:    dayStart.Add(time.Duration(i) * time.Hour).UTC(),
				price: num * fxRate,
			})
			continue
		}
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		var price float64
		hasPrice := false
		for _, pk := range []string{"value", "price", "total", "price_eur"} {
			if pv, ok := energyAsFloat(obj[pk]); ok {
				price = pv
				hasPrice = true
				break
			}
		}
		if !hasPrice {
			continue
		}
		var ts time.Time
		hasTS := false
		for _, tk := range []string{"start", "start_time", "startsAt", "starts_at", "time", "datetime", "timestamp"} {
			if parsed, ok := energyParseTimestamp(obj[tk], dayStart); ok {
				ts = parsed
				hasTS = true
				break
			}
		}
		if !hasTS {
			continue
		}
		out = append(out, energyTimedSlot{
			ts:    ts.UTC(),
			price: price * fxRate,
		})
	}
	return out
}

func energyParseSlotMap(m map[string]any, dayStart time.Time, fxRate float64) []energyTimedSlot {
	out := make([]energyTimedSlot, 0, len(m))
	for k, v := range m {
		price, ok := energyAsFloat(v)
		if !ok {
			continue
		}
		ts, ok := energyParseTimestamp(k, dayStart)
		if !ok {
			if hourIdx, err := strconv.Atoi(strings.TrimSpace(k)); err == nil && hourIdx >= 0 && hourIdx < 48 {
				ts = dayStart.Add(time.Duration(hourIdx) * time.Hour)
				ok = true
			}
		}
		if !ok {
			continue
		}
		out = append(out, energyTimedSlot{
			ts:    ts.UTC(),
			price: price * fxRate,
		})
	}
	return out
}

func energyAsFloat(v any) (float64, bool) {
	if v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return 0, false
		}
		return n, true
	case float32:
		f := float64(n)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case string:
		p, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		if err != nil || math.IsNaN(p) || math.IsInf(p, 0) {
			return 0, false
		}
		return p, true
	default:
		return 0, false
	}
}

func energyParseTimestamp(v any, dayStart time.Time) (time.Time, bool) {
	if v == nil {
		return time.Time{}, false
	}
	switch t := v.(type) {
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) || t <= 0 {
			return time.Time{}, false
		}
		return time.Unix(int64(t), 0).UTC(), true
	case int64:
		if t <= 0 {
			return time.Time{}, false
		}
		return time.Unix(t, 0).UTC(), true
	case int:
		if t <= 0 {
			return time.Time{}, false
		}
		return time.Unix(int64(t), 0).UTC(), true
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return time.Time{}, false
		}
		for _, layout := range []string{
			time.RFC3339Nano,
			time.RFC3339,
			"2006-01-02T15:04:05",
			"2006-01-02 15:04:05",
		} {
			if parsed, err := time.ParseInLocation(layout, s, dayStart.Location()); err == nil {
				return parsed.UTC(), true
			}
		}
		return time.Time{}, false
	default:
		return time.Time{}, false
	}
}
