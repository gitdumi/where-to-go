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

	"bucharest-events/internal/config"
	"bucharest-events/internal/event"
	"bucharest-events/internal/store"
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

func TestPageShowsFiltersAndFeedLink(t *testing.T) {
	rec := do(t, testHandler(t), "/")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Jazz night", "Photo show", `name="cat" value="music"`, "http://pi.example:8080/feed.xml", "/static/htmx.min.js"} {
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
	if !strings.Contains(body, `hx-swap-oob="true"`) {
		t.Error("fragment should update the feed link out of band")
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
	if rec := do(t, h, "/static/style.css"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "--accent") {
		t.Errorf("stylesheet: status %d", rec.Code)
	}
	if body := do(t, h, "/").Body.String(); !strings.Contains(body, `href="/static/style.css"`) {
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
