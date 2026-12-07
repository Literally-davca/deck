package widgets

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"deck/internal/config"
)

func TestCalendarICSUnfoldingAndSanitization(t *testing.T) {
	ics := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:unfold-1",
		"DTSTART:20261208T090000Z",
		"DURATION:PT45M",
		"SUMMARY;ALTREP=\"http://example.com:8080/a;b\":Team\\, Sync\\; Q4",
		" \x00\x1b[31mPart2",
		"\tPart3\\nLine2",
		"BEGIN:VALARM",
		"ACTION:DISPLAY",
		"TRIGGER:-PT15M",
		"DURATION:PT5M",
		"END:VALARM",
		"END:VEVENT",
		"BEGIN:VEVENT",
		"UID:unfold-lf",
		"DTSTART:20261208T110000Z",
		"DTEND:20261208T120000Z",
		"SUMMARY:LF Folded\n  Line\n\tEnd",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")
	// Inject pure LF folds on the second event.
	ics = strings.ReplaceAll(ics, "LF Folded\r\n  Line\r\n\tEnd", "LF Folded\n  Line\n\tEnd")

	doc, err := calICSParse([]byte(ics))
	if err != nil {
		t.Fatalf("calICSParse error: %v", err)
	}
	if len(doc.events) != 2 {
		t.Fatalf("expected 2 events, got %d", len(doc.events))
	}

	ev0 := doc.events[0]
	if ev0.summary != "Team, Sync; Q4[31mPart2Part3 Line2" {
		t.Fatalf("unexpected sanitized summary: %q", ev0.summary)
	}
	if strings.ContainsAny(ev0.summary, "\x00\x1b\r\n\t") {
		t.Fatalf("summary still contains control chars: %q", ev0.summary)
	}
	// VALARM DURATION:PT5M must not overwrite VEVENT DURATION:PT45M.
	if ev0.duration != 45*time.Minute {
		t.Fatalf("expected event duration 45m, got %v", ev0.duration)
	}

	ev1 := doc.events[1]
	// First space after \n is folding whitespace; second space is literal.
	if ev1.summary != "LF Folded LineEnd" {
		t.Fatalf("unexpected LF unfolded summary: %q", ev1.summary)
	}
}

func TestCalendarICSAllDayVsTimedAndTZID(t *testing.T) {
	ics := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VTIMEZONE",
		"TZID:Europe/Prague",
		"BEGIN:STANDARD",
		"DTSTART:19701025T030000",
		"RRULE:FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU",
		"TZOFFSETFROM:+0200",
		"TZOFFSETTO:+0100",
		"END:STANDARD",
		"BEGIN:DAYLIGHT",
		"DTSTART:19700329T020000",
		"RRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU",
		"TZOFFSETFROM:+0100",
		"TZOFFSETTO:+0200",
		"END:DAYLIGHT",
		"END:VTIMEZONE",
		"BEGIN:VEVENT",
		"UID:midnight-timed",
		"DTSTART:20261208T000000Z",
		"DTEND:20261208T010000Z",
		"SUMMARY:Midnight Deploy",
		"END:VEVENT",
		"BEGIN:VEVENT",
		"UID:allday-1",
		"DTSTART;VALUE=DATE:20261208",
		"DTEND;VALUE=DATE:20261209",
		"SUMMARY:Company Holiday",
		"END:VEVENT",
		"BEGIN:VEVENT",
		"UID:tzid-event",
		"DTSTART;TZID=Europe/Prague:20261208T103000",
		"DURATION:PT1H",
		"SUMMARY:Prague Standup",
		"END:VEVENT",
		"BEGIN:VEVENT",
		"UID:cancelled-ev",
		"DTSTART:20261208T140000Z",
		"STATUS:CANCELLED",
		"SUMMARY:Should Be Skipped",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(ics))
	}))
	defer ts.Close()

	svc := NewService(t.TempDir())
	w := &config.WidgetConfig{
		Type: "calendar",
		URL:  ts.URL,
		Options: map[string]any{
			"label": "Agenda",
			"days":  7,
		},
	}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	raw, err := svc.calICSFetchAgendaAt(context.Background(), w, nil, now)
	if err != nil {
		t.Fatalf("calICSFetchAgendaAt error: %v", err)
	}
	res := raw.(map[string]any)
	events := res["events"].([]calICSEventOut)
	if len(events) != 3 {
		t.Fatalf("expected 3 active events, got %d: %+v", len(events), events)
	}

	// All-day must sort ahead of midnight timed on the same date (2026-12-08).
	if !events[0].AllDay || events[0].Title != "Company Holiday" || events[0].Start != "2026-12-08" || events[0].End != "2026-12-09" {
		t.Fatalf("unexpected first event: %+v", events[0])
	}
	if events[1].AllDay || events[1].Title != "Midnight Deploy" || events[1].Start != "2026-12-08T00:00:00Z" || events[1].End != "2026-12-08T01:00:00Z" {
		t.Fatalf("unexpected second event: %+v", events[1])
	}
	// Prague winter time is UTC+1 -> 10:30 CET = 09:30Z.
	if events[2].AllDay || events[2].Title != "Prague Standup" || events[2].Start != "2026-12-08T09:30:00Z" || events[2].End != "2026-12-08T10:30:00Z" {
		t.Fatalf("unexpected third event: %+v", events[2])
	}
}

func TestCalendarICSRRuleDailyWeeklyMonthlyYearlyAndExdate(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	todayStart := now
	windowEnd := now.AddDate(0, 0, 60)

	t.Run("DAILY with INTERVAL UNTIL and EXDATE", func(t *testing.T) {
		ics := strings.Join([]string{
			"BEGIN:VCALENDAR",
			"VERSION:2.0",
			"BEGIN:VEVENT",
			"UID:daily-1",
			"DTSTART:20261201T080000Z",
			"DURATION:PT30M",
			"RRULE:FREQ=DAILY;INTERVAL=2;UNTIL=20261207T235959Z",
			"EXDATE:20261203T080000Z,20261205T080000Z",
			"SUMMARY:Daily Check",
			"END:VEVENT",
			"END:VCALENDAR",
		}, "\r\n")
		doc, err := calICSParse([]byte(ics))
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		evts := calICSExpandDoc(doc, "Work", "#fff", now, todayStart, windowEnd)
		if len(evts) != 2 {
			t.Fatalf("expected 2 events (Dec 1, Dec 7), got %d: %+v", len(evts), evts)
		}
		if evts[0].out.Start != "2026-12-01T08:00:00Z" || evts[1].out.Start != "2026-12-07T08:00:00Z" {
			t.Fatalf("unexpected starts: %+v", evts)
		}
	})

	t.Run("WEEKLY with BYDAY INTERVAL COUNT and EXDATE", func(t *testing.T) {
		// 2026-12-02 is Wednesday. INTERVAL=2, BYDAY=MO,WE,FR, COUNT=4 -> Wed Dec 2, Fri Dec 4, Mon Dec 14, Wed Dec 16.
		// Exclude Fri Dec 4.
		ics := strings.Join([]string{
			"BEGIN:VCALENDAR",
			"VERSION:2.0",
			"BEGIN:VEVENT",
			"UID:weekly-1",
			"DTSTART:20261202T100000Z",
			"RRULE:FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,WE,FR;COUNT=4",
			"EXDATE:20261204T100000Z",
			"SUMMARY:MWF Biweekly",
			"END:VEVENT",
			"END:VCALENDAR",
		}, "\r\n")
		doc, err := calICSParse([]byte(ics))
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		evts := calICSExpandDoc(doc, "Team", "#0af", now, todayStart, windowEnd)
		if len(evts) != 3 {
			t.Fatalf("expected 3 events, got %d: %+v", len(evts), evts)
		}
		got := []string{evts[0].out.Start, evts[1].out.Start, evts[2].out.Start}
		want := []string{"2026-12-02T10:00:00Z", "2026-12-14T10:00:00Z", "2026-12-16T10:00:00Z"}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("idx %d: got %s, want %s", i, got[i], want[i])
			}
		}
	})

	t.Run("MONTHLY BYDAY=-1FR and 31st skipping short months", func(t *testing.T) {
		ics := strings.Join([]string{
			"BEGIN:VCALENDAR",
			"VERSION:2.0",
			"BEGIN:VEVENT",
			"UID:monthly-last-fri",
			"DTSTART;VALUE=DATE:20261225",
			"RRULE:FREQ=MONTHLY;BYDAY=-1FR;COUNT=2",
			"SUMMARY:Last Friday",
			"END:VEVENT",
			"BEGIN:VEVENT",
			"UID:monthly-31",
			"DTSTART;VALUE=DATE:20270131",
			"RRULE:FREQ=MONTHLY;COUNT=2",
			"SUMMARY:Month End 31",
			"END:VEVENT",
			"END:VCALENDAR",
		}, "\r\n")
		doc, err := calICSParse([]byte(ics))
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		longEnd := now.AddDate(0, 5, 0)
		evts := calICSExpandDoc(doc, "Ops", "#f00", now, todayStart, longEnd)
		if len(evts) != 4 {
			t.Fatalf("expected 4 monthly occurrences, got %d: %+v", len(evts), evts)
		}
		// Dec 2026 last Friday = Dec 25; Jan 2027 last Friday = Jan 29.
		// Monthly 31st: Jan 31, then Feb skipped, Mar 31!
		if evts[0].out.Start != "2026-12-25" || evts[1].out.Start != "2027-01-29" {
			t.Fatalf("unexpected last-friday dates: %+v", evts[:2])
		}
		if evts[2].out.Start != "2027-01-31" || evts[3].out.Start != "2027-03-31" {
			t.Fatalf("unexpected 31st-day dates (Feb must be skipped): %+v", evts[2:])
		}
	})

	t.Run("YEARLY and leap day handling", func(t *testing.T) {
		ics := strings.Join([]string{
			"BEGIN:VCALENDAR",
			"VERSION:2.0",
			"BEGIN:VEVENT",
			"UID:yearly-1",
			"DTSTART;VALUE=DATE:20241215",
			"RRULE:FREQ=YEARLY;INTERVAL=1",
			"SUMMARY:Annual Review",
			"END:VEVENT",
			"BEGIN:VEVENT",
			"UID:leap-day",
			"DTSTART;VALUE=DATE:20240229",
			"RRULE:FREQ=YEARLY;COUNT=2",
			"SUMMARY:Leap Day",
			"END:VEVENT",
			"END:VCALENDAR",
		}, "\r\n")
		doc, err := calICSParse([]byte(ics))
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		evts := calICSExpandDoc(doc, "Personal", "#0f0", now, todayStart, windowEnd)
		if len(evts) != 1 || evts[0].out.Start != "2026-12-15" {
			t.Fatalf("expected 2026-12-15 yearly event, got %+v", evts)
		}

		leapWindowStart := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
		leapWindowEnd := time.Date(2029, 1, 1, 0, 0, 0, 0, time.UTC)
		leapEvts := calICSExpandDoc(doc, "Personal", "#0f0", leapWindowStart, leapWindowStart, leapWindowEnd)
		var leaps []calICSExpandedEvent
		for _, e := range leapEvts {
			if e.out.Title == "Leap Day" {
				leaps = append(leaps, e)
			}
		}
		// 2024-02-29 is before leapWindowStart; 2025-2027 skipped; 2028-02-29 is COUNT #2!
		if len(leaps) != 1 || leaps[0].out.Start != "2028-02-29" {
			t.Fatalf("expected 2028-02-29 leap occurrence, got %+v", leaps)
		}
	})

	t.Run("500 expansion cap per event", func(t *testing.T) {
		ics := strings.Join([]string{
			"BEGIN:VCALENDAR",
			"VERSION:2.0",
			"BEGIN:VEVENT",
			"UID:dos-daily",
			"DTSTART:20261201T090000Z",
			"RRULE:FREQ=DAILY;COUNT=1200",
			"SUMMARY:Flood",
			"END:VEVENT",
			"END:VCALENDAR",
		}, "\r\n")
		doc, err := calICSParse([]byte(ics))
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		fourYears := now.AddDate(4, 0, 0)
		evts := calICSExpandDoc(doc, "Dos", "#999", now, todayStart, fourYears)
		if len(evts) != calICSMaxRRuleExpansions {
			t.Fatalf("expected exactly %d capped expansions, got %d", calICSMaxRRuleExpansions, len(evts))
		}
	})
}

func TestCalendarMultiFeedMergeColorsDaysAndMaxItems(t *testing.T) {
	feed1ICS := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:f1-a",
		"DTSTART:20261207T150000Z",
		"DTEND:20261207T160000Z",
		"SUMMARY:Work Call",
		"END:VEVENT",
		"BEGIN:VEVENT",
		"UID:f1-b",
		"DTSTART;VALUE=DATE:20261208",
		"SUMMARY:All Day Release",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")

	feed2ICS := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:f2-a",
		"DTSTART:20261207T130000Z",
		"DTEND:20261207T140000Z",
		"SUMMARY:Dentist",
		"END:VEVENT",
		"BEGIN:VEVENT",
		"UID:f2-b",
		"DTSTART:20261208T080000Z",
		"DTEND:20261208T090000Z",
		"SUMMARY:Morning Gym",
		"END:VEVENT",
		"BEGIN:VEVENT",
		"UID:f2-far",
		"DTSTART:20270301T080000Z",
		"SUMMARY:Far Future",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/work.ics":
			_, _ = w.Write([]byte(feed1ICS))
		case "/personal.ics":
			_, _ = w.Write([]byte(feed2ICS))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	svc := NewService(t.TempDir())
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

	w := &config.WidgetConfig{
		Type: "calendar",
		Options: map[string]any{
			"label":     "Schedule",
			"days":      100, // clamped to 60
			"max_items": 3,
			"feeds": []any{
				map[string]any{"id": "work", "name": "Work", "url": ts.URL + "/work.ics", "color": "#3b82f6"},
				map[string]any{"id": "pers", "name": "Personal", "url": ts.URL + "/personal.ics", "color": "#10b981"},
			},
		},
	}

	raw, err := svc.calICSFetchAgendaAt(context.Background(), w, nil, now)
	if err != nil {
		t.Fatalf("calICSFetchAgendaAt error: %v", err)
	}
	res := raw.(map[string]any)
	if res["today"] != "2026-12-07" || res["note"] != "Schedule" || res["days"] != 60 {
		t.Fatalf("unexpected metadata: %+v", res)
	}
	events := res["events"].([]calICSEventOut)
	if len(events) != 3 {
		t.Fatalf("expected 3 events due to max_items=3, got %d: %+v", len(events), events)
	}
	// Expected chronological order: Dentist (Dec 7 13:00), Work Call (Dec 7 15:00), All Day Release (Dec 8 all-day before Dec 8 08:00).
	if events[0].Title != "Dentist" || events[0].FeedName != "Personal" || events[0].Color != "#10b981" {
		t.Fatalf("unexpected event[0]: %+v", events[0])
	}
	if events[1].Title != "Work Call" || events[1].FeedName != "Work" || events[1].Color != "#3b82f6" {
		t.Fatalf("unexpected event[1]: %+v", events[1])
	}
	if events[2].Title != "All Day Release" || !events[2].AllDay {
		t.Fatalf("unexpected event[2]: %+v", events[2])
	}

	// Reject > 4 feeds.
	tooMany := &config.WidgetConfig{
		Type: "calendar",
		Options: map[string]any{
			"feeds": []any{
				map[string]any{"name": "1", "url": ts.URL + "/work.ics"},
				map[string]any{"name": "2", "url": ts.URL + "/work.ics"},
				map[string]any{"name": "3", "url": ts.URL + "/work.ics"},
				map[string]any{"name": "4", "url": ts.URL + "/work.ics"},
				map[string]any{"name": "5", "url": ts.URL + "/work.ics"},
			},
		},
	}
	if _, err := svc.calICSFetchAgendaAt(context.Background(), tooMany, nil, now); err == nil {
		t.Fatal("expected >4 feeds rejected")
	}
}

func TestCalendarICSETag304(t *testing.T) {
	var hits atomic.Int32
	ics := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:etag-1",
		"DTSTART:20261209T120000Z",
		"DTEND:20261209T130000Z",
		"SUMMARY:Cached Event",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n == 1 {
			w.Header().Set("ETag", `"v1-cal"`)
			w.Header().Set("Last-Modified", "Mon, 07 Dec 2026 10:00:00 GMT")
			_, _ = w.Write([]byte(ics))
			return
		}
		if r.Header.Get("If-None-Match") != `"v1-cal"` {
			t.Fatalf("expected If-None-Match header, got %q", r.Header.Get("If-None-Match"))
		}
		if r.Header.Get("If-Modified-Since") != "Mon, 07 Dec 2026 10:00:00 GMT" {
			t.Fatalf("expected If-Modified-Since header, got %q", r.Header.Get("If-Modified-Since"))
		}
		w.WriteHeader(http.StatusNotModified)
	}))
	defer ts.Close()

	svc := NewService(t.TempDir())
	w := &config.WidgetConfig{Type: "calendar", URL: ts.URL + "/cal.ics"}
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

	res1, err := svc.calICSFetchAgendaAt(context.Background(), w, nil, now)
	if err != nil {
		t.Fatalf("first fetch failed: %v", err)
	}
	res2, err := svc.calICSFetchAgendaAt(context.Background(), w, nil, now)
	if err != nil {
		t.Fatalf("second fetch (304) failed: %v", err)
	}
	evts := res2.(map[string]any)["events"].([]calICSEventOut)
	if len(evts) != 1 || evts[0].Title != "Cached Event" {
		t.Fatalf("expected cached event on 304, got %+v (first=%+v)", evts, res1)
	}
}

func TestCalendarPartialFeedFailureZeroURLLeak(t *testing.T) {
	goodICS := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:good-1",
		"DTSTART:20261208T100000Z",
		"SUMMARY:Healthy Event",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/good.ics":
			_, _ = w.Write([]byte(goodICS))
		case "/secret-bad.ics":
			http.Error(w, "internal error", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	secretToken := "super-secret-ics-token-999"
	badURL := ts.URL + "/secret-bad.ics?token=" + secretToken
	deadURL := "http://127.0.0.1:1/dead.ics?secret=" + secretToken

	svc := NewService(t.TempDir())
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

	w := &config.WidgetConfig{
		Type: "calendar",
		Options: map[string]any{
			"feeds": []any{
				map[string]any{"id": "ok", "name": "Healthy Cal", "url": ts.URL + "/good.ics", "color": "#22c55e"},
				map[string]any{"id": "bad", "name": "Broken Cal", "url": badURL, "color": "#ef4444"},
				map[string]any{"id": "dead", "name": "Dead Cal", "url": deadURL, "color": "#f59e0b"},
			},
		},
	}

	raw, err := svc.calICSFetchAgendaAt(context.Background(), w, nil, now)
	if err != nil {
		t.Fatalf("expected partial success, got error: %v", err)
	}
	blob, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("json marshal failed: %v", err)
	}
	jsonStr := string(blob)
	for _, forbidden := range []string{ts.URL, "secret-bad.ics", "dead.ics", secretToken, "127.0.0.1", "token="} {
		if strings.Contains(jsonStr, forbidden) {
			t.Fatalf("JSON response leaked %q: %s", forbidden, jsonStr)
		}
	}

	res := raw.(map[string]any)
	evts := res["events"].([]calICSEventOut)
	if len(evts) != 1 || evts[0].Title != "Healthy Event" {
		t.Fatalf("expected healthy event preserved, got %+v", evts)
	}
	feedErrs := res["feed_errors"].([]calICSFeedError)
	if len(feedErrs) != 2 || feedErrs[0].Name != "Broken Cal" || feedErrs[1].Name != "Dead Cal" {
		t.Fatalf("unexpected feed_errors: %+v", feedErrs)
	}

	// When all feeds fail, returned error must also leak zero URLs/secrets.
	allBad := &config.WidgetConfig{
		Type: "calendar",
		URL:  deadURL,
	}
	_, allErr := svc.calICSFetchAgendaAt(context.Background(), allBad, nil, now)
	if allErr == nil {
		t.Fatal("expected error when all feeds fail")
	}
	for _, forbidden := range []string{"dead.ics", secretToken, "127.0.0.1", "secret="} {
		if strings.Contains(allErr.Error(), forbidden) {
			t.Fatalf("all-fail error leaked %q: %s", forbidden, allErr.Error())
		}
	}
}

func TestCalendarSecretsAndBasicBearerAuth(t *testing.T) {
	ics := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:auth-1",
		"DTSTART:20261208T160000Z",
		"SUMMARY:Private Meeting",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")

	var gotAuth string
	var gotQuery string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotQuery = r.URL.RawQuery
		_, _ = w.Write([]byte(ics))
	}))
	defer ts.Close()

	svc := NewService(t.TempDir())
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	secrets := &config.Secrets{
		Keys: map[string]string{
			"cal_url_secret": ts.URL + "/private.ics?k=secretval",
			"cal_token":      "bearer-xyz",
			"cal_pass":       "hunter2",
		},
	}

	// 1. Secret URL + Bearer token.
	wBearer := &config.WidgetConfig{
		Type:  "calendar",
		Token: "${secret:cal_token}",
		Options: map[string]any{
			"feeds": []any{
				map[string]any{"name": "Private", "url": "${secret:cal_url_secret}"},
			},
		},
	}
	raw, err := svc.calICSFetchAgendaAt(context.Background(), wBearer, secrets, now)
	if err != nil {
		t.Fatalf("bearer fetch error: %v", err)
	}
	if gotAuth != "Bearer bearer-xyz" || gotQuery != "k=secretval" {
		t.Fatalf("unexpected auth=%q query=%q", gotAuth, gotQuery)
	}
	evts := raw.(map[string]any)["events"].([]calICSEventOut)
	if len(evts) != 1 || evts[0].Title != "Private Meeting" {
		t.Fatalf("unexpected events: %+v", evts)
	}

	// 2. Basic auth via Username + Password secret.
	wBasic := &config.WidgetConfig{
		Type:     "calendar",
		URL:      ts.URL + "/caldav.ics",
		Username: "david",
		Password: "${secret:cal_pass}",
	}
	if _, err := svc.calICSFetchAgendaAt(context.Background(), wBasic, secrets, now); err != nil {
		t.Fatalf("basic fetch error: %v", err)
	}
	expectedBasic := "Basic " + base64.StdEncoding.EncodeToString([]byte("david:hunter2"))
	if gotAuth != expectedBasic {
		t.Fatalf("expected basic auth %q, got %q", expectedBasic, gotAuth)
	}
}

func TestCalendarCredentialsStayOnTheFirstFeedsServer(t *testing.T) {
	var mu sync.Mutex
	got := map[string]string{}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got[r.URL.Path] = r.Header.Get("Authorization") + "|" + r.Header.Get("X-Api-Key")
		mu.Unlock()
		_, _ = w.Write([]byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nEND:VCALENDAR"))
	})
	own, other := httptest.NewServer(handler), httptest.NewServer(handler)
	defer own.Close()
	defer other.Close()

	w := &config.WidgetConfig{
		Type:    "calendar",
		Token:   "${secret:tok}",
		Headers: map[string]string{"X-Api-Key": "${secret:tok}"},
		Options: map[string]any{"feeds": []any{
			map[string]any{"name": "Mine", "url": own.URL + "/a.ics"},
			map[string]any{"name": "Mine too", "url": own.URL + "/b.ics"},
			map[string]any{"name": "Holidays", "url": other.URL + "/c.ics"},
		}},
	}
	secrets := &config.Secrets{Keys: map[string]string{"tok": "s3cret"}}
	if _, err := NewService(t.TempDir()).calICSFetchAgendaAt(context.Background(), w, secrets, time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"/a.ics": "Bearer s3cret|s3cret", "/b.ics": "Bearer s3cret|s3cret", "/c.ics": "|"} {
		if got[path] != want {
			t.Fatalf("%s sent %q, want %q", path, got[path], want)
		}
	}
}

func TestCalendarICSEdgeCasesBodyCapRecurrenceIDAndEmptyFeeds(t *testing.T) {
	// 1. Zero feeds configured returns static date-only agenda structure.
	svc := NewService(t.TempDir())
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	staticRaw, err := svc.calICSFetchAgendaAt(context.Background(), &config.WidgetConfig{
		Type:    "calendar",
		Options: map[string]any{"label": "Today"},
	}, nil, now)
	if err != nil {
		t.Fatalf("empty calendar failed: %v", err)
	}
	staticRes := staticRaw.(map[string]any)
	if staticRes["today"] != "2026-12-07" || staticRes["note"] != "Today" {
		t.Fatalf("unexpected static result: %+v", staticRes)
	}

	// 2. RECURRENCE-ID override reschedules single instance in series.
	ics := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:series-1",
		"DTSTART:20261207T110000Z",
		"DURATION:PT1H",
		"RRULE:FREQ=DAILY;COUNT=3",
		"SUMMARY:Standup",
		"END:VEVENT",
		"BEGIN:VEVENT",
		"UID:series-1",
		"RECURRENCE-ID:20261208T110000Z",
		"DTSTART:20261208T150000Z",
		"DURATION:PT1H",
		"SUMMARY:Standup (Moved)",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")
	doc, err := calICSParse([]byte(ics))
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	evts := calICSExpandDoc(doc, "Work", "#fff", now, now.Truncate(24*time.Hour), now.AddDate(0, 0, 5))
	if len(evts) != 3 {
		t.Fatalf("expected 3 events, got %d: %+v", len(evts), evts)
	}
	foundMoved := false
	for _, e := range evts {
		if e.out.Start == "2026-12-08T11:00:00Z" {
			t.Fatalf("original Dec 8 occurrence should have been overridden")
		}
		if e.out.Start == "2026-12-08T15:00:00Z" && e.out.Title == "Standup (Moved)" {
			foundMoved = true
		}
	}
	if !foundMoved {
		t.Fatalf("expected moved occurrence, got %+v", evts)
	}

	// 3. Oversized body (> MaxUpstreamBodyBytes) rejected cleanly without URL leak.
	tsBig := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		chunk := []byte(strings.Repeat("A", 64*1024))
		for written := 0; written <= MaxUpstreamBodyBytes; written += len(chunk) {
			_, _ = w.Write(chunk)
		}
	}))
	defer tsBig.Close()

	_, bigErr := svc.calICSFetchAgendaAt(context.Background(), &config.WidgetConfig{
		Type: "calendar",
		URL:  tsBig.URL + "/huge.ics?token=leakcheck",
	}, nil, now)
	if bigErr == nil {
		t.Fatal("expected oversized response rejected")
	}
	if strings.Contains(bigErr.Error(), "leakcheck") || strings.Contains(bigErr.Error(), "huge.ics") {
		t.Fatalf("oversized error leaked URL: %v", bigErr)
	}
}
