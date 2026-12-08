package dedupe

import (
	"testing"
	"time"

	"where-to-go/internal/event"
)

var (
	sep18 = time.Date(2026, 9, 18, 0, 0, 0, 0, time.UTC)
	dec20 = time.Date(2026, 12, 20, 23, 59, 59, 0, time.UTC)
)

func ev(id, source, title string, start, end time.Time) event.Event {
	return event.Event{ID: id, Source: source, Title: title, Start: start, End: end}
}

func TestGroups(t *testing.T) {
	events := []event.Event{
		ev("ar-pop", "artrabbit", "Pop Art", sep18, dec20),
		ev("ar-war", "artrabbit", "Război și pace", sep18, dec20),
		ev("zsn-pop", "zilesinopti", "Pop Art | Lumea în culori @ Art Safari", sep18, dec20),
		ev("zsn-war", "zilesinopti", "Război și Pace @ Art Safari", sep18, dec20),
		ev("zsn-v1", "zilesinopti", "Vernisaj | Oglinda frumuseții", dec20, time.Time{}),
		ev("mob-v2", "mobius", "Vernisaj | Altceva", dec20, time.Time{}),              // shares only "Vernisaj": not the same
		ev("zsn-pop2", "zilesinopti", "Pop Art", sep18.AddDate(1, 0, 0), time.Time{}), // a year later: not the same
		ev("mob-a", "mobius", "Group Show 2026", sep18, dec20),                        // same source, nothing linking them: not merged
		ev("mob-b", "mobius", "Group Show 2026", sep18, dec20),
	}
	groups := Groups(events)
	ids := func(g []event.Event) (s []string) {
		for _, e := range g {
			s = append(s, e.ID)
		}
		return s
	}
	want := [][]string{
		{"ar-pop", "zsn-pop"},
		{"ar-war", "zsn-war"},
		{"zsn-v1"},
		{"mob-v2"},
		{"zsn-pop2"},
		{"mob-a"},
		{"mob-b"},
	}
	if len(groups) != len(want) {
		t.Fatalf("got %d groups %v, want %d", len(groups), groups, len(want))
	}
	for i, g := range groups {
		got := ids(g)
		if len(got) != len(want[i]) {
			t.Errorf("group %d = %v, want %v", i, got, want[i])
			continue
		}
		for j := range got {
			if got[j] != want[i][j] {
				t.Errorf("group %d = %v, want %v", i, got, want[i])
			}
		}
	}
}

func TestBest(t *testing.T) {
	noImage := event.Event{ID: "a", Description: "a much longer description of the show"}
	withImage := event.Event{ID: "b", Image: "x.jpg", Description: "short"}
	if Best([]event.Event{noImage, withImage}).ID != "b" {
		t.Error("an image should win")
	}
	longer := event.Event{ID: "c", Description: "longer text"}
	if Best([]event.Event{{ID: "d", Description: "short"}, longer}).ID != "c" {
		t.Error("without images, the longer description should win")
	}
}

func TestGroupsNeedSameVenueAndNoSameSourceChain(t *testing.T) {
	withVenue := func(id, source, title, venue string) event.Event {
		e := ev(id, source, title, sep18, dec20)
		e.Venue = venue
		return e
	}
	groups := Groups([]event.Event{
		withVenue("ar", "artrabbit", "Pop Art", "Art Safari New Museum"),
		withVenue("zsn", "zilesinopti", "Pop Art | Lumea în culori @ Art Safari", "Art Safari"),
		// Same title and night, different clubs: two shows.
		withVenue("eb", "eventbook", "Stand-up Comedy", "Club A Comedy"),
		withVenue("ib", "iabilet", "Stand-up Comedy", "Beraria H"),
		// Two national museums share only generic words: not the same place.
		withVenue("mnar", "artrabbit", "Group Show 2026", "Muzeul Național de Artă al României"),
		withVenue("mnac", "zilesinopti", "Group Show 2026", "Muzeul Național de Artă Contemporană"),
		// Two different Mobius shows both matching one listing: only one may join it.
		withVenue("mob1", "mobius", "Winter Show", "Mobius Gallery"),
		withVenue("mob2", "mobius", "Winter Show", "Mobius Gallery"),
		withVenue("zsn-w", "zilesinopti", "Winter Show", "Mobius Gallery"),
	})
	sizes := map[string]int{}
	for _, g := range groups {
		for _, e := range g {
			sizes[e.ID] = len(g)
		}
	}
	if sizes["ar"] != 2 || sizes["zsn"] != 2 {
		t.Error("the Art Safari copies should merge")
	}
	if sizes["eb"] != 1 || sizes["ib"] != 1 {
		t.Error("shows at different clubs should stay apart")
	}
	if sizes["mnar"] != 1 || sizes["mnac"] != 1 {
		t.Error("venues sharing only generic words should stay apart")
	}
	if sizes["mob1"] == 3 || sizes["mob2"] == 3 {
		t.Error("a group must not hold two events from the same source")
	}
}
