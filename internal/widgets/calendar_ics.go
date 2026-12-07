package widgets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"deck/internal/config"
)

const (
	calICSMaxFeeds           = 4
	calICSDefaultDays        = 14
	calICSMinDays            = 1
	calICSMaxDays            = 60
	calICSDefaultMaxItems    = 5
	calICSMaxItemsCap        = 100
	calICSMaxRRuleExpansions = 500
	calICSMaxRRuleSteps      = 5000
	calICSExpandBudget       = time.Second
	calICSMaxETagCache       = 256
)

type calICSFeedSpec struct {
	ID    string
	Name  string
	URL   string
	Color string
}

type calICSFeedSummary struct {
	ID         string `json:"id,omitempty"`
	Name       string `json:"name"`
	Color      string `json:"color,omitempty"`
	OK         bool   `json:"ok"`
	EventCount int    `json:"event_count"`
}

type calICSFeedError struct {
	Name  string `json:"name"`
	Error string `json:"error"`
}

type calICSEventOut struct {
	Title    string `json:"title"`
	Start    string `json:"start"`
	End      string `json:"end"`
	AllDay   bool   `json:"all_day"`
	FeedName string `json:"feed_name"`
	Color    string `json:"color,omitempty"`
}

type calICSExpandedEvent struct {
	out      calICSEventOut
	dateKey  string
	startUTC time.Time
}

type calICSTimezone struct {
	standardOffset int
	daylightOffset int
	hasStandard    bool
	hasDaylight    bool
	dstStartMonth  time.Month
	dstEndMonth    time.Month
}

type calICSByDayRule struct {
	ordinal int
	weekday time.Weekday
}

type calICSRRule struct {
	freq     string
	interval int
	count    int
	hasUntil bool
	until    time.Time
	untilDay bool
	byDay    []calICSByDayRule
	byMonth  []time.Month
	wkst     time.Weekday
}

type calICSVEvent struct {
	uid             string
	summary         string
	status          string
	dtStart         time.Time
	dtStartAllDay   bool
	hasDTStart      bool
	dtEnd           time.Time
	dtEndAllDay     bool
	hasDTEnd        bool
	duration        time.Duration
	hasDuration     bool
	rruleRaw        string
	exdates         []calICSDateVal
	recurrenceID    time.Time
	recurrenceAllDy bool
	hasRecurrenceID bool
}

type calICSDateVal struct {
	t      time.Time
	allDay bool
}

type calICSParsedDoc struct {
	events []calICSVEvent
}

type calICSETagEntry struct {
	etag         string
	lastModified string
	doc          calICSParsedDoc
	touchedAt    int64
}

var (
	calICSCacheMu  sync.Mutex
	calICSETags    = map[string]calICSETagEntry{}
	calICSCacheSeq int64
	calICSURLRe    = regexp.MustCompile(`(?i)\bhttps?://[^\s"'<>]+`)
)

func (s *Service) fetchCalendarAgenda(ctx context.Context, w *config.WidgetConfig, secrets *config.Secrets) (any, error) {
	return s.calICSFetchAgendaAt(ctx, w, secrets, time.Now().UTC())
}

func (s *Service) calICSFetchAgendaAt(ctx context.Context, w *config.WidgetConfig, secrets *config.Secrets, now time.Time) (any, error) {
	nowUTC := now.UTC()
	if w == nil {
		return map[string]any{
			"today":       nowUTC.Format("2006-01-02"),
			"note":        "Calendar",
			"days":        calICSDefaultDays,
			"events":      []calICSEventOut{},
			"feeds":       []calICSFeedSummary{},
			"feed_errors": []calICSFeedError{},
		}, nil
	}

	note := optStr(w.Options, "label", "Calendar")
	days := optIntClamped(w.Options, "days", calICSDefaultDays, calICSMinDays, calICSMaxDays)
	maxItems := optIntClamped(w.Options, "max_items", calICSDefaultMaxItems, 0, calICSMaxItemsCap)

	feeds, err := calICSExtractFeeds(w)
	if err != nil {
		return nil, err
	}
	if len(feeds) == 0 {
		return map[string]any{
			"today":       nowUTC.Format("2006-01-02"),
			"note":        note,
			"days":        days,
			"events":      []calICSEventOut{},
			"feeds":       []calICSFeedSummary{},
			"feed_errors": []calICSFeedError{},
		}, nil
	}

	authHeader, extraHeaders, err := calICSResolveAuth(w, secrets)
	if err != nil {
		return nil, err
	}

	todayStart := time.Date(nowUTC.Year(), nowUTC.Month(), nowUTC.Day(), 0, 0, 0, 0, time.UTC)
	windowEnd := todayStart.AddDate(0, 0, days)

	type feedResult struct {
		summary calICSFeedSummary
		events  []calICSExpandedEvent
		errMsg  string
	}

	// The tile has one sign-in: only the first feed's server gets it, never another feed's host.
	credOrigin := calICSOrigin(feeds[0].URL, secrets)

	results := make([]feedResult, len(feeds))
	var wg sync.WaitGroup
	for idx, feed := range feeds {
		wg.Add(1)
		go func(i int, f calICSFeedSpec) {
			defer wg.Done()
			feedAuth, feedHeaders := authHeader, extraHeaders
			if calICSOrigin(f.URL, secrets) != credOrigin {
				feedAuth, feedHeaders = "", nil
			}
			doc, fetchErr := s.calICSFetchAndParseFeed(ctx, f.URL, feedAuth, feedHeaders, secrets)
			if fetchErr != nil {
				results[i] = feedResult{
					summary: calICSFeedSummary{
						ID:    f.ID,
						Name:  f.Name,
						Color: f.Color,
						OK:    false,
					},
					errMsg: calICSSanitizeError(fetchErr).Error(),
				}
				return
			}
			expanded := calICSExpandDoc(doc, f.Name, f.Color, nowUTC, todayStart, windowEnd)
			results[i] = feedResult{
				summary: calICSFeedSummary{
					ID:         f.ID,
					Name:       f.Name,
					Color:      f.Color,
					OK:         true,
					EventCount: len(expanded),
				},
				events: expanded,
			}
		}(idx, feed)
	}
	wg.Wait()

	summaries := make([]calICSFeedSummary, 0, len(results))
	feedErrors := make([]calICSFeedError, 0)
	merged := make([]calICSExpandedEvent, 0)
	okCount := 0
	for _, r := range results {
		summaries = append(summaries, r.summary)
		if r.summary.OK {
			okCount++
			merged = append(merged, r.events...)
		} else {
			feedErrors = append(feedErrors, calICSFeedError{
				Name:  r.summary.Name,
				Error: r.errMsg,
			})
		}
	}

	if okCount == 0 {
		if len(feedErrors) == 1 {
			return nil, errors.New(feedErrors[0].Error)
		}
		return nil, errors.New("all calendar feeds failed to load")
	}

	sort.Slice(merged, func(i, j int) bool {
		a, b := merged[i], merged[j]
		if a.dateKey != b.dateKey {
			return a.dateKey < b.dateKey
		}
		if a.out.AllDay != b.out.AllDay {
			return a.out.AllDay
		}
		if !a.startUTC.Equal(b.startUTC) {
			return a.startUTC.Before(b.startUTC)
		}
		if a.out.Title != b.out.Title {
			return a.out.Title < b.out.Title
		}
		return a.out.FeedName < b.out.FeedName
	})

	if maxItems < len(merged) {
		merged = merged[:maxItems]
	}
	outEvents := make([]calICSEventOut, 0, len(merged))
	for _, item := range merged {
		outEvents = append(outEvents, item.out)
	}

	return map[string]any{
		"today":       nowUTC.Format("2006-01-02"),
		"note":        note,
		"days":        days,
		"events":      outEvents,
		"feeds":       summaries,
		"feed_errors": feedErrors,
	}, nil
}

func calICSOrigin(rawURL string, secrets *config.Secrets) string {
	resolved, _ := config.InterpolateString(rawURL, secrets, nil)
	u, err := url.Parse(strings.TrimSpace(resolved))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

func calICSExtractFeeds(w *config.WidgetConfig) ([]calICSFeedSpec, error) {
	if w == nil {
		return nil, nil
	}
	if w.Options != nil {
		if rawFeeds, exists := w.Options["feeds"]; exists && rawFeeds != nil {
			maps, ok := calICSExtractFeedMaps(rawFeeds)
			if !ok {
				return nil, errors.New("invalid calendar feeds configuration")
			}
			if len(maps) > calICSMaxFeeds {
				return nil, fmt.Errorf("calendar supports at most %d feeds", calICSMaxFeeds)
			}
			if len(maps) > 0 {
				out := make([]calICSFeedSpec, 0, len(maps))
				for i, m := range maps {
					name := strings.TrimSpace(calICSOptMapStr(m, "name"))
					if name == "" {
						name = fmt.Sprintf("Calendar %d", i+1)
					}
					out = append(out, calICSFeedSpec{
						ID:    strings.TrimSpace(calICSOptMapStr(m, "id")),
						Name:  name,
						URL:   strings.TrimSpace(calICSOptMapStr(m, "url")),
						Color: strings.TrimSpace(calICSOptMapStr(m, "color")),
					})
				}
				return out, nil
			}
		}
	}
	if strings.TrimSpace(w.URL) != "" {
		return []calICSFeedSpec{{
			Name:  optStr(w.Options, "label", "Calendar"),
			URL:   strings.TrimSpace(w.URL),
			Color: optStr(w.Options, "color", ""),
		}}, nil
	}
	return nil, nil
}

func calICSExtractFeedMaps(raw any) ([]map[string]any, bool) {
	switch s := raw.(type) {
	case []map[string]any:
		return s, true
	case []any:
		out := make([]map[string]any, 0, len(s))
		for _, el := range s {
			switch m := el.(type) {
			case map[string]any:
				out = append(out, m)
			case map[string]string:
				conv := make(map[string]any, len(m))
				for k, v := range m {
					conv[k] = v
				}
				out = append(out, conv)
			default:
				return nil, false
			}
		}
		return out, true
	default:
		return nil, false
	}
}

func calICSOptMapStr(m map[string]any, k string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

func calICSResolveAuth(w *config.WidgetConfig, secrets *config.Secrets) (string, map[string]string, error) {
	tok, m1 := config.InterpolateString(w.Token, secrets, nil)
	apiKey, m2 := config.InterpolateString(w.APIKey, secrets, nil)
	user, m3 := config.InterpolateString(w.Username, secrets, nil)
	pass, m4 := config.InterpolateString(w.Password, secrets, nil)
	missing := append(append(m1, m2...), append(m3, m4...)...)
	if len(missing) > 0 {
		return "", nil, fmt.Errorf("missing secret/env: %s", strings.Join(missing, ", "))
	}

	tok = strings.TrimSpace(tok)
	if tok == "" {
		tok = strings.TrimSpace(apiKey)
	}
	var authHeader string
	if tok != "" {
		authHeader = "Bearer " + tok
	} else if user != "" || pass != "" {
		req := &http.Request{Header: http.Header{}}
		req.SetBasicAuth(user, pass)
		authHeader = req.Header.Get("Authorization")
	}

	var headers map[string]string
	if len(w.Headers) > 0 {
		headers = make(map[string]string, len(w.Headers))
		for hk, hv := range w.Headers {
			val, mh := config.InterpolateString(hv, secrets, nil)
			if len(mh) > 0 {
				return "", nil, fmt.Errorf("missing secret/env: %s", strings.Join(mh, ", "))
			}
			headers[hk] = val
		}
	}
	return authHeader, headers, nil
}

func (s *Service) calICSFetchAndParseFeed(ctx context.Context, rawURL, authHeader string, extraHeaders map[string]string, secrets *config.Secrets) (calICSParsedDoc, error) {
	if strings.TrimSpace(rawURL) == "" {
		return calICSParsedDoc{}, errors.New("calendar feed url is required")
	}
	resolvedURL, missing := config.InterpolateString(rawURL, secrets, nil)
	if len(missing) > 0 {
		return calICSParsedDoc{}, fmt.Errorf("missing secret/env: %s", strings.Join(missing, ", "))
	}
	u, err := url.Parse(strings.TrimSpace(resolvedURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.TrimSpace(u.Host) == "" {
		return calICSParsedDoc{}, errors.New("invalid calendar feed url")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return calICSParsedDoc{}, errors.New("invalid calendar feed url")
	}
	req.Header.Set("User-Agent", "Deck/1.0")
	req.Header.Set("Accept", "text/calendar, text/plain;q=0.9, */*;q=0.8")
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	for hk, hv := range extraHeaders {
		req.Header.Set(hk, hv)
	}

	cacheKey := calICSETagKey(u.String(), authHeader)
	calICSCacheMu.Lock()
	prev, hasPrev := calICSETags[cacheKey]
	calICSCacheMu.Unlock()
	if hasPrev {
		if prev.etag != "" {
			req.Header.Set("If-None-Match", prev.etag)
		}
		if prev.lastModified != "" {
			req.Header.Set("If-Modified-Since", prev.lastModified)
		}
	}

	body, hdr, status, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
	if err != nil {
		return calICSParsedDoc{}, calICSSanitizeError(err)
	}
	if status == http.StatusNotModified {
		if !hasPrev {
			return calICSParsedDoc{}, errors.New("calendar feed returned 304 without cached data")
		}
		calICSCacheMu.Lock()
		calICSCacheSeq++
		prev.touchedAt = calICSCacheSeq
		calICSETags[cacheKey] = prev
		calICSCacheMu.Unlock()
		return prev.doc, nil
	}
	if status < 200 || status >= 300 {
		return calICSParsedDoc{}, fmt.Errorf("calendar feed HTTP %d", status)
	}

	doc, parseErr := calICSParse(body)
	if parseErr != nil {
		return calICSParsedDoc{}, parseErr
	}

	calICSCacheMu.Lock()
	calICSCacheSeq++
	if len(calICSETags) >= calICSMaxETagCache {
		var oldestKey string
		var oldestSeq int64
		for k, entry := range calICSETags {
			if oldestKey == "" || entry.touchedAt < oldestSeq {
				oldestKey = k
				oldestSeq = entry.touchedAt
			}
		}
		if oldestKey != "" {
			delete(calICSETags, oldestKey)
		}
	}
	calICSETags[cacheKey] = calICSETagEntry{
		etag:         hdr.Get("ETag"),
		lastModified: hdr.Get("Last-Modified"),
		doc:          doc,
		touchedAt:    calICSCacheSeq,
	}
	calICSCacheMu.Unlock()

	return doc, nil
}

func calICSETagKey(rawURL, authHeader string) string {
	sum := sha256.Sum256([]byte(rawURL + "\x00" + authHeader))
	return hex.EncodeToString(sum[:])
}

func calICSSanitizeError(err error) error {
	if err == nil {
		return nil
	}
	sanitized := sanitizeProxyError(err)
	msg := calICSURLRe.ReplaceAllString(sanitized.Error(), "<upstream>")
	return errors.New(msg)
}

func calICSUnfoldLines(raw []byte) []string {
	s := strings.ReplaceAll(string(raw), "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	rawLines := strings.Split(s, "\n")
	unfolded := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if len(line) > 0 && (line[0] == ' ' || line[0] == '\t') {
			if len(unfolded) > 0 {
				unfolded[len(unfolded)-1] += line[1:]
			}
			continue
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		unfolded = append(unfolded, line)
	}
	return unfolded
}

func calICSParseContentLine(line string) (name string, params map[string]string, value string, ok bool) {
	inQuotes := false
	colonIdx := -1
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if ch == '"' {
			inQuotes = !inQuotes
		} else if ch == ':' && !inQuotes {
			colonIdx = i
			break
		}
	}
	if colonIdx <= 0 {
		return "", nil, "", false
	}
	left := line[:colonIdx]
	value = line[colonIdx+1:]

	parts := calICSSplitUnquoted(left, ';')
	name = strings.ToUpper(strings.TrimSpace(parts[0]))
	if name == "" {
		return "", nil, "", false
	}
	if len(parts) > 1 {
		params = make(map[string]string, len(parts)-1)
		for _, p := range parts[1:] {
			eq := strings.IndexByte(p, '=')
			if eq <= 0 {
				continue
			}
			pk := strings.ToUpper(strings.TrimSpace(p[:eq]))
			pv := strings.TrimSpace(p[eq+1:])
			if len(pv) >= 2 && pv[0] == '"' && pv[len(pv)-1] == '"' {
				pv = pv[1 : len(pv)-1]
			}
			params[pk] = pv
		}
	}
	return name, params, value, true
}

func calICSSplitUnquoted(s string, sep byte) []string {
	var out []string
	inQuotes := false
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '"' {
			inQuotes = !inQuotes
		} else if s[i] == sep && !inQuotes {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	out = append(out, s[start:])
	return out
}

func calICSParse(raw []byte) (calICSParsedDoc, error) {
	lines := calICSUnfoldLines(raw)
	if len(lines) == 0 {
		return calICSParsedDoc{}, errors.New("invalid ICS calendar: empty response")
	}

	type rawProp struct {
		name   string
		params map[string]string
		value  string
	}
	type rawVEvent struct {
		props []rawProp
	}
	type rawVTimezone struct {
		tzid           string
		standardOffset int
		hasStandard    bool
		daylightOffset int
		hasDaylight    bool
		dstStartMonth  time.Month
		dstEndMonth    time.Month
	}

	hasVCalendar := false
	var stack []string
	var rawEvents []rawVEvent
	var curEvent *rawVEvent
	vtzMap := map[string]*rawVTimezone{}
	var curTZ *rawVTimezone
	var curSubTZ string

	for _, line := range lines {
		name, params, val, ok := calICSParseContentLine(line)
		if !ok {
			continue
		}
		if name == "BEGIN" {
			comp := strings.ToUpper(strings.TrimSpace(val))
			stack = append(stack, comp)
			if comp == "VCALENDAR" {
				hasVCalendar = true
			} else if comp == "VEVENT" && len(stack) >= 2 && stack[len(stack)-2] == "VCALENDAR" {
				curEvent = &rawVEvent{}
			} else if comp == "VTIMEZONE" && len(stack) >= 2 && stack[len(stack)-2] == "VCALENDAR" {
				curTZ = &rawVTimezone{}
				curSubTZ = ""
			} else if (comp == "STANDARD" || comp == "DAYLIGHT") && curTZ != nil {
				curSubTZ = comp
			}
			continue
		}
		if name == "END" {
			comp := strings.ToUpper(strings.TrimSpace(val))
			if comp == "VEVENT" && curEvent != nil && len(stack) > 0 && stack[len(stack)-1] == "VEVENT" {
				rawEvents = append(rawEvents, *curEvent)
				curEvent = nil
			} else if comp == "VTIMEZONE" && curTZ != nil && len(stack) > 0 && stack[len(stack)-1] == "VTIMEZONE" {
				if curTZ.tzid != "" {
					vtzMap[curTZ.tzid] = curTZ
				}
				curTZ = nil
				curSubTZ = ""
			} else if (comp == "STANDARD" || comp == "DAYLIGHT") && curSubTZ == comp {
				curSubTZ = ""
			}
			if len(stack) > 0 && stack[len(stack)-1] == comp {
				stack = stack[:len(stack)-1]
			}
			continue
		}

		if len(stack) == 0 {
			continue
		}
		top := stack[len(stack)-1]
		if top == "VEVENT" && curEvent != nil {
			curEvent.props = append(curEvent.props, rawProp{name: name, params: params, value: val})
		} else if curTZ != nil {
			if top == "VTIMEZONE" && name == "TZID" {
				curTZ.tzid = strings.TrimSpace(val)
			} else if (curSubTZ == "STANDARD" || curSubTZ == "DAYLIGHT") && name == "TZOFFSETTO" {
				if off, okOff := calICSParseTZOffset(val); okOff {
					if curSubTZ == "STANDARD" {
						curTZ.standardOffset = off
						curTZ.hasStandard = true
					} else {
						curTZ.daylightOffset = off
						curTZ.hasDaylight = true
					}
				}
			} else if (curSubTZ == "STANDARD" || curSubTZ == "DAYLIGHT") && name == "RRULE" {
				if rule, okRule := calICSParseRRule(val); okRule && len(rule.byMonth) > 0 {
					if curSubTZ == "DAYLIGHT" {
						curTZ.dstStartMonth = rule.byMonth[0]
					} else {
						curTZ.dstEndMonth = rule.byMonth[0]
					}
				}
			}
		}
	}

	if !hasVCalendar {
		return calICSParsedDoc{}, errors.New("invalid ICS calendar: missing VCALENDAR")
	}

	tzTable := make(map[string]calICSTimezone, len(vtzMap))
	for id, rtz := range vtzMap {
		tzTable[id] = calICSTimezone{
			standardOffset: rtz.standardOffset,
			daylightOffset: rtz.daylightOffset,
			hasStandard:    rtz.hasStandard,
			hasDaylight:    rtz.hasDaylight,
			dstStartMonth:  rtz.dstStartMonth,
			dstEndMonth:    rtz.dstEndMonth,
		}
	}

	events := make([]calICSVEvent, 0, len(rawEvents))
	for _, re := range rawEvents {
		var ev calICSVEvent
		for _, p := range re.props {
			switch p.name {
			case "UID":
				ev.uid = strings.TrimSpace(p.value)
			case "SUMMARY":
				ev.summary = calICSSanitizeText(p.value)
			case "STATUS":
				ev.status = strings.ToUpper(strings.TrimSpace(p.value))
			case "DTSTART":
				if dv, okDT := calICSParseDateValue(p.value, p.params, tzTable); okDT {
					ev.dtStart = dv.t
					ev.dtStartAllDay = dv.allDay
					ev.hasDTStart = true
				}
			case "DTEND":
				if dv, okDT := calICSParseDateValue(p.value, p.params, tzTable); okDT {
					ev.dtEnd = dv.t
					ev.dtEndAllDay = dv.allDay
					ev.hasDTEnd = true
				}
			case "DURATION":
				if d, okDur := calICSParseDuration(p.value); okDur {
					ev.duration = d
					ev.hasDuration = true
				}
			case "RRULE":
				ev.rruleRaw = strings.TrimSpace(p.value)
			case "EXDATE":
				for _, item := range strings.Split(p.value, ",") {
					if dv, okDT := calICSParseDateValue(strings.TrimSpace(item), p.params, tzTable); okDT {
						ev.exdates = append(ev.exdates, dv)
					}
				}
			case "RECURRENCE-ID":
				if dv, okDT := calICSParseDateValue(p.value, p.params, tzTable); okDT {
					ev.recurrenceID = dv.t
					ev.recurrenceAllDy = dv.allDay
					ev.hasRecurrenceID = true
				}
			}
		}
		if !ev.hasDTStart {
			continue
		}
		if ev.summary == "" {
			ev.summary = "(No title)"
		}
		events = append(events, ev)
	}

	return calICSParsedDoc{events: events}, nil
}

func calICSSanitizeText(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' && i+1 < len(raw) {
			next := raw[i+1]
			switch next {
			case '\\', ',', ';':
				b.WriteByte(next)
				i++
				continue
			case 'n', 'N':
				b.WriteByte(' ')
				i++
				continue
			}
		}
		b.WriteByte(raw[i])
	}
	unescaped := b.String()
	var clean strings.Builder
	clean.Grow(len(unescaped))
	prevSpace := false
	for _, r := range unescaped {
		if r == '\r' || r == '\n' || r == '\t' {
			if !prevSpace && clean.Len() > 0 {
				clean.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		if r == ' ' {
			if prevSpace || clean.Len() == 0 {
				continue
			}
			prevSpace = true
			clean.WriteRune(r)
			continue
		}
		prevSpace = false
		clean.WriteRune(r)
	}
	return strings.TrimSpace(clean.String())
}

func calICSParseTZOffset(raw string) (int, bool) {
	s := strings.TrimSpace(raw)
	if len(s) != 5 && len(s) != 7 {
		return 0, false
	}
	sign := 1
	switch s[0] {
	case '+':
		sign = 1
	case '-':
		sign = -1
	default:
		return 0, false
	}
	hh, errH := strconv.Atoi(s[1:3])
	mm, errM := strconv.Atoi(s[3:5])
	ss := 0
	var errS error
	if len(s) == 7 {
		ss, errS = strconv.Atoi(s[5:7])
	}
	if errH != nil || errM != nil || errS != nil {
		return 0, false
	}
	return sign * (hh*3600 + mm*60 + ss), true
}

func calICSResolveLocation(tzid string, vtz map[string]calICSTimezone, month time.Month) *time.Location {
	tzid = strings.TrimSpace(tzid)
	if tzid == "" {
		return time.UTC
	}
	upper := strings.ToUpper(tzid)
	if upper == "UTC" || upper == "GMT" || upper == "Z" || upper == "ETC/UTC" || upper == "ETC/GMT" {
		return time.UTC
	}
	if loc, err := time.LoadLocation(tzid); err == nil && loc != nil {
		return loc
	}
	if tz, ok := vtz[tzid]; ok {
		offset := 0
		if tz.hasDaylight && tz.hasStandard && tz.dstStartMonth > 0 && tz.dstEndMonth > 0 {
			inDST := false
			if tz.dstStartMonth < tz.dstEndMonth {
				inDST = month >= tz.dstStartMonth && month < tz.dstEndMonth
			} else {
				inDST = month >= tz.dstStartMonth || month < tz.dstEndMonth
			}
			if inDST {
				offset = tz.daylightOffset
			} else {
				offset = tz.standardOffset
			}
		} else if tz.hasStandard {
			offset = tz.standardOffset
		} else if tz.hasDaylight {
			offset = tz.daylightOffset
		}
		return time.FixedZone(tzid, offset)
	}
	return time.UTC
}

func calICSParseDateValue(raw string, params map[string]string, vtz map[string]calICSTimezone) (calICSDateVal, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return calICSDateVal{}, false
	}
	valType := ""
	tzid := ""
	if params != nil {
		valType = strings.ToUpper(strings.TrimSpace(params["VALUE"]))
		tzid = strings.TrimSpace(params["TZID"])
	}

	if valType == "DATE" || len(s) == 8 {
		if len(s) < 8 {
			return calICSDateVal{}, false
		}
		y, e1 := strconv.Atoi(s[0:4])
		m, e2 := strconv.Atoi(s[4:6])
		d, e3 := strconv.Atoi(s[6:8])
		if e1 != nil || e2 != nil || e3 != nil || m < 1 || m > 12 || d < 1 || d > 31 {
			return calICSDateVal{}, false
		}
		return calICSDateVal{
			t:      time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC),
			allDay: true,
		}, true
	}

	if len(s) < 15 || s[8] != 'T' {
		return calICSDateVal{}, false
	}
	y, e1 := strconv.Atoi(s[0:4])
	m, e2 := strconv.Atoi(s[4:6])
	d, e3 := strconv.Atoi(s[6:8])
	hh, e4 := strconv.Atoi(s[9:11])
	mm, e5 := strconv.Atoi(s[11:13])
	ss, e6 := strconv.Atoi(s[13:15])
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || e6 != nil {
		return calICSDateVal{}, false
	}
	if m < 1 || m > 12 || d < 1 || d > 31 || hh > 23 || mm > 59 || ss > 60 {
		return calICSDateVal{}, false
	}
	if ss == 60 {
		ss = 59
	}

	loc := time.UTC
	if len(s) >= 16 && (s[15] == 'Z' || s[15] == 'z') {
		loc = time.UTC
	} else if tzid != "" {
		loc = calICSResolveLocation(tzid, vtz, time.Month(m))
	}

	return calICSDateVal{
		t:      time.Date(y, time.Month(m), d, hh, mm, ss, 0, loc),
		allDay: false,
	}, true
}

func calICSParseDuration(raw string) (time.Duration, bool) {
	s := strings.TrimSpace(strings.ToUpper(raw))
	if s == "" || strings.HasPrefix(s, "-") {
		return 0, false
	}
	s = strings.TrimPrefix(s, "+")
	if !strings.HasPrefix(s, "P") {
		return 0, false
	}
	s = s[1:]
	if s == "" {
		return 0, false
	}
	var total time.Duration
	inTime := false
	numStart := -1
	parsedAny := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == 'T' {
			inTime = true
			numStart = -1
			continue
		}
		if ch >= '0' && ch <= '9' {
			if numStart == -1 {
				numStart = i
			}
			continue
		}
		if numStart == -1 {
			return 0, false
		}
		n, err := strconv.Atoi(s[numStart:i])
		if err != nil || n < 0 {
			return 0, false
		}
		numStart = -1
		parsedAny = true
		switch ch {
		case 'W':
			if inTime {
				return 0, false
			}
			total += time.Duration(n) * 7 * 24 * time.Hour
		case 'D':
			if inTime {
				return 0, false
			}
			total += time.Duration(n) * 24 * time.Hour
		case 'H':
			if !inTime {
				return 0, false
			}
			total += time.Duration(n) * time.Hour
		case 'M':
			if !inTime {
				return 0, false
			}
			total += time.Duration(n) * time.Minute
		case 'S':
			if !inTime {
				return 0, false
			}
			total += time.Duration(n) * time.Second
		default:
			return 0, false
		}
	}
	if !parsedAny || numStart != -1 {
		return 0, false
	}
	return total, true
}

func calICSParseRRule(raw string) (calICSRRule, bool) {
	r := calICSRRule{
		interval: 1,
		wkst:     time.Monday,
	}
	parts := strings.Split(strings.TrimSpace(raw), ";")
	for _, part := range parts {
		eq := strings.IndexByte(part, '=')
		if eq <= 0 {
			continue
		}
		k := strings.ToUpper(strings.TrimSpace(part[:eq]))
		v := strings.ToUpper(strings.TrimSpace(part[eq+1:]))
		switch k {
		case "FREQ":
			r.freq = v
		case "INTERVAL":
			if n, err := strconv.Atoi(v); err == nil && n >= 1 {
				r.interval = n
			}
		case "COUNT":
			if n, err := strconv.Atoi(v); err == nil && n >= 1 {
				r.count = n
			}
		case "UNTIL":
			if dv, ok := calICSParseDateValue(v, nil, nil); ok {
				r.hasUntil = true
				r.untilDay = dv.allDay
				if dv.allDay {
					r.until = time.Date(dv.t.Year(), dv.t.Month(), dv.t.Day(), 23, 59, 59, 0, time.UTC)
				} else {
					r.until = dv.t.UTC()
				}
			}
		case "BYDAY":
			for _, tok := range strings.Split(v, ",") {
				// A repeated day would be expanded again and again.
				if bd, ok := calICSParseByDayToken(tok); ok && !slices.Contains(r.byDay, bd) {
					r.byDay = append(r.byDay, bd)
				}
			}
		case "BYMONTH":
			for _, tok := range strings.Split(v, ",") {
				if m, err := strconv.Atoi(strings.TrimSpace(tok)); err == nil && m >= 1 && m <= 12 {
					r.byMonth = append(r.byMonth, time.Month(m))
				}
			}
		case "WKST":
			if wd, ok := calICSParseWeekday(v); ok {
				r.wkst = wd
			}
		}
	}
	switch r.freq {
	case "DAILY", "WEEKLY", "MONTHLY", "YEARLY":
		return r, true
	default:
		return calICSRRule{}, false
	}
}

func calICSParseWeekday(tok string) (time.Weekday, bool) {
	switch strings.ToUpper(strings.TrimSpace(tok)) {
	case "SU":
		return time.Sunday, true
	case "MO":
		return time.Monday, true
	case "TU":
		return time.Tuesday, true
	case "WE":
		return time.Wednesday, true
	case "TH":
		return time.Thursday, true
	case "FR":
		return time.Friday, true
	case "SA":
		return time.Saturday, true
	default:
		return time.Sunday, false
	}
}

func calICSParseByDayToken(tok string) (calICSByDayRule, bool) {
	tok = strings.ToUpper(strings.TrimSpace(tok))
	if len(tok) < 2 {
		return calICSByDayRule{}, false
	}
	wdStr := tok[len(tok)-2:]
	wd, ok := calICSParseWeekday(wdStr)
	if !ok {
		return calICSByDayRule{}, false
	}
	ordStr := tok[:len(tok)-2]
	if ordStr == "" {
		return calICSByDayRule{weekday: wd}, true
	}
	ord, err := strconv.Atoi(ordStr)
	if err != nil || ord == 0 || ord < -53 || ord > 53 {
		return calICSByDayRule{}, false
	}
	return calICSByDayRule{ordinal: ord, weekday: wd}, true
}

func calICSExpandDoc(doc calICSParsedDoc, feedName, color string, nowUTC, todayStart, windowEnd time.Time) []calICSExpandedEvent {
	overridesByUID := make(map[string][]calICSDateVal)
	for _, ev := range doc.events {
		if ev.hasRecurrenceID && ev.uid != "" {
			overridesByUID[ev.uid] = append(overridesByUID[ev.uid], calICSDateVal{
				t:      ev.recurrenceID,
				allDay: ev.recurrenceAllDy,
			})
		}
	}

	out := make([]calICSExpandedEvent, 0)
	// A hostile feed can pack thousands of costly rules; single events are always kept.
	deadline := time.Now().Add(calICSExpandBudget)
	for _, ev := range doc.events {
		if ev.status == "CANCELLED" || (ev.rruleRaw != "" && time.Now().After(deadline)) {
			continue
		}
		var exList []calICSDateVal
		exList = append(exList, ev.exdates...)
		if !ev.hasRecurrenceID && ev.uid != "" {
			exList = append(exList, overridesByUID[ev.uid]...)
		}
		occurrences := calICSExpandEventOccurrences(ev, exList, nowUTC, todayStart, windowEnd)
		for _, occ := range occurrences {
			out = append(out, calICSFormatOccurrence(ev.summary, feedName, color, occ.start, occ.end, occ.hasEnd, ev.dtStartAllDay))
		}
	}
	return out
}

type calICSOccurrence struct {
	start  time.Time
	end    time.Time
	hasEnd bool
}

func calICSExpandEventOccurrences(ev calICSVEvent, exList []calICSDateVal, nowUTC, todayStart, windowEnd time.Time) []calICSOccurrence {
	dur, hasEnd := calICSEventDuration(ev)
	if ev.dtStartAllDay && (!hasEnd || dur <= 0) {
		dur = 24 * time.Hour
		hasEnd = true
	}

	exDateSet := make(map[string]struct{}, len(exList))
	exUnixSet := make(map[int64]struct{}, len(exList))
	for _, ex := range exList {
		if ex.allDay || ev.dtStartAllDay {
			exDateSet[ex.t.UTC().Format("2006-01-02")] = struct{}{}
		}
		if !ex.allDay {
			exUnixSet[ex.t.UTC().Unix()] = struct{}{}
		}
	}
	isExcluded := func(start time.Time) bool {
		u := start.UTC()
		if _, ok := exDateSet[u.Format("2006-01-02")]; ok {
			return true
		}
		if !ev.dtStartAllDay {
			if _, ok := exUnixSet[u.Unix()]; ok {
				return true
			}
		}
		return false
	}

	inWindow := func(start time.Time) bool {
		startUTC := start.UTC()
		if ev.dtStartAllDay {
			endUTC := startUTC.Add(dur)
			return endUTC.After(todayStart) && startUTC.Before(windowEnd)
		}
		if hasEnd && dur > 0 {
			endUTC := startUTC.Add(dur)
			return endUTC.After(nowUTC) && startUTC.Before(windowEnd)
		}
		return !startUTC.Before(nowUTC) && startUTC.Before(windowEnd)
	}

	var starts []time.Time
	if ev.rruleRaw == "" {
		starts = []time.Time{ev.dtStart}
	} else {
		rule, ok := calICSParseRRule(ev.rruleRaw)
		if !ok {
			starts = []time.Time{ev.dtStart}
		} else {
			starts = calICSGenerateRRuleStarts(ev.dtStart, dur, rule, todayStart, windowEnd)
		}
	}

	out := make([]calICSOccurrence, 0, len(starts))
	for _, st := range starts {
		if isExcluded(st) {
			continue
		}
		if !inWindow(st) {
			continue
		}
		occ := calICSOccurrence{
			start:  st.UTC(),
			hasEnd: hasEnd,
		}
		if hasEnd {
			occ.end = st.UTC().Add(dur)
		}
		out = append(out, occ)
	}
	return out
}

func calICSEventDuration(ev calICSVEvent) (time.Duration, bool) {
	if ev.hasDTEnd {
		d := ev.dtEnd.UTC().Sub(ev.dtStart.UTC())
		if d < 0 {
			return 0, false
		}
		return d, true
	}
	if ev.hasDuration {
		return ev.duration, true
	}
	return 0, false
}

func calICSGenerateRRuleStarts(dtStart time.Time, dur time.Duration, rule calICSRRule, windowStart, windowEnd time.Time) []time.Time {
	loc := dtStart.Location()
	hour, min, sec := dtStart.Hour(), dtStart.Minute(), dtStart.Second()
	effectiveWindowStart := windowStart.Add(-dur)
	expansions := 0
	results := make([]time.Time, 0)
	// Occurrences this far back can no longer show; they still count toward COUNT.
	keepFrom := effectiveWindowStart.Add(-48 * time.Hour)

	emit := func(cand time.Time) (done bool) {
		if cand.Before(dtStart) {
			return false
		}
		if rule.hasUntil && cand.UTC().After(rule.until) {
			return true
		}
		if !cand.UTC().Before(windowEnd) {
			return true
		}
		expansions++
		if rule.count > 0 && expansions > rule.count {
			return true
		}
		if !cand.UTC().Before(keepFrom) {
			results = append(results, cand)
		}
		return len(results) >= calICSMaxRRuleExpansions || (rule.count > 0 && expansions == rule.count)
	}

	switch rule.freq {
	case "DAILY":
		kStart := 0
		if rule.count == 0 && dtStart.UTC().Before(effectiveWindowStart) {
			daysDiff := int(effectiveWindowStart.Sub(dtStart.UTC()).Hours() / 24)
			if daysDiff > rule.interval {
				kStart = (daysDiff/rule.interval - 1)
				if kStart < 0 {
					kStart = 0
				}
			}
		}
		byDaySet := calICSByDayWeekdaySet(rule.byDay)
		for step := 0; step < calICSMaxRRuleSteps; step++ {
			k := kStart + step
			cand := dtStart.AddDate(0, 0, k*rule.interval)
			if rule.hasUntil && cand.UTC().After(rule.until) {
				break
			}
			if !cand.UTC().Before(windowEnd) {
				break
			}
			if len(byDaySet) > 0 {
				if _, ok := byDaySet[cand.Weekday()]; !ok {
					continue
				}
			}
			if emit(cand) {
				break
			}
		}

	case "WEEKLY":
		byDaySet := calICSByDayWeekdaySet(rule.byDay)
		if len(byDaySet) == 0 {
			kStart := 0
			if rule.count == 0 && dtStart.UTC().Before(effectiveWindowStart) {
				weeksDiff := int(effectiveWindowStart.Sub(dtStart.UTC()).Hours() / (24 * 7))
				if weeksDiff > rule.interval {
					kStart = (weeksDiff/rule.interval - 1)
					if kStart < 0 {
						kStart = 0
					}
				}
			}
			for step := 0; step < calICSMaxRRuleSteps; step++ {
				k := kStart + step
				cand := dtStart.AddDate(0, 0, k*7*rule.interval)
				if emit(cand) {
					break
				}
			}
			break
		}

		// Align to week start (WKST).
		offsetFromWkst := (int(dtStart.Weekday()) - int(rule.wkst) + 7) % 7
		baseWeekStart := time.Date(dtStart.Year(), dtStart.Month(), dtStart.Day()-offsetFromWkst, hour, min, sec, 0, loc)
		wStart := 0
		if rule.count == 0 && baseWeekStart.UTC().Before(effectiveWindowStart) {
			weeksDiff := int(effectiveWindowStart.Sub(baseWeekStart.UTC()).Hours() / (24 * 7))
			if weeksDiff > rule.interval {
				wStart = (weeksDiff/rule.interval - 1)
				if wStart < 0 {
					wStart = 0
				}
			}
		}
		for step := 0; step < calICSMaxRRuleSteps; step++ {
			w := wStart + step
			ws := baseWeekStart.AddDate(0, 0, w*7*rule.interval)
			if !ws.UTC().Before(windowEnd) {
				break
			}
			if rule.hasUntil && ws.UTC().After(rule.until) {
				break
			}
			stopped := false
			for d := 0; d < 7; d++ {
				cand := ws.AddDate(0, 0, d)
				if _, ok := byDaySet[cand.Weekday()]; !ok {
					continue
				}
				if emit(cand) {
					stopped = true
					break
				}
			}
			if stopped {
				break
			}
		}

	case "MONTHLY":
		mStart := 0
		if rule.count == 0 && dtStart.UTC().Before(effectiveWindowStart) {
			wsLocal := effectiveWindowStart.In(loc)
			monthsDiff := (wsLocal.Year()-dtStart.Year())*12 + int(wsLocal.Month()-dtStart.Month())
			if monthsDiff > rule.interval {
				mStart = (monthsDiff/rule.interval - 1)
				if mStart < 0 {
					mStart = 0
				}
			}
		}
		baseDay := dtStart.Day()
		for step := 0; step < calICSMaxRRuleSteps; step++ {
			mOffset := (mStart + step) * rule.interval
			totalMonths := (dtStart.Year()*12 + int(dtStart.Month()-1)) + mOffset
			y := totalMonths / 12
			mo := time.Month(totalMonths%12 + 1)
			monthStart := time.Date(y, mo, 1, 0, 0, 0, 0, loc)
			if !monthStart.UTC().Before(windowEnd) {
				break
			}
			if rule.hasUntil && monthStart.UTC().After(rule.until) {
				break
			}

			var cands []time.Time
			if len(rule.byDay) == 0 {
				if baseDay <= calICSDaysInMonth(y, mo) {
					cands = []time.Time{time.Date(y, mo, baseDay, hour, min, sec, 0, loc)}
				}
			} else {
				days := calICSMatchByDayInMonth(y, mo, rule.byDay)
				for _, d := range days {
					cands = append(cands, time.Date(y, mo, d, hour, min, sec, 0, loc))
				}
			}
			stopped := false
			for _, cand := range cands {
				if emit(cand) {
					stopped = true
					break
				}
			}
			if stopped {
				break
			}
		}

	case "YEARLY":
		yStart := 0
		if rule.count == 0 && dtStart.UTC().Before(effectiveWindowStart) {
			wsLocal := effectiveWindowStart.In(loc)
			yearsDiff := wsLocal.Year() - dtStart.Year()
			if yearsDiff > rule.interval {
				yStart = (yearsDiff/rule.interval - 1)
				if yStart < 0 {
					yStart = 0
				}
			}
		}
		baseMonth := dtStart.Month()
		baseDay := dtStart.Day()
		for step := 0; step < calICSMaxRRuleSteps; step++ {
			y := dtStart.Year() + (yStart+step)*rule.interval
			yearStart := time.Date(y, time.January, 1, 0, 0, 0, 0, loc)
			if !yearStart.UTC().Before(windowEnd) {
				break
			}
			if rule.hasUntil && yearStart.UTC().After(rule.until) {
				break
			}

			var cands []time.Time
			if len(rule.byDay) == 0 {
				months := rule.byMonth
				if len(months) == 0 {
					months = []time.Month{baseMonth}
				}
				for _, mo := range months {
					if baseDay <= calICSDaysInMonth(y, mo) {
						cands = append(cands, time.Date(y, mo, baseDay, hour, min, sec, 0, loc))
					}
				}
			} else if len(rule.byMonth) > 0 {
				months := append([]time.Month(nil), rule.byMonth...)
				sort.Slice(months, func(i, j int) bool { return months[i] < months[j] })
				for _, mo := range months {
					for _, d := range calICSMatchByDayInMonth(y, mo, rule.byDay) {
						cands = append(cands, time.Date(y, mo, d, hour, min, sec, 0, loc))
					}
				}
			} else {
				cands = calICSMatchByDayInYear(y, hour, min, sec, loc, rule.byDay)
			}

			stopped := false
			for _, cand := range cands {
				if emit(cand) {
					stopped = true
					break
				}
			}
			if stopped {
				break
			}
		}
	}

	return results
}

func calICSByDayWeekdaySet(rules []calICSByDayRule) map[time.Weekday]struct{} {
	if len(rules) == 0 {
		return nil
	}
	m := make(map[time.Weekday]struct{}, len(rules))
	for _, r := range rules {
		m[r.weekday] = struct{}{}
	}
	return m
}

func calICSDaysInMonth(y int, m time.Month) int {
	return time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func calICSMatchByDayInMonth(y int, m time.Month, rules []calICSByDayRule) []int {
	dim := calICSDaysInMonth(y, m)
	daySet := make(map[int]struct{})
	for _, r := range rules {
		var matching []int
		for d := 1; d <= dim; d++ {
			if time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Weekday() == r.weekday {
				matching = append(matching, d)
			}
		}
		if r.ordinal == 0 {
			for _, d := range matching {
				daySet[d] = struct{}{}
			}
		} else if r.ordinal > 0 && r.ordinal <= len(matching) {
			daySet[matching[r.ordinal-1]] = struct{}{}
		} else if r.ordinal < 0 {
			idx := len(matching) + r.ordinal
			if idx >= 0 && idx < len(matching) {
				daySet[matching[idx]] = struct{}{}
			}
		}
	}
	out := make([]int, 0, len(daySet))
	for d := range daySet {
		out = append(out, d)
	}
	sort.Ints(out)
	return out
}

func calICSMatchByDayInYear(y, hour, min, sec int, loc *time.Location, rules []calICSByDayRule) []time.Time {
	start := time.Date(y, time.January, 1, hour, min, sec, 0, loc)
	totalDays := 365
	if calICSDaysInMonth(y, time.February) == 29 {
		totalDays = 366
	}
	seen := make(map[int64]struct{})
	var out []time.Time
	for _, r := range rules {
		var matching []time.Time
		for offset := 0; offset < totalDays; offset++ {
			cand := start.AddDate(0, 0, offset)
			if cand.Weekday() == r.weekday {
				matching = append(matching, cand)
			}
		}
		pick := func(t time.Time) {
			u := t.Unix()
			if _, ok := seen[u]; !ok {
				seen[u] = struct{}{}
				out = append(out, t)
			}
		}
		if r.ordinal == 0 {
			for _, t := range matching {
				pick(t)
			}
		} else if r.ordinal > 0 && r.ordinal <= len(matching) {
			pick(matching[r.ordinal-1])
		} else if r.ordinal < 0 {
			idx := len(matching) + r.ordinal
			if idx >= 0 && idx < len(matching) {
				pick(matching[idx])
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out
}

func calICSFormatOccurrence(title, feedName, color string, startUTC, endUTC time.Time, hasEnd, allDay bool) calICSExpandedEvent {
	startUTC = startUTC.UTC()
	endUTC = endUTC.UTC()
	dateKey := startUTC.Format("2006-01-02")
	var startStr, endStr string
	if allDay {
		startStr = dateKey
		if hasEnd {
			endStr = endUTC.Format("2006-01-02")
		}
	} else {
		startStr = startUTC.Format(time.RFC3339)
		if hasEnd {
			endStr = endUTC.Format(time.RFC3339)
		}
	}
	return calICSExpandedEvent{
		out: calICSEventOut{
			Title:    title,
			Start:    startStr,
			End:      endStr,
			AllDay:   allDay,
			FeedName: feedName,
			Color:    color,
		},
		dateKey:  dateKey,
		startUTC: startUTC,
	}
}
