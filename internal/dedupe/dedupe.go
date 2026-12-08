// Package dedupe finds the same event listed by more than one source, such as
// an Art Safari exhibition on both Art Rabbit ("Pop Art") and Zile și Nopți
// ("Pop Art | Lumea în culori @ Art Safari"), so it is shown once.
package dedupe

import (
	"strings"
	"time"
	"unicode"

	"where-to-go/internal/event"
	"where-to-go/internal/fold"
)

// Groups puts events that are the same into one group. Two events are the
// same when they come from different sources, their dates overlap, their
// titles match after normalising (see keys), and their venues share a
// distinctive word (see sameVenue). A group never holds two events from the
// same source, so two different shows can't be joined through a third
// listing. Groups keep the order in which their first member appears, and
// each group lists its members in input order.
func Groups(events []event.Event) [][]event.Event {
	parent := make([]int, len(events))
	sources := make([]map[string]bool, len(events)) // per root: the sources in its group
	for i := range parent {
		parent[i] = i
		sources[i] = map[string]bool{events[i].Source: true}
	}
	var find func(int) int
	find = func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}

	byKey := make(map[string][]int)
	for i, e := range events {
		for _, k := range keys(e.Title) {
			byKey[k] = append(byKey[k], i)
		}
	}
	for _, idx := range byKey {
		for a := 0; a < len(idx); a++ {
			for b := a + 1; b < len(idx); b++ {
				i, j := idx[a], idx[b]
				if events[i].Source == events[j].Source || !overlap(events[i], events[j]) || !sameVenue(events[i].Venue, events[j].Venue) {
					continue
				}
				ri, rj := find(i), find(j)
				if ri == rj || shareSource(sources[ri], sources[rj]) {
					continue
				}
				parent[rj] = ri
				for src := range sources[rj] {
					sources[ri][src] = true
				}
			}
		}
	}

	var out [][]event.Event
	slot := make(map[int]int) // root -> index in out
	for i, e := range events {
		r := find(i)
		k, ok := slot[r]
		if !ok {
			k = len(out)
			slot[r] = k
			out = append(out, nil)
		}
		out[k] = append(out[k], e)
	}
	return out
}

// Best picks the member to show: one with an image, then the longest
// description, then the first.
func Best(group []event.Event) event.Event {
	best := group[0]
	for _, e := range group[1:] {
		if score(e) > score(best) {
			best = e
		}
	}
	return best
}

func score(e event.Event) int {
	s := len(e.Description)
	if e.Image != "" {
		s += 1 << 20
	}
	return s
}

// keys are the forms of a title that identify an event: the whole title, and
// its first part before a "|" when that part is specific enough (two words or
// more), so "Pop Art | Lumea în culori" matches "Pop Art" but "Vernisaj | X"
// never matches "Vernisaj | Y" on "Vernisaj" alone. A trailing "@ venue" is
// dropped first, and case, accents and punctuation are ignored.
func keys(title string) []string {
	t := fold.String(title)
	if i := strings.Index(t, "@"); i > 0 {
		t = t[:i]
	}
	full := normalize(t)
	if full == "" {
		return nil
	}
	out := []string{full}
	if i := strings.Index(t, "|"); i > 0 {
		if first := normalize(t[:i]); first != full && len(strings.Fields(first)) >= 2 {
			out = append(out, first)
		}
	}
	return out
}

// normalize keeps letters and digits, with single spaces between words.
func normalize(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ")
}

func shareSource(a, b map[string]bool) bool {
	for src := range a {
		if b[src] {
			return true
		}
	}
	return false
}

// sameVenue reports whether two venue names could be the same place: they
// share a distinctive word ("Art Safari" and "Art Safari New Museum" share
// "safari"). Generic words like "muzeul" or "gallery" don't count, so two
// different national museums don't match. A missing venue doesn't rule a
// match out.
func sameVenue(a, b string) bool {
	wa, wb := venueWords(a), venueWords(b)
	if strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return true
	}
	for w := range wa {
		if wb[w] {
			return true
		}
	}
	return false
}

func venueWords(v string) map[string]bool {
	out := make(map[string]bool)
	for _, w := range strings.Fields(normalize(fold.String(v))) {
		if len([]rune(w)) >= 4 && !genericVenueWords[w] {
			out[w] = true
		}
	}
	return out
}

// genericVenueWords appear in many venue names, so sharing one says nothing.
var genericVenueWords = map[string]bool{
	"muzeul": true, "muzeu": true, "museum": true, "national": true, "nationala": true,
	"galeria": true, "galerie": true, "gallery": true, "galery": true, "teatrul": true,
	"theatre": true, "theater": true, "centrul": true, "centre": true, "center": true,
	"cultural": true, "culturala": true, "romania": true, "romaniei": true, "roman": true,
	"romane": true, "bucuresti": true, "bucharest": true, "contemporary": true,
	"contemporana": true, "spatiul": true, "space": true, "club": true, "institutul": true,
	"foundation": true, "fundatia": true, "arta": true, "artei": true, "arts": true,
}

// overlap reports whether the two events' date ranges overlap. An event
// without an end lasts for its start.
func overlap(a, b event.Event) bool {
	return !a.Start.After(endOf(b)) && !b.Start.After(endOf(a))
}

func endOf(e event.Event) time.Time {
	if e.End.After(e.Start) {
		return e.End
	}
	return e.Start
}
