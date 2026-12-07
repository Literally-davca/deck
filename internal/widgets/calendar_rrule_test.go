package widgets

import (
	"strings"
	"testing"
	"time"
)

func calOccurrences(t *testing.T, events string) []calICSExpandedEvent {
	t.Helper()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	doc, err := calICSParse([]byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\n" + events + "END:VCALENDAR\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	return calICSExpandDoc(doc, "f", "", now, now.Truncate(24*time.Hour), now.AddDate(0, 0, 14))
}

func calRecurring(start, rrule string) string {
	return "BEGIN:VEVENT\r\nUID:x\r\nSUMMARY:s\r\nDTSTART:" + start + "\r\nRRULE:" + rrule + "\r\nEND:VEVENT\r\n"
}

// Past occurrences used to use up the output cap, so long COUNT series vanished from the agenda.
func TestCalendarLongCountSeriesStillShows(t *testing.T) {
	for _, c := range [][2]string{
		{"20240101T100000Z", "FREQ=DAILY;COUNT=2000"},
		{"20140106T100000Z", "FREQ=WEEKLY;COUNT=1000"},
	} {
		if got := calOccurrences(t, calRecurring(c[0], c[1])); len(got) == 0 {
			t.Fatalf("%s from %s: no upcoming occurrences", c[1], c[0])
		}
	}
	if got := calOccurrences(t, calRecurring("20240101T100000Z", "FREQ=DAILY;COUNT=100")); len(got) != 0 {
		t.Fatalf("finished series still shows %d events", len(got))
	}
}

func TestCalendarHostileRecurrenceIsBounded(t *testing.T) {
	days := strings.Repeat("MO,TU,WE,TH,FR,SA,SU,", 20) + "MO"
	feed := strings.Repeat(calRecurring("19700101T100000Z", "FREQ=YEARLY;COUNT=100000;BYDAY="+days), 3000)
	start := time.Now()
	calOccurrences(t, feed)
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("expansion took %v", took)
	}
}
