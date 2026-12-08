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

	"where-to-go/internal/event"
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

// zsnPage returns a Zile și Nopți exhibition page: one ExhibitionEvent per
// opening day, as the site publishes them.
func zsnPage(name, path, locality, desc string, days ...string) string {
	var objs []string
	for _, d := range days {
		objs = append(objs, fmt.Sprintf(`{"@type":"ExhibitionEvent","name":%q,"url":%q,
			"startDate":"%sT14:00:00+02:00","endDate":"%sT19:00:00+02:00",
			"location":{"@type":"Place","name":"Galeria Madrigal","address":{"@type":"PostalAddress",
			"streetAddress":"Aleea Dealul Mitropoliei nr. 11","addressLocality":%q}},
			"image":["https://zilesinopti.ro/wp-content/uploads/a.jpg"],"description":%q}`,
			name, "https://example.test"+path, d, d, locality, desc))
	}
	return `<html><head><script type="application/ld+json">{"@type":"BreadcrumbList"}</script>
<script type="application/ld+json">[` + strings.Join(objs, ",") + `]</script></head><body></body></html>`
}

func TestZileSiNopti(t *testing.T) {
	program := `<a href="https://zilesinopti.ro/bucuresti/">București</a>
		<a href="/evenimente/madrigal/">Madrigal</a>
		<a href="/evenimente/no-range/">No range</a>
		<a href="/evenimente/cluj-show/">Cluj</a>
		<a href="/evenimente/madrigal/">Madrigal again</a>`
	srv, fs := newFakeSite(t, map[string]string{
		"/program-expozitii-bucuresti/": program,
		"/evenimente/madrigal/": zsnPage("Brâncuși, Picasso la Galeria Madrigal", "/evenimente/madrigal/", "Bucureşti",
			"3 decembrie 2026 - 17 ianuarie 2027 | Galeria Madrigal | 500 de ani de creație europeană",
			"2026-12-08", "2026-12-09", "2026-12-10"),
		"/evenimente/no-range/": zsnPage("Fără interval", "/evenimente/no-range/", "București",
			"O expoziție de grafică.", "2026-12-12", "2026-12-08", "2026-12-20"),
		"/evenimente/cluj-show/": zsnPage("Cluj show", "/evenimente/cluj-show/", "Cluj-Napoca",
			"1 - 20 decembrie 2026", "2026-12-08"),
	})

	s := fastSite(NewZileSiNopti("zilesinopti", srv.URL+"/program-expozitii-bucuresti/", nil))
	evs, err := s.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got := fs.hitCount("/program-expozitii-bucuresti/"); got != zsnDays {
		t.Errorf("program pages fetched: %d, want %d (a week)", got, zsnDays)
	}
	if len(evs) != 2 {
		t.Fatalf("got %d events, want the 2 in Bucharest: %+v", len(evs), evs)
	}
	bucharest, _ := time.LoadLocation("Europe/Bucharest")
	byTitle := map[string]event.Event{}
	for _, e := range evs {
		byTitle[e.Title] = e
	}

	m := byTitle["Brâncuși, Picasso la Galeria Madrigal"]
	if !m.Start.Equal(time.Date(2026, 12, 3, 0, 0, 0, 0, bucharest)) || !m.End.Equal(time.Date(2027, 1, 17, 23, 59, 59, 0, bucharest)) {
		t.Errorf("range from the description: %v – %v", m.Start, m.End)
	}
	if strings.Join(m.Tags, ",") != "exhibition" || m.Venue != "Galeria Madrigal" {
		t.Errorf("tags=%v venue=%q", m.Tags, m.Venue)
	}

	n := byTitle["Fără interval"]
	if !n.Start.Equal(time.Date(2026, 12, 8, 0, 0, 0, 0, bucharest)) || !n.End.Equal(time.Date(2026, 12, 20, 23, 59, 59, 0, bucharest)) {
		t.Errorf("range from the opening days: %v – %v", n.Start, n.End)
	}
}

// TestLiveZileSiNopti reads the real exhibition program and one exhibition
// page. Run with LIVE=1.
func TestLiveZileSiNopti(t *testing.T) {
	if testing.Short() || !liveEnabled() {
		t.Skip("set LIVE=1 to run against live sites")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	s := NewZileSiNopti("zilesinopti", "https://zilesinopti.ro/program-expozitii-bucuresti/", nil)
	urls, err := discoverZileSiNopti(ctx, s)
	if err != nil || len(urls) == 0 {
		t.Fatalf("discovery: %d urls, err=%v", len(urls), err)
	}
	t.Logf("zilesinopti: %d exhibition pages in a week of program", len(urls))
	ev, locality, _, err := s.fetchDetail(ctx, urls[0])
	if err != nil {
		t.Fatalf("detail %s: %v", urls[0], err)
	}
	t.Logf("  %s – %s | %s | %s | %s | tags %v", ev.Start.Format("2006-01-02"), ev.End.Format("2006-01-02"), ev.Title, ev.Venue, locality, ev.Tags)
}

func TestZileSiNoptiIgnoresOtherEventsOnThePage(t *testing.T) {
	// A concert page that also carries a recommended exhibition's data.
	concert := `<html><head><script type="application/ld+json">[
		{"@type":"MusicEvent","name":"Concert X","url":"https://example.test/evenimente/concert-x/",
		 "startDate":"2026-12-12T20:00:00+02:00",
		 "location":{"@type":"Place","name":"Sala Radio","address":{"addressLocality":"București"}},
		 "description":"Un concert, 12 decembrie 2026."},
		{"@type":"ExhibitionEvent","name":"Altă expoziție","startDate":"2026-11-01T14:00:00+02:00",
		 "endDate":"2027-02-01T19:00:00+02:00"}
	]</script></head><body></body></html>`
	srv, _ := newFakeSite(t, map[string]string{
		"/program-expozitii-bucuresti/": `<a href='/evenimente/concert-x/'>Concert</a>`,
		"/evenimente/concert-x/":        concert,
	})
	evs, err := fastSite(NewZileSiNopti("zilesinopti", srv.URL+"/program-expozitii-bucuresti/", nil)).Fetch(context.Background())
	if err != nil || len(evs) != 1 {
		t.Fatalf("Fetch: %v %+v", err, evs)
	}
	if len(evs[0].Tags) != 0 || !evs[0].End.IsZero() {
		t.Errorf("the concert must not take the recommended exhibition's tag or dates: tags=%v end=%v", evs[0].Tags, evs[0].End)
	}
}

func TestZileSiNoptiLinkForms(t *testing.T) {
	page := `<a href="https://www.zilesinopti.ro/evenimente/a/">a</a>
		<a href='http://zilesinopti.ro/evenimente/b/'>b</a>
		<a href="/evenimente/c/">c</a>
		<a href="https://zilesinopti.ro/bucuresti/">not an event</a>`
	if n := len(zsnEventLink.FindAllStringSubmatch(page, -1)); n != 3 {
		t.Errorf("found %d event links, want 3", n)
	}
}
