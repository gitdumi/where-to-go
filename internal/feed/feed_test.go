package feed

import (
	"encoding/xml"
	"strings"
	"testing"
	"time"

	"where-to-go/internal/event"
)

type rssDoc struct {
	Channel struct {
		Title string `xml:"title"`
		Items []struct {
			GUID    string `xml:"guid"`
			Title   string `xml:"title"`
			PubDate string `xml:"pubDate"`
		} `xml:"item"`
	} `xml:"channel"`
}

func TestRSSIsWellFormedAndOrdered(t *testing.T) {
	older := event.Event{
		ID: "old", Title: "Older", URL: "https://example.com/1",
		FirstSeen: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
	}
	newer := event.Event{
		ID: "new", Title: "Newer", URL: "https://example.com/2",
		FirstSeen: time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC),
	}

	out, err := RSS("Bucharest events", "https://example.com", "desc", []event.Event{older, newer})
	if err != nil {
		t.Fatalf("RSS: %v", err)
	}

	var doc rssDoc
	if err := xml.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("output is not valid XML: %v\n%s", err, out)
	}
	if doc.Channel.Title != "Bucharest events" {
		t.Errorf("channel title = %q", doc.Channel.Title)
	}
	if len(doc.Channel.Items) != 2 {
		t.Fatalf("got %d items, want 2", len(doc.Channel.Items))
	}
	if doc.Channel.Items[0].GUID != "new" {
		t.Errorf("first item GUID = %q, want newest (\"new\")", doc.Channel.Items[0].GUID)
	}
}

func TestRSSRejectsEmptyID(t *testing.T) {
	_, err := RSS("t", "https://example.com", "d", []event.Event{{Title: "no id"}})
	if err == nil {
		t.Fatal("expected error for event without ID")
	}
}

func TestUpcomingFiltersByWindowAndSorts(t *testing.T) {
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	evs := []event.Event{
		{ID: "late", Start: now.AddDate(0, 0, 50)},
		{ID: "past", Start: now.AddDate(0, 0, -1)},
		{ID: "beyond", Start: now.AddDate(0, 0, 90)},
		{ID: "nostart"},
		{ID: "soon", Start: now.AddDate(0, 0, 2)},
	}

	got := Upcoming(evs, now, 60*24*time.Hour)
	if len(got) != 2 {
		t.Fatalf("got %d events, want 2", len(got))
	}
	if got[0].ID != "soon" || got[1].ID != "late" {
		t.Errorf("order = [%s %s], want [soon late]", got[0].ID, got[1].ID)
	}
}

func TestUpcomingKeepsRunningEventsFirst(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	evs := []event.Event{
		{ID: "soon", Start: now.Add(2 * time.Hour)},
		{ID: "closes-march", Start: now.AddDate(0, -2, 0), End: now.AddDate(0, 3, 0)},
		{ID: "closes-friday", Start: now.AddDate(0, -1, 0), End: now.AddDate(0, 0, 2)},
		{ID: "closed", Start: now.AddDate(0, -2, 0), End: now.AddDate(0, 0, -1)},
		{ID: "started-no-end", Start: now.Add(-time.Hour)},
	}
	got := Upcoming(evs, now, 60*24*time.Hour)
	var ids []string
	for _, e := range got {
		ids = append(ids, e.ID)
	}
	if want := "closes-friday closes-march soon"; strings.Join(ids, " ") != want {
		t.Errorf("Upcoming = %v, want %s", ids, want)
	}
}

func TestWhenText(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, Bucharest)
	running := event.Event{
		Start: time.Date(2026, 10, 24, 0, 0, 0, 0, Bucharest),
		End:   time.Date(2027, 3, 14, 23, 59, 59, 0, Bucharest),
	}
	if got := WhenText(running, now); got != "Until Sun 14 Mar 2027" {
		t.Errorf("running: %q", got)
	}
	later := event.Event{Start: time.Date(2026, 12, 20, 19, 0, 0, 0, Bucharest)}
	if got := WhenText(later, now); got != "Sun 20 Dec 2026, 19:00" {
		t.Errorf("upcoming: %q", got)
	}
}

func TestFormatWhen(t *testing.T) {
	bucharestDay := func(h, m int) time.Time {
		return time.Date(2026, 12, 20, h, m, 0, 0, Bucharest)
	}
	cases := []struct {
		name       string
		start, end time.Time
		want       string
	}{
		{"date only, no end", bucharestDay(0, 0), time.Time{}, "Sun 20 Dec 2026"},
		{"date only, same-day end", bucharestDay(0, 0), bucharestDay(0, 0), "Sun 20 Dec 2026"},
		{"timed, no end", bucharestDay(19, 0), time.Time{}, "Sun 20 Dec 2026, 19:00"},
		{"timed, same-day end", bucharestDay(19, 0), bucharestDay(21, 30), "Sun 20 Dec 2026, 19:00 – 21:30"},
		{"timed, next-day end", bucharestDay(22, 0), bucharestDay(3, 0).AddDate(0, 0, 1), "Sun 20 Dec 2026, 22:00 – Mon 21 Dec 2026, 03:00"},
	}
	for _, c := range cases {
		if got := FormatWhen(c.start, c.end); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestRSSIncludesImageEnclosure(t *testing.T) {
	withImg := event.Event{ID: "a", Title: "With", URL: "https://x.test/a", Image: "https://img.test/p.png", FirstSeen: time.Unix(1, 0)}
	noImg := event.Event{ID: "b", Title: "Without", URL: "https://x.test/b", FirstSeen: time.Unix(2, 0)}
	out, err := RSS("t", "https://x.test", "d", []event.Event{withImg, noImg})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `<enclosure url="https://img.test/p.png" length="0" type="image/png"`) {
		t.Errorf("image enclosure missing or wrong type:\n%s", out)
	}
	if strings.Count(out, "<enclosure") != 1 {
		t.Errorf("want exactly one enclosure, got:\n%s", out)
	}
}
