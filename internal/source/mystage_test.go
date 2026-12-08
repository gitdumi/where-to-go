package source

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// mystageFixture returns one feed item in the shape mySTAGE publishes.
func mystageFixture(title, desc, link, city, dateLabel, venue, price string) string {
	return fmt.Sprintf(`<item>
      <g:id>event-1</g:id>
      <g:title>%s</g:title>
      <g:description>%s</g:description>
      <g:link>%s</g:link>
      <g:image_link>https://img.example/a.png</g:image_link>
      <g:price>%s</g:price>
      <g:product_type>Event Tickets &gt; Theatre &gt; Live Performance</g:product_type>
      <g:custom_label_0>%s</g:custom_label_0>
      <g:custom_label_1>Some Organizer</g:custom_label_1>
      <g:custom_label_2>%s</g:custom_label_2>
      <g:custom_label_3>%s</g:custom_label_3>
    </item>`, title, desc, link, price, city, dateLabel, venue)
}

func mystageXML(items ...string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:g="http://base.google.com/ns/1.0"><channel>
<title>mySTAGE - Bilete Spectacole</title>` + strings.Join(items, "\n") + `</channel></rss>`
}

// mystageNow is the reference time for year inference: Tuesday 8 December 2026.
var mystageNow = time.Date(2026, 12, 8, 10, 0, 0, 0, bucharest)

func TestParseMystage(t *testing.T) {
	feed := mystageXML(
		mystageFixture("ROSTO - 9 Decembrie",
			"Bilete pentru ROSTO la Teatrul ACT, Bucuresti. Data: Miercuri, 9 Decembrie La 19:30.",
			"https://www.mystage.ro/bilete/rosto-2737/date/44596", "Bucuresti", "9 Decembrie", "Teatrul ACT", "93.65 RON"),
		// January has passed this year, so this is January 2027 (a Sunday).
		mystageFixture("Antigona - 10 Ianuarie",
			"Bilete pentru Antigona la Teatrul UNTEATRU, Bucuresti. Data: Duminică, 10 Ianuarie La 20:00.",
			"/bilete/antigona-1/date/2", "București", "10 Ianuarie", "Teatrul UNTEATRU", "0.00 RON"),
		// Outside Bucharest: skipped.
		mystageFixture("Panică - 9 Decembrie", "Data: Miercuri, 9 Decembrie La 19:00.",
			"https://www.mystage.ro/bilete/panica-3/date/4", "Brasov", "9 Decembrie", "Teatrul Sica", "50.00 RON"),
		mystageFixture("Bug - 9 Decembrie", "Data: Miercuri, 9 Decembrie La 19:00.",
			"https://www.mystage.ro/bilete/bug-5/date/6", "Popești Leordeni", "9 Decembrie", "Sala X", "50.00 RON"),
		// No readable date: skipped.
		mystageFixture("Fără dată", "Bilete pentru ceva.",
			"https://www.mystage.ro/bilete/x-7/date/8", "Bucuresti", "", "Teatrul Y", "40.00 RON"),
	)

	evs, err := parseMystage([]byte(feed), "mystage", "https://www.mystage.ro/feeds/google-products.xml", mystageNow)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(evs) != 2 {
		t.Fatalf("got %d events, want the 2 Bucharest ones with dates: %+v", len(evs), evs)
	}

	rosto := evs[0]
	if rosto.Title != "ROSTO" {
		t.Errorf("title = %q, want the date suffix removed", rosto.Title)
	}
	if want := time.Date(2026, 12, 9, 19, 30, 0, 0, bucharest); !rosto.Start.Equal(want) {
		t.Errorf("start = %v, want %v", rosto.Start, want)
	}
	if rosto.Venue != "Teatrul ACT" || rosto.Price != "93.65 RON" || rosto.Source != "mystage" {
		t.Errorf("fields: venue=%q price=%q source=%q", rosto.Venue, rosto.Price, rosto.Source)
	}
	if strings.Join(rosto.Tags, ",") != "theatre" {
		t.Errorf("tags = %v", rosto.Tags)
	}
	if rosto.ID == "" || rosto.Image != "https://img.example/a.png" {
		t.Errorf("id=%q image=%q", rosto.ID, rosto.Image)
	}

	antigona := evs[1]
	if want := time.Date(2027, 1, 10, 20, 0, 0, 0, bucharest); !antigona.Start.Equal(want) {
		t.Errorf("start = %v, want %v (next year)", antigona.Start, want)
	}
	if antigona.URL != "https://www.mystage.ro/bilete/antigona-1/date/2" {
		t.Errorf("relative link not resolved: %q", antigona.URL)
	}
	if antigona.Price != "free" {
		t.Errorf("price = %q, want free", antigona.Price)
	}
}

func TestMystageStart(t *testing.T) {
	cases := []struct {
		name, desc, label string
		want              time.Time
		ok                bool
	}{
		{"tonight's show is kept", "Data: Marți, 8 Decembrie La 19:00.", "",
			time.Date(2026, 12, 8, 19, 0, 0, 0, bucharest), true},
		{"date label only, no time", "Bilete.", "14 Decembrie",
			time.Date(2026, 12, 14, 0, 0, 0, 0, bucharest), true},
		{"explicit year wins", "Data: Sâmbătă, 10 Ianuarie 2026 La 18:00.", "",
			time.Date(2026, 1, 10, 18, 0, 0, 0, bucharest), true},
		{"weekday without diacritics", "Data: Duminica, 10 Ianuarie La 11:00.", "",
			time.Date(2027, 1, 10, 11, 0, 0, 0, bucharest), true},
		{"unknown month", "Data: Luni, 3 Brumărel La 19:00.", "", time.Time{}, false},
		{"nothing to read", "Bilete.", "", time.Time{}, false},
	}
	for _, c := range cases {
		got, ok := mystageStart(c.desc, c.label, mystageNow)
		if ok != c.ok || !got.Equal(c.want) {
			t.Errorf("%s: got %v %v, want %v %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestMystageFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		fmt.Fprint(w, mystageXML(mystageFixture("ROSTO - 9 Decembrie",
			"Data: Miercuri, 9 Decembrie La 19:30.", "/bilete/rosto-2737/date/44596",
			"Bucuresti", "9 Decembrie", "Teatrul ACT", "93.65 RON")))
	}))
	defer srv.Close()

	s := NewMystage("mystage", srv.URL+"/feeds/google-products.xml").(mystageSource)
	s.now = func() time.Time { return mystageNow }
	evs, err := s.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(evs) != 1 || evs[0].URL != srv.URL+"/bilete/rosto-2737/date/44596" {
		t.Fatalf("got %+v", evs)
	}
}

func TestMystageHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	if _, err := NewMystage("mystage", srv.URL).Fetch(context.Background()); err == nil {
		t.Error("want an error for HTTP 404")
	}
}

func TestMystageTitle(t *testing.T) {
	cases := map[string]string{
		"ROSTO - 9 Decembrie":               "ROSTO",
		"Antigona - 10 Ianuarie 2027":       "Antigona",
		"Cehov - 3 surori":                  "Cehov - 3 surori",
		"Cehov - 3 surori - 12 Februarie":   "Cehov - 3 surori",
		"Stand-up - 7 Păcate":               "Stand-up - 7 Păcate",
		"Revelion la Teatru - 31 decembrie": "Revelion la Teatru",
		"Fără dată":                         "Fără dată",
	}
	for in, want := range cases {
		if got := mystageTitle(in); got != want {
			t.Errorf("mystageTitle(%q) = %q, want %q", in, got, want)
		}
	}
}
