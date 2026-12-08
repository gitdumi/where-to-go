package sites

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// detailPage returns an event page with schema.org Event markup in the given city.
func detailPage(name, path, locality string) string {
	return fmt.Sprintf(`<html><head><script type="application/ld+json">{
		"@context":"https://schema.org","@type":"Event","name":%q,
		"url":%q,"startDate":"2026-12-19T19:30:00+02:00","endDate":"2026-12-19",
		"location":{"@type":"Place","name":"Sala Palatului","address":{"@type":"PostalAddress","addressLocality":%q,"streetAddress":"Str. X"}},
		"offers":{"@type":"Offer","price":"191.41","priceCurrency":"RON"},
		"image":["https://img.example/a.jpg"],"description":"<p>Live <b>show</b></p>"
	}</script></head><body></body></html>`, name, "https://example.test"+path, locality)
}

// fakeSite serves pages by path and counts hits per path.
type fakeSite struct {
	mu    sync.Mutex
	hits  map[string]int
	pages map[string]string
}

func newFakeSite(t *testing.T, pages map[string]string) (*httptest.Server, *fakeSite) {
	t.Helper()
	fs := &fakeSite{hits: map[string]int{}, pages: pages}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		fs.hits[r.URL.Path]++
		fs.mu.Unlock()
		body, ok := fs.pages[r.URL.Path+"?"+r.URL.RawQuery]
		if !ok {
			body, ok = fs.pages[r.URL.Path]
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, fs
}

func (f *fakeSite) hitCount(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[path]
}

func fastSite(s *site) *site {
	s.gap = 0
	return s
}

func TestEventbookFetchesBucharestOnlyAndCaches(t *testing.T) {
	feed := `"Soldatul","desc","","15","film","https://eventbook.ro/film/bilete-a?p=1","img","1","0","","1"
"Other","desc","","15","film","https://eventbook.ro/film/bilete-b?p=2","img","2","0","","1"
"Dup","desc","","15","film","https://eventbook.ro/film/bilete-a?p=1","img","1","0","","1"`
	srv, fs := newFakeSite(t, map[string]string{
		"/feed/":         feed,
		"/film/bilete-a": detailPage("Soldatul", "/film/bilete-a?p=1", "București"),
		"/film/bilete-b": detailPage("Other", "/film/bilete-b?p=2", "Botoșani"),
	})

	s := fastSite(NewEventbook("eventbook", srv.URL, nil))
	evs, err := s.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(evs) != 1 || evs[0].Title != "Soldatul" {
		t.Fatalf("want only the Bucharest event, got %+v", evs)
	}
	if evs[0].Price != "191.41 RON" || evs[0].Venue != "Sala Palatului" || evs[0].Source != "eventbook" {
		t.Errorf("fields: price=%q venue=%q source=%q", evs[0].Price, evs[0].Venue, evs[0].Source)
	}
	if evs[0].Start.IsZero() {
		t.Error("start not parsed")
	}
	if len(evs[0].Tags) != 1 || evs[0].Tags[0] != "film" {
		t.Errorf("tags = %v, want the URL section [film]", evs[0].Tags)
	}

	// A second run must not refetch cached pages.
	before := fs.hitCount("/film/bilete-a") + fs.hitCount("/film/bilete-b")
	if _, err := s.Fetch(context.Background()); err != nil {
		t.Fatalf("second Fetch: %v", err)
	}
	after := fs.hitCount("/film/bilete-a") + fs.hitCount("/film/bilete-b")
	if after != before {
		t.Errorf("cached pages were refetched: %d new hits", after-before)
	}
}

func TestIabiletPagesListingAndSkipsVenues(t *testing.T) {
	page1 := `<a href="/bilete-venue-sala-palatului-9/">venue</a>
		<a href="/bilete-kovacs-la-sala-1/?ica_source=x">Kovacs</a>
		<a href="/bilete-concert-cluj-2/">Cluj</a>`
	srv, _ := newFakeSite(t, map[string]string{
		"/bilete-concerte":          page1,
		"/bilete-concerte?page=2":   `<a href="/bilete-kovacs-la-sala-1/">again</a>`,
		"/bilete-kovacs-la-sala-1/": detailPage("Kovacs la Sala", "/bilete-kovacs-la-sala-1/", "Bucuresti"),
		"/bilete-concert-cluj-2/":   detailPage("Concert Cluj", "/bilete-concert-cluj-2/", "Cluj-Napoca"),
	})

	s := fastSite(NewIabilet("iabilet", srv.URL+"/bilete-concerte", nil))
	evs, err := s.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(evs) != 1 || evs[0].Title != "Kovacs la Sala" {
		t.Fatalf("want one Bucharest event, got %+v", evs)
	}
}

func TestDiscoveryFailureIsReported(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	if _, err := fastSite(NewEventbook("eventbook", srv.URL, nil)).Fetch(context.Background()); err == nil {
		t.Fatal("expected an error when the feed is missing")
	}
}

func TestBrokenDetailPageIsSkipped(t *testing.T) {
	srv, _ := newFakeSite(t, map[string]string{
		"/feed/":            `"x","y","","1","film","https://eventbook.ro/film/bilete-gone?p=5","i","5","0","","1"`,
		"/film/bilete-gone": "no markup here",
	})
	evs, err := fastSite(NewEventbook("eventbook", srv.URL, nil)).Fetch(context.Background())
	if err != nil || len(evs) != 0 {
		t.Fatalf("broken page should be skipped: evs=%d err=%v", len(evs), err)
	}
}

func TestInBucharest(t *testing.T) {
	cases := []struct {
		locality, street string
		want             bool
	}{
		{"București", "", true},
		{"Bucuresti", "", true},
		{"Bucharest", "", true},
		{"Cluj-Napoca", "", false},
		{"", "Str. Unirii 4, București", true},
		{"", "", false},
	}
	for _, c := range cases {
		if got := inBucharest(c.locality, c.street); got != c.want {
			t.Errorf("inBucharest(%q,%q) = %v, want %v", c.locality, c.street, got, c.want)
		}
	}
}

func TestParseEventTime(t *testing.T) {
	got, ok := parseEventTime("2026-12-19T19:30:00+02:00")
	if !ok || !got.Equal(time.Date(2026, 12, 19, 17, 30, 0, 0, time.UTC)) {
		t.Errorf("RFC3339 = %v ok=%v", got, ok)
	}
	day, ok := parseEventTime("2026-12-19")
	if !ok || day.UTC().Hour() != 22 {
		t.Errorf("date-only should be Bucharest midnight, got %v", day.UTC())
	}
}

// TestLiveDiscovery checks that both sites still expose event links. It only
// runs discovery, not detail fetches, so it stays quick. Run with LIVE=1.
func TestLiveDiscovery(t *testing.T) {
	if testing.Short() || !liveEnabled() {
		t.Skip("set LIVE=1 to run against live sites")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	eb := fastSite(NewEventbook("eventbook", "https://eventbook.ro", nil))
	ebURLs, err := discoverEventbook(ctx, eb)
	if err != nil || len(ebURLs) == 0 {
		t.Errorf("eventbook discovery: %d urls, err=%v", len(ebURLs), err)
	}

	ia := fastSite(NewIabilet("iabilet", "https://www.iabilet.ro/bilete-concerte", nil))
	iaURLs, err := discoverIabilet(ctx, ia)
	if err != nil || len(iaURLs) == 0 {
		t.Errorf("iabilet discovery: %d urls, err=%v", len(iaURLs), err)
	}
	t.Logf("eventbook: %d event urls, iabilet: %d event urls", len(ebURLs), len(iaURLs))
}

func liveEnabled() bool { return os.Getenv("LIVE") == "1" }

func TestEventbookSection(t *testing.T) {
	for in, want := range map[string]string{
		"https://eventbook.ro/film/bilete-naza?p=1":  "film",
		"https://eventbook.ro/theater/bilete-x?p=2":  "theater",
		"https://eventbook.ro/other/bilete-y?p=3":    "",
		"https://eventbook.ro/bilete-no-section?p=4": "",
		"https://eventbook.ro/film/":                 "",
	} {
		got := strings.Join(eventbookSection(in), ",")
		if got != want {
			t.Errorf("eventbookSection(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIabiletHasNoSectionTags(t *testing.T) {
	if NewIabilet("iabilet", "https://www.iabilet.ro/bilete-concerte", nil).tags != nil {
		t.Error("iabilet URLs have no section, so it should not tag events")
	}
}

func TestInnerDiv(t *testing.T) {
	page := []byte(`<div class="nav">menu</div>
<div class="col-12 event-info-text text-left"><h1>Naza</h1><div class="credits"><div>Director: X</div></div><p>Synopsis.</p></div>
<div class="footer">footer</div>`)
	got := innerDiv(page, divWithClass("event-info-text"))
	if !strings.Contains(got, "Director: X") || !strings.Contains(got, "Synopsis.") || strings.Contains(got, "footer") {
		t.Errorf("innerDiv = %q, want the whole element and nothing after it", got)
	}
	if innerDiv(page, divWithClass("event-info")) != "" {
		t.Error("a class must match whole, not as a prefix of another class")
	}
	if innerDiv([]byte(`<div class="event-detail"><div>never closed`), divWithClass("event-detail")) != "" {
		t.Error("unbalanced markup should give nothing")
	}
}

func TestFullDescriptionReplacesShortOne(t *testing.T) {
	short := detailPage("Naza", "/film/bilete-naza?p=1", "București") // schema.org description: "Live show"
	full := strings.Replace(short, "<body></body>", `<body>
		<div class="event-info-text"><h2>Naza</h2><div>Director: Yuval Abraham</div>
		<script>var tracking = 1;</script>
		<p>Filmat noaptea, pe acoperișurile clădirilor din Tel Aviv.</p></div></body>`, 1)
	srv, _ := newFakeSite(t, map[string]string{
		"/feed/":            `"Naza","d","","15","film","https://eventbook.ro/film/bilete-naza?p=1","i","1","0","","1"`,
		"/film/bilete-naza": full,
	})
	evs, err := fastSite(NewEventbook("eventbook", srv.URL, nil)).Fetch(context.Background())
	if err != nil || len(evs) != 1 {
		t.Fatalf("Fetch: %v, %d events", err, len(evs))
	}
	d := evs[0].Description
	if !strings.Contains(d, "Director: Yuval Abraham") || !strings.Contains(d, "acoperișurile") {
		t.Errorf("description = %q, want the page's full text", d)
	}
	if strings.Contains(d, "tracking") {
		t.Errorf("script text leaked into the description: %q", d)
	}
}

func TestShortDescriptionKeptWithoutBlock(t *testing.T) {
	srv, _ := newFakeSite(t, map[string]string{
		"/feed/":         `"A","d","","15","film","https://eventbook.ro/film/bilete-a?p=1","i","1","0","","1"`,
		"/film/bilete-a": detailPage("A", "/film/bilete-a?p=1", "București"),
	})
	evs, err := fastSite(NewEventbook("eventbook", srv.URL, nil)).Fetch(context.Background())
	if err != nil || len(evs) != 1 || evs[0].Description != "Live show" {
		t.Fatalf("want the schema.org description when the page has no block: %v %+v", err, evs)
	}
}
