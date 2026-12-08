package filter

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"where-to-go/internal/config"
	"where-to-go/internal/event"
	"where-to-go/internal/feed"
)

func testConfig(t *testing.T) *config.Config {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	body := `
sources:
  - name: meetup
    url: https://example.com/
    enabled: true
  - name: eventbrite
    url: https://example.org/
    enabled: true
categories:
  music: [jazz]
  art: [photo]
`
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	return cfg
}

// Saturday 12 Dec 2026, 10:00 in Bucharest.
var saturdayMorning = time.Date(2026, 12, 12, 10, 0, 0, 0, feed.Bucharest)

func TestParseDropsUnknownValues(t *testing.T) {
	cfg := testConfig(t)
	v := url.Values{"cat": {"music", "sport", "music"}, "when": {"someday"}, "source": {" meetup "}, "q": {" jazz "}}
	q := Parse(v, cfg)

	if len(q.Categories) != 1 || q.Categories[0] != "music" {
		t.Errorf("categories = %v, want [music]", q.Categories)
	}
	if q.When != "" {
		t.Errorf("when = %q, want empty", q.When)
	}
	if q.Source != "meetup" || q.Text != "jazz" {
		t.Errorf("source/text = %q/%q", q.Source, q.Text)
	}
}

func TestValuesRoundTrip(t *testing.T) {
	cfg := testConfig(t)
	in := Query{Categories: []string{"music", "art"}, Source: "meetup", When: "week", Text: "live"}
	out := Parse(in.Values(), cfg)

	if len(out.Categories) != 2 || out.Source != in.Source || out.When != in.When || out.Text != in.Text {
		t.Errorf("round trip: %+v -> %+v", in, out)
	}
}

func TestMatch(t *testing.T) {
	cfg := testConfig(t)
	jazz := event.Event{Title: "Jazz night", Source: "meetup", Start: saturdayMorning.Add(4 * time.Hour), Venue: "Control"}
	photo := event.Event{Title: "Photo show", Source: "eventbrite", Start: saturdayMorning.Add(4 * time.Hour)}
	teatru := event.Event{Title: "Orgiile Otiliei", Source: "meetup", Start: saturdayMorning.Add(4 * time.Hour),
		Venue: "Teatrul Infinit", Description: "Un spectacol despre muzică și ŞTIINŢĂ.\n\nRegia: Ana Pop"}

	cases := []struct {
		name  string
		q     Query
		event event.Event
		want  bool
	}{
		{"empty query matches", Query{}, jazz, true},
		{"category hit", Query{Categories: []string{"music"}}, jazz, true},
		{"category miss", Query{Categories: []string{"music"}}, photo, false},
		{"categories are OR", Query{Categories: []string{"music", "art"}}, photo, true},
		{"source hit", Query{Source: "meetup"}, jazz, true},
		{"source miss", Query{Source: "meetup"}, photo, false},
		{"text matches venue, case-insensitive", Query{Text: "CONTROL"}, jazz, true},
		{"text miss", Query{Text: "karaoke"}, jazz, false},
		{"text matches description", Query{Text: "spectacol"}, teatru, true},
		{"plain query finds accented text", Query{Text: "muzica"}, teatru, true},
		{"accented query finds it too", Query{Text: "MUZICĂ"}, teatru, true},
		{"cedilla letters fold as well", Query{Text: "stiinta"}, teatru, true},
		{"accented query finds plain text", Query{Text: "teatrul înfinit"}, teatru, true},
		{"phrase matches across a line break", Query{Text: "știință. regia"}, teatru, true},
		{"filters combine with AND", Query{Categories: []string{"art"}, Source: "meetup"}, photo, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.q.Match(cfg, c.event, saturdayMorning); got != c.want {
				t.Errorf("Match = %v, want %v", got, c.want)
			}
		})
	}
}

func TestWhenWindows(t *testing.T) {
	cfg := testConfig(t)
	at := func(day, hour int) event.Event {
		return event.Event{Title: "jazz", Start: time.Date(2026, 12, day, hour, 0, 0, 0, feed.Bucharest)}
	}
	exhibition := func(from, to int) event.Event {
		return event.Event{Title: "expo",
			Start: time.Date(2026, 12, from, 0, 0, 0, 0, feed.Bucharest),
			End:   time.Date(2026, 12, to, 23, 59, 59, 0, feed.Bucharest)}
	}
	cases := []struct {
		when  string
		event event.Event
		want  bool
	}{
		{"today", at(12, 20), true},
		{"today", at(13, 9), false},
		{"weekend", at(12, 19), true},  // Saturday
		{"weekend", at(13, 20), true},  // Sunday
		{"weekend", at(11, 20), false}, // Friday
		{"weekend", at(14, 9), false},  // Monday
		{"week", at(19, 9), true},      // before the same time next week
		{"week", at(19, 12), false},
		{"week", at(20, 12), false},
		{"30days", at(12, 20), true},
		{"30days", at(31, 20), true},  // still within 30 days of Saturday morning
		{"30days", at(11, 20), false}, // before now
		// An exhibition running from the 1st to the 31st overlaps every window.
		{"today", exhibition(1, 31), true},
		{"weekend", exhibition(1, 31), true},
		// One that closed on Friday overlaps none of them.
		{"weekend", exhibition(1, 11), false},
		// One that opens on Sunday counts for the weekend but not for today.
		{"weekend", exhibition(13, 31), true},
		{"today", exhibition(13, 31), false},
		// Ends exactly when the weekend starts: not on at the weekend.
		{"weekend", event.Event{Title: "late", Start: time.Date(2026, 12, 11, 20, 0, 0, 0, feed.Bucharest),
			End: time.Date(2026, 12, 12, 0, 0, 0, 0, feed.Bucharest)}, false},
	}
	for _, c := range cases {
		q := Query{When: c.when}
		if got := q.Match(cfg, c.event, saturdayMorning); got != c.want {
			t.Errorf("when=%s %v: got %v, want %v", c.when, c.event.Start, got, c.want)
		}
	}
}

func TestVenueFilter(t *testing.T) {
	cfg := testConfig(t)
	jazz := event.Event{Title: "Jazz night", Source: "meetup", Venue: "Control Club", Start: saturdayMorning.Add(4 * time.Hour)}
	q := Query{Venue: "control club"} // case-insensitive
	if !q.Match(cfg, jazz, saturdayMorning) {
		t.Error("venue should match case-insensitively")
	}
	if (Query{Venue: "Quantic"}).Match(cfg, jazz, saturdayMorning) {
		t.Error("different venue should not match")
	}
	parsed := Parse(url.Values{"venue": {" Quantic "}}, cfg)
	if parsed.Venue != "Quantic" || parsed.Values().Get("venue") != "Quantic" {
		t.Errorf("venue round trip: %+v", parsed)
	}
}
