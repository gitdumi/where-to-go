package dayrange

import (
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	day := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, bucharest) }
	cases := []struct {
		in          string
		start, last time.Time // last is the closing day
		ok          bool
	}{
		{"24 Oct 2026 – 14 Mar 2027", day(2026, 10, 24), day(2027, 3, 14), true},
		{"24 Oct – 14 Mar 2027", day(2026, 10, 24), day(2027, 3, 14), true},
		{"24 – 30 Oct 2026", day(2026, 10, 24), day(2026, 10, 30), true},
		{"05 Dec 2026", day(2026, 12, 5), day(2026, 12, 5), true},
		{"12 Dec 2024 - 31 Dec 2028", day(2024, 12, 12), day(2028, 12, 31), true},
		{"24–30 Oct 2026", day(2026, 10, 24), day(2026, 10, 30), true},
		{"05 Dec 2026, 18:00", day(2026, 12, 5), day(2026, 12, 5), true},
		{"05 Dec 2026, 18.00", day(2026, 12, 5), day(2026, 12, 5), true},
		{"13 November - 13 December 2026", day(2026, 11, 13), day(2026, 12, 13), true},
		// Romanian
		{"3 decembrie 2026 - 17 ianuarie 2027", day(2026, 12, 3), day(2027, 1, 17), true},
		{"8-19 decembrie 2026", day(2026, 12, 8), day(2026, 12, 19), true},
		{"23 octombrie – 14 decembrie 2026", day(2026, 10, 23), day(2026, 12, 14), true},
		{"1 mai – 30 iunie 2027", day(2027, 5, 1), day(2027, 6, 30), true},
		{"20 noiembrie 2026 - 10 ianuarie 2027", day(2026, 11, 20), day(2027, 1, 10), true},
		// Not ranges
		{"31 Nov 2026", time.Time{}, time.Time{}, false},
		{"05 K 2026", time.Time{}, time.Time{}, false}, // Kelvin sign: no month, and no panic
		{"Ongoing", time.Time{}, time.Time{}, false},
		{"", time.Time{}, time.Time{}, false},
	}
	for _, c := range cases {
		start, end, ok := Parse(c.in)
		if ok != c.ok {
			t.Errorf("%q: ok = %v, want %v", c.in, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		if wantEnd := c.last.Add(24*time.Hour - time.Second); !start.Equal(c.start) || !end.Equal(wantEnd) {
			t.Errorf("%q: got %v – %v, want %v – %v", c.in, start, end, c.start, wantEnd)
		}
	}
}

func TestFind(t *testing.T) {
	text := "Muzeul Național al Literaturii Române găzduiește, în perioada 8-19 decembrie 2026, la sediul său din Calea Griviței 64-66"
	start, end, ok := Find(text)
	if !ok || !start.Equal(time.Date(2026, 12, 8, 0, 0, 0, 0, bucharest)) || end.Day() != 19 {
		t.Errorf("Find = %v %v %v", start, end, ok)
	}
	// "64-66" is a street number, not a range; with no month it is skipped.
	if _, _, ok := Find("la sediul din Calea Griviței 64-66, sala 2"); ok {
		t.Error("a street number range should not be read as dates")
	}
}

func TestFindSkipsPartialNumbersAndOldRanges(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, bucharest)
	if _, _, ok := find("Opere din 1925-17 ianuarie 2027 nu sunt", now); ok {
		t.Error(`"1925-17 ianuarie 2027" is not a range starting on the 25th`)
	}
	start, _, ok := find("Artistul, născut 3 - 5 martie 1950, expune în perioada 8-19 decembrie 2026.", now)
	if !ok || !start.Equal(time.Date(2026, 12, 8, 0, 0, 0, 0, bucharest)) {
		t.Errorf("the old biography range should be skipped for the show's own: got %v %v", start, ok)
	}
}
