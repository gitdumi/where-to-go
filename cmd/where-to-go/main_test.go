package main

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
	"where-to-go/internal/store"
)

func newTestApp(t *testing.T) *app {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	body := `
sources:
  - name: test
    url: https://example.com/
    enabled: true
categories:
  music: [concert]
  art: [exhibition]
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
		{ID: "1", Title: "Jazz concert", URL: "https://example.com/1", Start: soon, Source: "test"},
		{ID: "2", Title: "Photo exhibition", URL: "https://example.com/2", Start: soon, Source: "test"},
		{ID: "3", Title: "Board game night", URL: "https://example.com/3", Start: soon, Source: "test"},
	}
	for i := range seed {
		seed[i].ID = event.NewID("test", seed[i].URL)
	}
	if _, err := st.Upsert(t.Context(), seed); err != nil {
		t.Fatalf("seed: %v", err)
	}

	return &app{
		cfg:     cfg,
		store:   st,
		log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		running: make(chan struct{}, 1),
	}
}

func get(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code, rec.Body.String()
}

func TestCategoryFeeds(t *testing.T) {
	h := newTestApp(t).routes()

	code, body := get(t, h, "/music")
	if code != http.StatusOK {
		t.Fatalf("/music: status %d", code)
	}
	if !strings.Contains(body, "Jazz concert") || strings.Contains(body, "Photo exhibition") {
		t.Errorf("/music contains wrong items:\n%s", body)
	}

	_, body = get(t, h, "/art")
	if !strings.Contains(body, "Photo exhibition") || strings.Contains(body, "Jazz concert") {
		t.Errorf("/art contains wrong items:\n%s", body)
	}

	_, body = get(t, h, "/feed.xml")
	if !strings.Contains(body, "Jazz concert") || !strings.Contains(body, "Board game night") {
		t.Errorf("/feed.xml should contain every event:\n%s", body)
	}
	if !strings.Contains(body, "<category>music</category>") && !strings.Contains(body, "Tags: music") {
		t.Errorf("items should show their categories")
	}
}

func TestUnknownCategoryIs404(t *testing.T) {
	h := newTestApp(t).routes()
	if code, _ := get(t, h, "/sport"); code != http.StatusNotFound {
		t.Fatalf("/sport: status %d, want 404", code)
	}
}

func TestStartRefreshRunsInBackgroundOnce(t *testing.T) {
	a := newTestApp(t) // no sources, so a scrape finishes at once
	a.ctx = t.Context()

	a.running <- struct{}{} // a scrape is already running
	if a.StartRefresh() {
		t.Error("StartRefresh started a second scrape")
	}
	if !a.Refreshing() {
		t.Error("Refreshing should report the running scrape")
	}
	<-a.running

	if !a.StartRefresh() {
		t.Fatal("StartRefresh did not start")
	}
	deadline := time.Now().Add(5 * time.Second)
	for a.Refreshing() {
		if time.Now().After(deadline) {
			t.Fatal("background scrape did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
