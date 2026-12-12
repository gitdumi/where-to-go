package web

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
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
	return testHandlerSeeded(t)
}

// testHandlerSeeded is testHandler with extra events in the store.
func testHandlerSeeded(t *testing.T, extra ...event.Event) http.Handler {
	t.Helper()
	return testHandlerPaged(t, 0, extra...)
}

// testHandlerPaged is testHandlerSeeded with page_size set (0 leaves the default).
func testHandlerPaged(t *testing.T, pageSize int, extra ...event.Event) http.Handler {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	body := fmt.Sprintf("page_size: %d\n", pageSize) + `
public_url: "http://pi.example:8080"
sources:
  - name: meetup
    url: https://example.com/
    enabled: true
  - name: artrabbit
    url: https://example.com/ar
    type: artrabbit
    enabled: true
  - name: zilesinopti
    url: https://example.com/zsn
    type: zilesinopti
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
	seed = append(seed, extra...)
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
	days := groupByDay(evs, cfg, dayLabel(evs[0]), before)
	if len(days) != 1 || !days[0].Continued {
		t.Errorf("first group should be continued from the previous page: %+v", days)
	}
	if days = groupByDay(evs, cfg, "", before); days[0].Continued {
		t.Error("first page should show its heading")
	}
}

func TestSplitOngoing(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, feed.Bucharest)
	exhibition := event.Event{Title: "BAD", Start: now.AddDate(0, -1, 0), End: now.AddDate(0, 3, 0)}
	concert := event.Event{Title: "Jazz", Start: now.Add(8 * time.Hour)}
	ongoing, dated := splitOngoing([]event.Event{exhibition, concert}, now)
	if len(ongoing) != 1 || ongoing[0].Title != "BAD" || len(dated) != 1 || dated[0].Title != "Jazz" {
		t.Errorf("ongoing=%v dated=%v", ongoing, dated)
	}
}

func TestOnNowSection(t *testing.T) {
	running := event.Event{Title: "BAD exhibition", URL: "https://example.com/bad", Source: "meetup",
		Start: time.Now().AddDate(0, -1, 0), End: time.Now().AddDate(0, 3, 0)}
	h := testHandlerSeeded(t, running)

	page := do(t, h, "/").Body.String()
	if !strings.Contains(page, `id="on-now-box"`) || !strings.Contains(page, `id="on-now"`) || strings.Contains(page, "open data-auto-open") {
		t.Fatalf("running events should be in a collapsed On now box:\n%s", page)
	}
	if strings.Index(page, `id="on-now-box"`) > strings.Index(page, `class="results-box`) {
		t.Error("the On now box should sit above the scrolling list")
	}
	if strings.Index(page, "BAD exhibition") > strings.Index(page, "Jazz night") {
		t.Error("the On now section should come before the dated events")
	}

	// A filter change sends the box along with the results.
	body := do(t, h, "/events").Body.String()
	if !strings.Contains(body, `<div id="on-now-box" hx-swap-oob="innerHTML">`) || !strings.Contains(body, `<details id="on-now"`) {
		t.Fatalf("the fragment should update the On now box:\n%s", body)
	}
	if !strings.Contains(body, `class="on-now-count">1<`) || !strings.Contains(body, "Until ") {
		t.Error("the section should count its events, and cards say Until ...")
	}
	if !strings.Contains(body, `class="event-count-number`) || !strings.Contains(body, ">3</span") {
		t.Error("the event count should include running events")
	}

	// Nothing else matches: the section opens by itself.
	body = do(t, h, "/events?q=bad+exhibition").Body.String()
	if !strings.Contains(body, "open data-auto-open") || !strings.Contains(body, "running ones are in the boxes above") {
		t.Errorf("with only running events, the section should be open and the list say why it is empty:\n%s", body)
	}

	// Nothing running: the box is hidden, so it leaves no gap.
	if page := do(t, testHandler(t), "/").Body.String(); !strings.Contains(page, `id="on-now-box"`) || strings.Contains(page, `id="on-now"`) {
		t.Error("with nothing running, the On now box should be empty, which CSS hides")
	}

}

func TestEndingSoonSection(t *testing.T) {
	now := time.Now()
	soon := event.Event{Title: "Last days show", URL: "https://example.com/soon", Source: "meetup",
		Start: now.AddDate(0, -1, 0), End: now.AddDate(0, 0, 3)}
	later := event.Event{Title: "BAD exhibition", URL: "https://example.com/bad", Source: "meetup",
		Start: now.AddDate(0, -1, 0), End: now.AddDate(0, 3, 0)}
	h := testHandlerSeeded(t, soon, later)

	page := do(t, h, "/").Body.String()
	soonBox, onNow, ok := strings.Cut(page, `id="on-now-box"`)
	if !ok || !strings.Contains(soonBox, `id="ending-soon-box"`) || !strings.Contains(soonBox, `<details id="ending-soon"`) {
		t.Fatalf("the Ending soon box should sit above On now:\n%s", page)
	}
	if !strings.Contains(soonBox, "Last days show") || !strings.Contains(soonBox, "Ending in 3 days") {
		t.Error("the event ending in 3 days should be in Ending soon, saying so")
	}
	if strings.Contains(onNow, "Last days show") || !strings.Contains(onNow, "BAD exhibition") {
		t.Error("On now should keep only the events that don't end soon")
	}
	if strings.Contains(page, "open data-auto-open") {
		t.Error("with dated events to show, both boxes should start collapsed")
	}

	// Filter changes and discards update the box out of band.
	body := do(t, h, "/events").Body.String()
	if !strings.Contains(body, `<div id="ending-soon-box" hx-swap-oob="innerHTML">`) {
		t.Errorf("the fragment should update the Ending soon box:\n%s", body)
	}
}

func TestEndsInText(t *testing.T) {
	now := time.Date(2026, 12, 9, 23, 30, 0, 0, feed.Bucharest)
	for _, c := range []struct {
		end  time.Time
		want string
	}{
		{now.Add(20 * time.Minute), "Ending today"},
		{now.Add(time.Hour), "Ending tomorrow"}, // after midnight: tomorrow's date
		{time.Date(2026, 12, 14, 0, 0, 0, 0, feed.Bucharest), "Ending in 5 days"},
	} {
		if got := endsInText(daysLeft(c.end, now)); got != c.want {
			t.Errorf("end %v: got %q, want %q", c.end, got, c.want)
		}
	}
	// Seven days out is still soon; eight is not.
	evs := []event.Event{
		{Title: "8", End: now.AddDate(0, 0, 8)},
		{Title: "7", End: now.AddDate(0, 0, 7)},
		{Title: "1", End: now.AddDate(0, 0, 1)},
	}
	soon, rest := splitEndingSoon(evs, now)
	if len(soon) != 2 || soon[0].Title != "1" || soon[1].Title != "7" || len(rest) != 1 {
		t.Errorf("soon=%v rest=%v", soon, rest)
	}
}

func TestOnNowPagingAndDiscard(t *testing.T) {
	running := event.Event{Title: "BAD exhibition", URL: "https://example.com/bad", Source: "meetup",
		Start: time.Now().AddDate(0, -1, 0), End: time.Now().AddDate(0, 3, 0)}
	h := testHandlerPaged(t, 1, running) // one dated event per page

	first := do(t, h, "/events").Body.String()
	m := regexp.MustCompile(`hx-get="(/events/more\?[^"]*)"`).FindStringSubmatch(first)
	if m == nil || !strings.Contains(m[1], "at=") {
		t.Fatalf("the load-more link should pin the time with at=:\n%s", first)
	}
	more := do(t, h, strings.ReplaceAll(m[1], "&amp;", "&")).Body.String()
	if strings.Count(more, "<article") != 1 || strings.Contains(more, "BAD exhibition") || strings.Contains(more, "on-now") {
		t.Errorf("page 2 should hold the next dated event only, without On now:\n%s", more)
	}
	if !strings.Contains(first+more, "Jazz night") || !strings.Contains(first+more, "Photo show") {
		t.Error("the two pages together should show both dated events")
	}

	// Discarding the only running event hides the box and updates the count.
	req := httptest.NewRequest(http.MethodPost, "/events/"+event.NewID("meetup", running.URL)+"/discard", nil)
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `<div id="on-now-box" hx-swap-oob="innerHTML"></div>`) {
		t.Fatalf("discard should empty the On now box: %d\n%s", rec.Code, body)
	}
	if !strings.Contains(body, `id="event-count" hx-swap-oob="true"`) || !strings.Contains(body, ">2</span") {
		t.Errorf("discard should update the event count to 2:\n%s", body)
	}
}

func TestPinnedNow(t *testing.T) {
	at := time.Now().Add(-10 * time.Minute).Unix()
	r := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/events/more?at=%d", at), nil)
	if got := pinnedNow(r).Unix(); got != at {
		t.Errorf("pinnedNow = %d, want %d", got, at)
	}
	for _, bad := range []string{"", "x", "1"} { // missing, garbage, 1970
		r := httptest.NewRequest(http.MethodGet, "/events/more?at="+bad, nil)
		if d := time.Since(pinnedNow(r)); d < 0 || d > time.Minute {
			t.Errorf("at=%q should fall back to now", bad)
		}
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

func TestSameEventFromTwoSourcesShownOnce(t *testing.T) {
	start := time.Now().AddDate(0, -1, 0)
	end := time.Now().AddDate(0, 2, 0)
	// The copies keep their sources; the store's IDs differ by URL.
	h := testHandlerSeeded(t,
		event.Event{Title: "Pop Art", URL: "https://example.com/ar-pop", Source: "artrabbit", Start: start, End: end,
			Venue: "Art Safari New Museum"},
		event.Event{Title: "Pop Art | Lumea în culori @ Art Safari", URL: "https://example.com/zsn-pop", Source: "zilesinopti",
			Start: start, End: end, Image: "https://example.com/pop.jpg", Venue: "Art Safari"},
	)
	body := do(t, h, "/events").Body.String()
	if n := strings.Count(body, `aria-label="Details: Pop Art`); n != 1 {
		t.Fatalf("the two copies should show as one card, got %d", n)
	}
	if !strings.Contains(body, `src="https://example.com/pop.jpg"`) {
		t.Error("the copy with an image should be the one shown")
	}
	if !strings.Contains(body, `tabular-nums text-rp-rose"
  >3</span`) {
		t.Error("the event count should count the merged event once (3 events)")
	}

	// A source filter shows that source's own copy.
	if b := do(t, h, "/events?source=artrabbit").Body.String(); !strings.Contains(b, `href="https://example.com/ar-pop"`) || strings.Contains(b, "zsn-pop") {
		t.Error("source=artrabbit should show the Art Rabbit copy, not the other one")
	}
	// Either copy's venue name finds it, showing the copy at that venue.
	if b := do(t, h, "/events?venue=Art+Safari+New+Museum").Body.String(); !strings.Contains(b, `href="https://example.com/ar-pop"`) {
		t.Error("the Art Rabbit venue name should find the merged event")
	}
	if b := do(t, h, "/events?venue=Art+Safari").Body.String(); !strings.Contains(b, `href="https://example.com/zsn-pop"`) {
		t.Error("the Zile si Nopti venue name should find the merged event")
	}

	// Discard acts on both copies: the event is gone, and the other copy
	// doesn't come back.
	shown := event.NewID("meetup", "https://example.com/zsn-pop")
	other := event.NewID("meetup", "https://example.com/ar-pop")
	if rec := post(t, h, "/events/"+shown+"/discard", true); rec.Code != http.StatusOK {
		t.Fatalf("discard: %d", rec.Code)
	}
	if b := do(t, h, "/events").Body.String(); strings.Contains(b, `aria-label="Details: Pop Art`) {
		t.Error("after discarding, neither copy should show")
	}
	// Restore from the discarded view, whichever copy it shows, brings it back.
	b := do(t, h, "/events?discarded=1").Body.String()
	restoreID := shown
	if !strings.Contains(b, "/events/"+shown+"/restore") {
		restoreID = other
	}
	if rec := post(t, h, "/events/"+restoreID+"/restore", true); rec.Code != http.StatusOK {
		t.Fatalf("restore: %d", rec.Code)
	}
	if b := do(t, h, "/events").Body.String(); !strings.Contains(b, `aria-label="Details: Pop Art`) {
		t.Error("restoring one card should bring the merged event back")
	}
}

func TestMergedEventsStaySorted(t *testing.T) {
	now := time.Now()
	// The first-listed copy is running; the copy with an image only starts in
	// three days, so the merged card belongs in the dated list, not on top.
	h := testHandlerSeeded(t,
		event.Event{Title: "Winter Show", URL: "https://example.com/ar-w", Source: "artrabbit", Venue: "Galeria Posibilă",
			Start: now.AddDate(0, 0, -5), End: now.AddDate(0, 0, 10)},
		event.Event{Title: "Winter Show", URL: "https://example.com/zsn-w", Source: "zilesinopti", Venue: "Posibilă",
			Image: "https://example.com/w.jpg", Start: now.AddDate(0, 0, 3), End: now.AddDate(0, 0, 10)},
	)
	body := do(t, h, "/events").Body.String()
	if strings.Count(body, `aria-label="Details: Winter Show`) != 1 {
		t.Fatal("the two copies should merge")
	}
	// The shown copy (with the image) is dated: it is in the list, after the
	// seeded events that start in two days, and not in the On now box.
	list, box, _ := strings.Cut(body, `id="on-now-box"`)
	if strings.Contains(box, "Winter Show") {
		t.Error("the merged card is not running, so it should not be in On now")
	}
	if !strings.Contains(list, "Winter Show") || strings.Index(list, "Winter Show") < strings.Index(list, "Jazz night") {
		t.Error("the merged card should be in the list, sorted by its own start")
	}
}

// postForm is post for htmx with the filter form's values in the body.
func postForm(t *testing.T, h http.Handler, path, form string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form))
	req.Header.Set("HX-Request", "true")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestFavorites(t *testing.T) {
	h := testHandler(t)
	id := event.NewID("meetup", "https://example.com/1") // "Jazz night"
	base := "/events/" + id

	if body := do(t, h, "/events?fav=1").Body.String(); !strings.Contains(body, "No favorites yet") {
		t.Errorf("favorites view should start empty:\n%s", body)
	}

	// In the main list, saving answers with the filled star only.
	rec := post(t, h, base+"/favorite", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("favorite: status %d", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, `aria-pressed="true"`) || !strings.Contains(body, base+"/unfavorite") || strings.Contains(body, "on-now-box") {
		t.Errorf("favorite should return the filled star button:\n%s", body)
	}

	body := do(t, h, "/events").Body.String()
	if !strings.Contains(body, "Jazz night") || !strings.Contains(body, "Photo show") {
		t.Error("saving should not hide anything from the main list")
	}
	if strings.Count(body, `aria-pressed="true"`) != 1 {
		t.Errorf("exactly one card should show a filled star:\n%s", body)
	}
	body = do(t, h, "/events?fav=1").Body.String()
	if !strings.Contains(body, "Jazz night") || strings.Contains(body, "Photo show") {
		t.Errorf("favorites view should show only the saved event:\n%s", body)
	}
	if !strings.Contains(body, `hx-target="closest .event"`) {
		t.Error("in the favorites view, unsaving should remove the card")
	}

	// Unsaving from the favorites view removes the card and updates the count.
	rec = postForm(t, h, base+"/unfavorite", "fav=1")
	if body := rec.Body.String(); rec.Code != http.StatusOK || !strings.Contains(body, `id="event-count"`) || strings.Contains(body, "Jazz night") {
		t.Errorf("unfavorite in favorites view: %d\n%s", rec.Code, body)
	}
	if body := do(t, h, "/events?fav=1").Body.String(); strings.Contains(body, "Jazz night") {
		t.Error("unsaved event still in favorites")
	}

	// Saving a discarded event restores it; discarding a saved one unsaves it.
	post(t, h, base+"/discard", true)
	postForm(t, h, base+"/favorite", "discarded=1")
	if body := do(t, h, "/events?fav=1").Body.String(); !strings.Contains(body, "Jazz night") {
		t.Error("saving a discarded event should restore and save it")
	}
	post(t, h, base+"/discard", true)
	if body := do(t, h, "/events?fav=1").Body.String(); strings.Contains(body, "Jazz night") {
		t.Error("discarding should unsave the event")
	}

	if rec := post(t, h, base+"/favorite", false); rec.Code != http.StatusBadRequest {
		t.Errorf("favorite without HX-Request: status %d, want 400", rec.Code)
	}
}

// An unknown ID is rejected before anything is written (see mark).
func TestFavoriteUnknownEventLeavesNoMark(t *testing.T) {
	h := testHandler(t)
	unknown := event.NewID("meetup", "https://example.com/not-stored")
	if rec := post(t, h, "/events/"+unknown+"/favorite", true); rec.Code != http.StatusNotFound {
		t.Errorf("unknown event: status %d, want 404", rec.Code)
	}
}

func TestDiscardedListWinsOverFavorites(t *testing.T) {
	h := testHandler(t)
	id := event.NewID("meetup", "https://example.com/1") // "Jazz night"
	post(t, h, "/events/"+id+"/discard", true)
	body := do(t, h, "/events?discarded=1&fav=1").Body.String()
	if !strings.Contains(body, "Jazz night") || strings.Contains(body, "No favorites yet") {
		t.Errorf("with both set, the discarded list should show:\n%s", body)
	}
}

func TestFavoritesSayHowManyFiltersHide(t *testing.T) {
	h := testHandler(t)
	jazz := event.NewID("meetup", "https://example.com/1")  // music
	photo := event.NewID("meetup", "https://example.com/2") // art
	post(t, h, "/events/"+jazz+"/favorite", true)

	// The only favorite is music, so an art filter hides it.
	body := do(t, h, "/events?fav=1&cat=art").Body.String()
	if !strings.Contains(body, "1 saved event is hidden by your other filters.") || !strings.Contains(body, "show-all-saved") {
		t.Errorf("should say one saved event is hidden:\n%s", body)
	}
	if strings.Contains(body, "No favorites yet") {
		t.Error("the hidden note replaces the empty message")
	}

	// With one shown and one hidden, both the card and the note show.
	post(t, h, "/events/"+photo+"/favorite", true)
	body = do(t, h, "/events?fav=1&cat=art").Body.String()
	if !strings.Contains(body, "Photo show") || !strings.Contains(body, "1 saved event is hidden") {
		t.Errorf("should show the art favorite and note the hidden one:\n%s", body)
	}

	// Nothing hidden: no note, and none outside the favorites list.
	if body := do(t, h, "/events?fav=1").Body.String(); strings.Contains(body, "saved-note") {
		t.Error("no note when no favorite is hidden")
	}
	if body := do(t, h, "/events?cat=art").Body.String(); strings.Contains(body, "saved-note") {
		t.Error("no note outside the favorites list")
	}
}
