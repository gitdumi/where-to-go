package source

import (
	"testing"
	"time"
)

const samplePage = `<html><head>
<script type="application/ld+json">{"@type":"Organization","name":"Meetup"}</script>
<script type="application/ld+json">[
  {"@context":"https://schema.org","@type":"Event","name":"Jazz Night",
   "url":"https://www.meetup.com/x/events/1/","startDate":"2026-12-15T17:30:00.000Z",
   "endDate":"2026-12-15T20:30:00.000Z",
   "location":{"@type":"Place","name":"Control Club"},
   "image":"/images/a.webp",
   "description":"<p>Live <b>jazz</b></p>"}
]</script>
<script type="application/ld+json">{"@type":"MusicEvent","name":"Single Event",
  "url":"/e/2","startDate":"2026-12-07",
  "location":{"@type":"Place","name":"Arenele Romane","address":{"streetAddress":"Str. X"}},
  "offers":{"@type":"Offer","price":50,"priceCurrency":"RON"}}</script>
<script type="application/ld+json">{"@type":"ItemList","itemListElement":[
  {"@type":"ListItem","position":1,"item":{"@type":"Event","name":"Listed Event",
    "url":"https://www.eventbrite.com/e/listed","startDate":"2026-12-17",
    "offers":[{"@type":"Offer","price":"0"}]}}
]}</script>
<script type="application/ld+json">{this is not json</script>
<script type="application/ld+json">{"@type":"Event","name":"No URL here"}</script>
</head></html>`

func TestParseJSONLD(t *testing.T) {
	evs, err := ParseJSONLD([]byte(samplePage), "test", "https://example.com/list")
	if err != nil {
		t.Fatalf("ParseJSONLD: %v", err)
	}
	if len(evs) != 3 {
		t.Fatalf("got %d events, want 3: %+v", len(evs), evs)
	}

	jazz := evs[0]
	if jazz.Title != "Jazz Night" || jazz.Venue != "Control Club" {
		t.Errorf("jazz = %+v", jazz)
	}
	if jazz.Description != "Live jazz" {
		t.Errorf("description not stripped: %q", jazz.Description)
	}
	if jazz.Image != "https://example.com/images/a.webp" {
		t.Errorf("image not resolved against base: %q", jazz.Image)
	}
	if !jazz.Start.Equal(time.Date(2026, 12, 15, 17, 30, 0, 0, time.UTC)) {
		t.Errorf("start = %v", jazz.Start)
	}
	if jazz.ID == "" || jazz.Source != "test" {
		t.Errorf("ID/Source not set: %+v", jazz)
	}

	single := evs[1]
	if single.URL != "https://example.com/e/2" {
		t.Errorf("relative URL not resolved: %q", single.URL)
	}
	if single.Price != "50 RON" || single.Venue != "Arenele Romane" {
		t.Errorf("price/venue = %q / %q", single.Price, single.Venue)
	}
	// Date-only is read as Bucharest midnight (UTC+2 in December).
	if got := single.Start.UTC(); got.Hour() != 22 || got.Day() != 6 {
		t.Errorf("date-only start UTC = %v, want 2026-12-06 22:00", got)
	}

	listed := evs[2]
	if listed.Price != "free" {
		t.Errorf("price for 0 = %q, want free", listed.Price)
	}
}

func TestEventIDsStableAcrossParses(t *testing.T) {
	a, _ := ParseJSONLD([]byte(samplePage), "test", "https://example.com/list")
	b, _ := ParseJSONLD([]byte(samplePage), "test", "https://example.com/list")
	for i := range a {
		if a[i].ID != b[i].ID {
			t.Fatalf("event %d ID changed between parses", i)
		}
	}
}

func TestTitleEntitiesDecoded(t *testing.T) {
	page := `<script type="application/ld+json">{"@type":"Event","name":"Costel Biju &amp; Orchestra &quot;LIVE&quot;","url":"https://x.example/e","location":{"@type":"Place","name":"Berăria &amp; Co"}}</script>`
	evs, err := ParseJSONLD([]byte(page), "t", "https://x.example/")
	if err != nil || len(evs) != 1 {
		t.Fatalf("parse: %v, %d events", err, len(evs))
	}
	if evs[0].Title != `Costel Biju & Orchestra "LIVE"` {
		t.Errorf("title = %q", evs[0].Title)
	}
	if evs[0].Venue != "Berăria & Co" {
		t.Errorf("venue = %q", evs[0].Venue)
	}
}
