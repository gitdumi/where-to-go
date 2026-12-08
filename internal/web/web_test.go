package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"where-to-go/internal/config"
	"where-to-go/internal/event"
	"where-to-go/internal/feed"
	"where-to-go/internal/store"
)

func testHandler(t *testing.T) http.Handler {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	body := `
public_url: "http://pi.example:8080"
sources:
  - name: meetup
    url: https://example.com/
    enabled: true
categories:
  music: [jazz]
  art: [photo]
`
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config: %v", err)
	}

	st, err := store.Open(filepath.Join(t.TempDir(), "events.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	soon := time.Now().Add(48 * time.Hour)
	seed := []event.Event{
		{Title: "Jazz night", URL: "https://example.com/1", Start: soon, Venue: "Control", Source: "meetup"},
		{Title: "Photo show", URL: "https://example.com/2", Start: soon, Source: "meetup"},
	}
	for i := range seed {
		seed[i].ID = event.NewID("meetup", seed[i].URL)
	}
	if _, err := st.Upsert(t.Context(), seed); err != nil {
		t.Fatalf("seed: %v", err)
	}

	mux := http.NewServeMux()
	New(cfg, st, 60*24*time.Hour, slog.New(slog.NewTextHandler(io.Discard, nil))).Register(mux)
	return mux
}

func do(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestPageShowsFilters(t *testing.T) {
	rec := do(t, testHandler(t), "/")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Jazz night", "Photo show", `name="cat"`, `value="music"`, "/static/htmx.min.js"} {
		if !strings.Contains(body, want) {
			t.Errorf("page missing %q", want)
		}
	}
}

func TestFragmentFiltersAndPushesURL(t *testing.T) {
	rec := do(t, testHandler(t), "/events?cat=music")
	body := rec.Body.String()
	if !strings.Contains(body, "Jazz night") || strings.Contains(body, "Photo show") {
		t.Errorf("category filter wrong:\n%s", body)
	}
	if strings.Contains(body, "<html") {
		t.Error("fragment should not be a full page")
	}
	if got := rec.Header().Get("HX-Push-Url"); got != "/?cat=music" {
		t.Errorf("HX-Push-Url = %q, want /?cat=music", got)
	}
}

func TestTextSearch(t *testing.T) {
	body := do(t, testHandler(t), "/events?q=PHOTO").Body.String()
	if !strings.Contains(body, "Photo show") || strings.Contains(body, "Jazz night") {
		t.Errorf("text search wrong:\n%s", body)
	}
}

func TestEmptyResults(t *testing.T) {
	body := do(t, testHandler(t), "/events?q=nothing-matches").Body.String()
	if !strings.Contains(body, "No events match these filters.") {
		t.Errorf("missing empty message:\n%s", body)
	}
}

func TestFeedAcceptsFilters(t *testing.T) {
	body := do(t, testHandler(t), "/feed.xml?cat=art").Body.String()
	if !strings.Contains(body, "Photo show") || strings.Contains(body, "Jazz night") {
		t.Errorf("/feed.xml?cat=art wrong:\n%s", body)
	}
}

func TestCategoryFeedAndNotFound(t *testing.T) {
	h := testHandler(t)
	if rec := do(t, h, "/music"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Jazz night") {
		t.Errorf("/music: status %d", rec.Code)
	}
	if rec := do(t, h, "/sport"); rec.Code != http.StatusNotFound {
		t.Errorf("/sport: status %d, want 404", rec.Code)
	}
}

func TestStaticHTMX(t *testing.T) {
	rec := do(t, testHandler(t), "/static/htmx.min.js")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "htmx") {
		t.Errorf("htmx asset: status %d", rec.Code)
	}
}

func TestStylesheetServedAndLinked(t *testing.T) {
	h := testHandler(t)
	if rec := do(t, h, "/static/app.css"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), ".btn") {
		t.Errorf("stylesheet: status %d", rec.Code)
	}
	if body := do(t, h, "/").Body.String(); !strings.Contains(body, `href="/static/app.css"`) || !strings.Contains(body, `href="/static/tom-select.css"`) {
		t.Error("page does not link the stylesheet")
	}
}

func post(t *testing.T, h http.Handler, path string, htmx bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, nil)
	if htmx {
		req.Header.Set("HX-Request", "true")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestDiscardHidesAndRestoreReturns(t *testing.T) {
	h := testHandler(t)
	id := event.NewID("meetup", "https://example.com/1") // "Jazz night"
	base := "/events/" + id

	if rec := post(t, h, base+"/discard", true); rec.Code != http.StatusOK {
		t.Fatalf("discard: status %d", rec.Code)
	}
	if body := do(t, h, "/events").Body.String(); strings.Contains(body, "Jazz night") {
		t.Error("discarded event still listed")
	}
	if body := do(t, h, "/feed.xml").Body.String(); strings.Contains(body, "Jazz night") {
		t.Error("discarded event still in feed")
	}
	if body := do(t, h, "/events?discarded=1").Body.String(); !strings.Contains(body, "Jazz night") || strings.Contains(body, "Photo show") {
		t.Errorf("discarded view should show only the discarded event:\n%s", body)
	}

	if rec := post(t, h, base+"/restore", true); rec.Code != http.StatusOK {
		t.Fatalf("restore: status %d", rec.Code)
	}
	if body := do(t, h, "/events").Body.String(); !strings.Contains(body, "Jazz night") {
		t.Error("restored event not listed again")
	}
}

func TestDiscardRejectsForgedAndMalformed(t *testing.T) {
	h := testHandler(t)
	id := event.NewID("meetup", "https://example.com/1")

	if rec := post(t, h, "/events/"+id+"/discard", false); rec.Code != http.StatusBadRequest {
		t.Errorf("request without HX-Request: status %d, want 400", rec.Code)
	}
	if rec := post(t, h, "/events/not-a-real-id/discard", true); rec.Code != http.StatusBadRequest {
		t.Errorf("malformed id: status %d, want 400", rec.Code)
	}
}

func TestDiscardControlsRendered(t *testing.T) {
	body := do(t, testHandler(t), "/events").Body.String()
	if !strings.Contains(body, `hx-post="/events/`) || !strings.Contains(body, "/discard") {
		t.Error("cards should have a discard button")
	}
}

func TestVenueDropdownAndFilter(t *testing.T) {
	h := testHandler(t) // "Jazz night" is at "Control", "Photo show" has no venue
	page := do(t, h, "/").Body.String()
	// The count travels in data-count, which Tom Select reads and shows as a chip.
	if !strings.Contains(page, `<option value="Control" data-count="1"`) {
		t.Errorf("venue list should offer Control with its count:\n%s", page)
	}
	if !strings.Contains(page, `<select id="venue" name="venue"`) {
		t.Errorf("venue should be a searchable input bound to the list:\n%s", page)
	}

	body := do(t, h, "/events?venue=control").Body.String()
	if !strings.Contains(body, "Jazz night") || strings.Contains(body, "Photo show") {
		t.Errorf("venue filter wrong:\n%s", body)
	}

	feedBody := do(t, h, "/feed.xml?venue=Control").Body.String()
	if !strings.Contains(feedBody, "Jazz night") || strings.Contains(feedBody, "Photo show") {
		t.Errorf("feed venue filter wrong:\n%s", feedBody)
	}
}

func TestPaginationBounds(t *testing.T) {
	cases := []struct{ total, n, size, lo, hi int }{
		{25, 1, 10, 0, 10},
		{25, 3, 10, 20, 25},
		{25, 4, 10, 25, 25},
		{25, 99999999999, 10, 25, 25},
		{0, 1, 10, 0, 0},
		{5, 1, 0, 0, 5}, // size 0 means no paging
	}
	for _, c := range cases {
		lo, hi := pageBounds(c.total, c.n, c.size)
		if lo != c.lo || hi != c.hi {
			t.Errorf("pageBounds(%d,%d,%d) = %d,%d want %d,%d", c.total, c.n, c.size, lo, hi, c.lo, c.hi)
		}
	}
}

func TestGroupByDayContinuesAcrossPages(t *testing.T) {
	cfg := &config.Config{}
	day := time.Date(2026, 12, 9, 20, 0, 0, 0, feed.Bucharest)
	evs := []event.Event{{Title: "a", Start: day}, {Title: "b", Start: day.Add(time.Hour)}}
	before := day.Add(-24 * time.Hour)
	days := groupByDay(evs, cfg, dayLabel(evs[0], before), before)
	if len(days) != 1 || !days[0].Continued {
		t.Errorf("first group should be continued from the previous page: %+v", days)
	}
	if days = groupByDay(evs, cfg, "", before); days[0].Continued {
		t.Error("first page should show its heading")
	}
}

func TestRunningEventsGoUnderOnNow(t *testing.T) {
	cfg := &config.Config{}
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, feed.Bucharest)
	exhibition := event.Event{Title: "BAD", Start: now.AddDate(0, -1, 0), End: now.AddDate(0, 3, 0)}
	concert := event.Event{Title: "Jazz", Start: now.Add(8 * time.Hour)}
	days := groupByDay([]event.Event{exhibition, concert}, cfg, "", now)
	if len(days) != 2 || days[0].Label != onNowLabel || days[1].Label != "Wed 09 Dec 2026" {
		t.Fatalf("headings = %+v, want On now then the concert's day", days)
	}
	if got := days[0].Events[0].When; !strings.HasPrefix(got, "Until ") {
		t.Errorf("running event shows %q, want Until ...", got)
	}
}

func TestMoreEndpointLoadsNextPageWithoutURLChange(t *testing.T) {
	h := testHandler(t)
	rec := do(t, h, "/events/more?page=2")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if rec.Header().Get("HX-Push-Url") != "" {
		t.Error("loading more must not change the browser URL")
	}
	if strings.Contains(rec.Body.String(), "hx-get") {
		t.Error("no further page should be offered past the end")
	}
}

func TestStaticFilesAreRevalidated(t *testing.T) {
	rec := do(t, testHandler(t), "/static/app.css")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("status %d, Cache-Control %q; want 200 and no-cache", rec.Code, rec.Header().Get("Cache-Control"))
	}
}

func TestEventDetail(t *testing.T) {
	h := testHandler(t)
	id := event.NewID("meetup", "https://example.com/1") // "Jazz night" at "Control"

	page := do(t, h, "/").Body.String()
	if !strings.Contains(page, `hx-get="/events/`+id+`"`) || !strings.Contains(page, `id="event-modal"`) {
		t.Fatal("cards need an info button, and the page the details dialog")
	}

	rec := do(t, h, "/events/"+id)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Jazz night") || !strings.Contains(body, "Control") {
		t.Fatalf("detail: status %d\n%s", rec.Code, body)
	}
	if !strings.Contains(body, "gives no description") {
		t.Error("an event without a description should say so")
	}

	if rec := do(t, h, "/events/"+strings.Repeat("0", 64)); rec.Code != http.StatusNotFound {
		t.Errorf("unknown id: status %d, want 404", rec.Code)
	}
	if rec := do(t, h, "/events/not-an-id"); rec.Code != http.StatusBadRequest {
		t.Errorf("malformed id: status %d, want 400", rec.Code)
	}
}

func TestPlaceholderForEventsWithoutImage(t *testing.T) {
	// The seeded events have no image: "Jazz night" is music, "Photo show" is art.
	body := do(t, testHandler(t), "/events").Body.String()
	if strings.Count(body, `class="cat-placeholder`) != 2 {
		t.Fatalf("want a placeholder on both image-less cards:\n%s", body)
	}
	if !strings.Contains(body, `<path d="M9 18V5l12-2v13" />`) {
		t.Error("the music card should show the music icon")
	}
}

func TestEventCountStandsOut(t *testing.T) {
	h := testHandler(t)
	for _, path := range []string{"/", "/events"} { // the page, and the fragment htmx swaps in
		body := do(t, h, path).Body.String()
		if !strings.Contains(body, `event-count-number`) || !strings.Contains(body, ">2</span") {
			t.Errorf("%s: the count should be its own highlighted number:\n%s", path, body)
		}
	}
}
