package source

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestLiveSources hits the real sites. It runs only with LIVE=1, so the normal
// test run never depends on the network.
func TestLiveSources(t *testing.T) {
	if os.Getenv("LIVE") != "1" {
		t.Skip("set LIVE=1 to run against live sites")
	}
	cases := map[string]string{
		"meetup":     "https://www.meetup.com/find/ro--bucharest/",
		"allevents":  "https://allevents.in/bucharest",
		"eventbrite": "https://www.eventbrite.com/d/romania--bucharest/events/",
	}
	for name, u := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			evs, err := NewJSONLDPage(name, u).Fetch(ctx)
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			t.Logf("%s: %d events", name, len(evs))
			if len(evs) == 0 {
				t.Fatalf("no events parsed from %s", u)
			}
			for _, e := range evs[:min(3, len(evs))] {
				t.Logf("  %s | %s | %s", e.Start.Format("2006-01-02 15:04"), e.Title, e.URL)
			}
		})
	}
}

// TestLiveTribe checks the Events Calendar API on real WordPress sites.
func TestLiveTribe(t *testing.T) {
	if os.Getenv("LIVE") != "1" {
		t.Skip("set LIVE=1 to run against live sites")
	}
	for name, u := range map[string]string{"quantic": "https://quantic.pub"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			evs, err := NewTribeAPI(name, u).Fetch(ctx)
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			t.Logf("%s: %d events", name, len(evs))
			if len(evs) == 0 {
				t.Fatalf("no events from %s", u)
			}
		})
	}
}

// TestLiveMystage checks the real mySTAGE feed.
func TestLiveMystage(t *testing.T) {
	if os.Getenv("LIVE") != "1" {
		t.Skip("set LIVE=1 to run against live sites")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	evs, err := NewMystage("mystage", "https://www.mystage.ro/feeds/google-products.xml").Fetch(ctx)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	t.Logf("mystage: %d Bucharest events", len(evs))
	if len(evs) == 0 {
		t.Fatal("no events parsed")
	}
	for _, e := range evs[:min(3, len(evs))] {
		t.Logf("  %s | %s | %s | %s", e.Start.Format("2006-01-02 15:04"), e.Title, e.Venue, e.URL)
	}
}

// TestLiveArtRabbit checks the real Art Rabbit Bucharest listing.
func TestLiveArtRabbit(t *testing.T) {
	if os.Getenv("LIVE") != "1" {
		t.Skip("set LIVE=1 to run against live sites")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	evs, err := NewArtRabbit("artrabbit", "https://www.artrabbit.com/all-listings/romania/bucharest").Fetch(ctx)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	t.Logf("artrabbit: %d Bucharest listings", len(evs))
	if len(evs) == 0 {
		t.Fatal("no listings parsed")
	}
	for _, e := range evs {
		t.Logf("  %s – %s | %s | %s", e.Start.Format("2006-01-02"), e.End.Format("2006-01-02"), e.Title, e.Venue)
	}
}

// TestLiveArtlogic checks a real Artlogic gallery site (Mobius Gallery).
func TestLiveArtlogic(t *testing.T) {
	if os.Getenv("LIVE") != "1" {
		t.Skip("set LIVE=1 to run against live sites")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	evs, err := NewArtlogic("mobius", "https://www.mobius-gallery.com/exhibitions/").Fetch(ctx)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	t.Logf("mobius: %d exhibitions", len(evs))
	if len(evs) == 0 {
		t.Fatal("no exhibitions parsed")
	}
	for _, e := range evs[:min(3, len(evs))] {
		t.Logf("  %s – %s | %s | %s", e.Start.Format("2006-01-02"), e.End.Format("2006-01-02"), e.Title, e.Venue)
	}
}
