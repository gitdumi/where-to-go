// Package dayrange reads the day ranges galleries and listings write for
// exhibitions, in English or Romanian: "24 Oct 2026 – 14 Mar 2027",
// "13 November - 13 December 2026", "3 decembrie 2026 - 17 ianuarie 2027",
// "8-19 decembrie 2026", "05 Dec 2026".
package dayrange

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // Europe/Bucharest in minimal containers
)

var bucharest = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Bucharest")
	if err != nil {
		return time.UTC
	}
	return loc
}()

var (
	dashRe = regexp.MustCompile(`\s*[–—-]\s*`)
	timeRe = regexp.MustCompile(`,?\s*\d{1,2}[:.]\d{2}\b`) // ", 18:00" or ", 18.00" after a date
	// findRe spots a range inside longer text, e.g. "găzduiește, în perioada
	// 8-19 decembrie 2026, la sediul". The last date always has a month and
	// year. The range must start at the start of a number, so "1925-17
	// ianuarie 2027" is not read as starting on the 25th.
	findRe = regexp.MustCompile(`(?:^|[^\d])(\d{1,2}(?:\s+\p{L}+)?(?:\s+\d{4})?\s*[–—-]\s*\d{1,2}\s+\p{L}+\s+\d{4})`)
)

// months maps the first three letters of English and Romanian month names.
// The two languages share most of them; Romanian adds ian, mai, iun, iul, noi.
var months = map[string]time.Month{
	"jan": 1, "ian": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "mai": 5,
	"jun": 6, "iun": 6, "jul": 7, "iul": 7, "aug": 8, "sep": 9, "oct": 10,
	"nov": 11, "noi": 11, "dec": 12,
}

// Parse reads a day range, with or without spaces around the dash, ignoring
// any time of day. A missing month or year on the first date comes from the
// last one. The start is midnight on the first day and the end is the last
// second of the last day, in Bucharest time, so an exhibition stays on
// through its closing day. A single date is a one-day range.
func Parse(s string) (start, end time.Time, ok bool) {
	s = timeRe.ReplaceAllString(s, "")
	parts := dashRe.Split(strings.TrimSpace(s), 2)
	last, ok := day(parts[len(parts)-1], 0, 0)
	if !ok {
		return time.Time{}, time.Time{}, false
	}
	first := last
	if len(parts) == 2 {
		first, ok = day(parts[0], last.Month(), last.Year())
		if !ok {
			return time.Time{}, time.Time{}, false
		}
		if first.After(last) { // "20 Dec – 10 Jan 2027": the first date is in the year before
			first = first.AddDate(-1, 0, 0)
		}
	}
	return first, time.Date(last.Year(), last.Month(), last.Day(), 23, 59, 59, 0, bucharest), true
}

// Find returns the first readable day range inside text, as Parse reads it.
// Ranges that ended more than a year ago are skipped: in a description they
// are history (a biography, an earlier show), not the event's own dates.
func Find(text string) (start, end time.Time, ok bool) {
	return find(text, time.Now())
}

func find(text string, now time.Time) (start, end time.Time, ok bool) {
	for _, m := range findRe.FindAllStringSubmatch(text, -1) {
		if start, end, ok = Parse(m[1]); ok && !end.Before(now.AddDate(-1, 0, 0)) {
			return start, end, true
		}
	}
	return time.Time{}, time.Time{}, false
}

// day parses "24 Oct 2026", "24 Oct" or "24", taking a missing month or year
// from the defaults. It returns midnight of that day in Bucharest.
func day(s string, month time.Month, year int) (time.Time, bool) {
	f := strings.Fields(s)
	if len(f) == 0 || len(f) > 3 {
		return time.Time{}, false
	}
	d, err := strconv.Atoi(f[0])
	if err != nil || d < 1 || d > 31 {
		return time.Time{}, false
	}
	if len(f) >= 2 {
		// Slice the lowercased word by its own length: lowercasing can change
		// the byte length (the Kelvin sign K becomes a one-byte k).
		lw := []rune(strings.ToLower(f[1]))
		m, ok := months[string(lw[:min(3, len(lw))])]
		if !ok {
			return time.Time{}, false
		}
		month = m
	}
	if len(f) == 3 {
		y, err := strconv.Atoi(f[2])
		if err != nil {
			return time.Time{}, false
		}
		year = y
	}
	if month == 0 || year == 0 {
		return time.Time{}, false
	}
	t := time.Date(year, month, d, 0, 0, 0, 0, bucharest)
	if t.Day() != d { // 31 Nov and the like
		return time.Time{}, false
	}
	return t, true
}
