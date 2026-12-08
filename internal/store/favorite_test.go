package store

import (
	"testing"

	"where-to-go/internal/event"
)

func TestFavoriteSurvivesRescrapeAndUnfavorite(t *testing.T) {
	s := openTemp(t)
	ctx := t.Context()
	e := sample("meetup", "https://example.com/a", "A")
	if _, err := s.Upsert(ctx, []event.Event{e}); err != nil {
		t.Fatal(err)
	}
	if err := s.Favorite(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Favorite(ctx, e.ID); err != nil {
		t.Fatalf("saving twice should be a no-op: %v", err)
	}
	if _, err := s.Upsert(ctx, []event.Event{e}); err != nil {
		t.Fatal(err)
	}
	if ids, _ := s.FavoriteIDs(ctx); !ids[e.ID] {
		t.Fatal("favorite was lost after a rescrape")
	}
	if err := s.Unfavorite(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	if ids, _ := s.FavoriteIDs(ctx); len(ids) != 0 {
		t.Errorf("expected no favorites, got %v", ids)
	}
}

func TestFavoriteAndDiscardExcludeEachOther(t *testing.T) {
	s := openTemp(t)
	ctx := t.Context()
	if err := s.Discard(ctx, "x"); err != nil {
		t.Fatal(err)
	}
	if err := s.Favorite(ctx, "x"); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.DiscardedIDs(ctx); d["x"] {
		t.Error("saving should restore a discarded event")
	}
	if err := s.Discard(ctx, "x"); err != nil {
		t.Fatal(err)
	}
	if f, _ := s.FavoriteIDs(ctx); f["x"] {
		t.Error("discarding should unsave a favorite")
	}
}
