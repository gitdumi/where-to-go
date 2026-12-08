package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"where-to-go/internal/event"
)

func openTemp(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func sample(source, url, title string) event.Event {
	return event.Event{
		ID:     event.NewID(source, url),
		Title:  title,
		Start:  time.Date(2026, 12, 20, 19, 0, 0, 0, time.UTC),
		Venue:  "Control Club",
		URL:    url,
		Tags:   []string{"music", "jazz"},
		Source: source,
	}
}

func TestUpsertReturnsOnlyNew(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()

	batch := []event.Event{
		sample("eventbook", "https://example.com/a", "A"),
		sample("eventbook", "https://example.com/b", "B"),
	}

	added, err := s.Upsert(ctx, batch)
	if err != nil {
		t.Fatalf("first Upsert: %v", err)
	}
	if len(added) != 2 {
		t.Fatalf("first run: got %d new, want 2", len(added))
	}
	for _, e := range added {
		if e.FirstSeen.IsZero() {
			t.Errorf("event %q: FirstSeen not set", e.Title)
		}
	}

	added, err = s.Upsert(ctx, batch)
	if err != nil {
		t.Fatalf("second Upsert: %v", err)
	}
	if len(added) != 0 {
		t.Fatalf("second run: got %d new, want 0", len(added))
	}
}

func TestUpsertRefreshesExistingButKeepsFirstSeen(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()

	e := sample("eventbook", "https://example.com/a", "Old title")
	if _, err := s.Upsert(ctx, []event.Event{e}); err != nil {
		t.Fatalf("first Upsert: %v", err)
	}
	var firstSeen int64
	if err := s.db.QueryRow(`SELECT first_seen FROM events WHERE id = ?`, e.ID).Scan(&firstSeen); err != nil {
		t.Fatalf("read first_seen: %v", err)
	}

	// Force a visible difference in last_seen, then update the title.
	if _, err := s.db.Exec(`UPDATE events SET first_seen = first_seen - 100, last_seen = 0 WHERE id = ?`, e.ID); err != nil {
		t.Fatalf("backdate: %v", err)
	}
	firstSeen -= 100

	e.Title = "New title"
	added, err := s.Upsert(ctx, []event.Event{e})
	if err != nil {
		t.Fatalf("second Upsert: %v", err)
	}
	if len(added) != 0 {
		t.Fatalf("updated event reported as new")
	}

	var title string
	var gotFirst, gotLast int64
	err = s.db.QueryRow(`SELECT title, first_seen, last_seen FROM events WHERE id = ?`, e.ID).
		Scan(&title, &gotFirst, &gotLast)
	if err != nil {
		t.Fatalf("read row: %v", err)
	}
	if title != "New title" {
		t.Errorf("title = %q, want %q", title, "New title")
	}
	if gotFirst != firstSeen {
		t.Errorf("first_seen changed: got %d, want %d", gotFirst, firstSeen)
	}
	if gotLast == 0 {
		t.Errorf("last_seen not refreshed")
	}
}

func TestRoundTripTagsAndTimes(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()

	e := sample("meetup", "https://example.com/m", "Meetup")
	if _, err := s.Upsert(ctx, []event.Event{e}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	var tags string
	var start, end int64
	err := s.db.QueryRow(`SELECT tags, start_ts, end_ts FROM events WHERE id = ?`, e.ID).
		Scan(&tags, &start, &end)
	if err != nil {
		t.Fatalf("read row: %v", err)
	}
	if tags != `["music","jazz"]` {
		t.Errorf("tags = %s", tags)
	}
	if start != e.Start.Unix() {
		t.Errorf("start_ts = %d, want %d", start, e.Start.Unix())
	}
	if end != 0 {
		t.Errorf("end_ts = %d, want 0 for zero End", end)
	}
}

func TestGet(t *testing.T) {
	st := openTemp(t)
	e := event.Event{Title: "Naza", URL: "https://example.com/naza", Source: "eventbook",
		Description: "Line one\n\nLine two", Start: time.Unix(1_800_000_000, 0)}
	e.ID = event.NewID(e.Source, e.URL)
	if _, err := st.Upsert(context.Background(), []event.Event{e}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.Get(context.Background(), e.ID)
	if err != nil || !ok || got.Title != "Naza" || got.Description != e.Description {
		t.Fatalf("Get = %+v, %v, %v", got, ok, err)
	}
	if _, ok, err := st.Get(context.Background(), "missing"); ok || err != nil {
		t.Errorf("missing id: ok=%v err=%v, want false, nil", ok, err)
	}
}
