package store

import (
	"testing"

	"bucharest-events/internal/event"
)

func TestDiscardSurvivesRescrape(t *testing.T) {
	s := openTemp(t)
	ctx := t.Context()
	e := sample("meetup", "https://example.com/a", "A")

	if _, err := s.Upsert(ctx, []event.Event{e}); err != nil {
		t.Fatal(err)
	}
	if err := s.Discard(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	// A later scrape of the same event must not clear the discard.
	if _, err := s.Upsert(ctx, []event.Event{e}); err != nil {
		t.Fatal(err)
	}
	ids, err := s.DiscardedIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !ids[e.ID] {
		t.Fatal("discard was lost after a rescrape")
	}
}

func TestRestoreUndoesDiscard(t *testing.T) {
	s := openTemp(t)
	ctx := t.Context()
	if err := s.Discard(ctx, "abc"); err != nil {
		t.Fatal(err)
	}
	if err := s.Restore(ctx, "abc"); err != nil {
		t.Fatal(err)
	}
	if err := s.Restore(ctx, "never-discarded"); err != nil {
		t.Fatalf("restoring a non-discarded event should be a no-op: %v", err)
	}
	ids, _ := s.DiscardedIDs(ctx)
	if len(ids) != 0 {
		t.Errorf("expected no discards, got %v", ids)
	}
}
