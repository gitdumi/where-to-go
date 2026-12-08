package sites

import (
	"context"
	"fmt"
	"html"
	"log/slog"
	"net/url"
	"regexp"
	"time"

	"where-to-go/internal/dayrange"
	"where-to-go/internal/event"
)

// zsnDays is how many days of the exhibition program are read: today and the
// next six, so exhibitions opening this week are found too.
const zsnDays = 7

// NewZileSiNopti returns a source for the exhibition program of Zile și Nopți,
// a Bucharest culture guide that lists many smaller galleries, e.g.
// https://zilesinopti.ro/program-expozitii-bucuresti/. The program is read
// for a week, one page per day, and each exhibition's page is then read for
// its schema.org data, like the other scraped sites.
func NewZileSiNopti(name, programURL string, log *slog.Logger) *site {
	s := newSite(name, programURL, discoverZileSiNopti, log)
	s.refine = refineZileSiNopti
	return s
}

// zsnEventLink matches links to event pages: relative, or absolute with or
// without www and over http or https, in double or single quotes.
var zsnEventLink = regexp.MustCompile(`href=["']((?:https?://(?:www\.)?zilesinopti\.ro)?/evenimente/[^"'#?\s]+)["']`)

func discoverZileSiNopti(ctx context.Context, s *site) ([]string, error) {
	base, err := url.Parse(s.base + "/")
	if err != nil {
		return nil, fmt.Errorf("parse base: %w", err)
	}
	today := time.Now().In(zsnBucharest)

	var refs []string
	for d := 0; d < zsnDays; d++ {
		day := today.AddDate(0, 0, d).Format("2006-01-02")
		body, err := s.get(ctx, s.base+"/?zi="+day)
		if err != nil {
			if d == 0 {
				return nil, err
			}
			break // later days failing just shortens the week
		}
		for _, m := range zsnEventLink.FindAllSubmatch(body, -1) {
			refs = append(refs, string(m[1]))
		}
	}
	return uniqueResolved(base, refs), nil
}

// refineZileSiNopti fixes the dates of exhibitions. Their pages list one
// ExhibitionEvent per opening day (14:00–19:00 on each of the next two weeks,
// say), while the real range is written in the description: "3 decembrie 2026
// - 17 ianuarie 2027 | Galeria Madrigal | ...". That range is used; failing
// it, the first and last opening days listed. Exhibitions are also tagged
// "exhibition", so they get the art category.
func refineZileSiNopti(page []byte, e *event.Event) {
	// Only this exhibition's own entries count: a page may also carry
	// schema.org data for related or recommended events.
	var occurrences []map[string]any
	for _, o := range allEvents(page) {
		if html.UnescapeString(str(o["name"])) == e.Title {
			occurrences = append(occurrences, o)
		}
	}
	exhibition := false
	for _, o := range occurrences {
		if t, _ := o["@type"].(string); t == "ExhibitionEvent" {
			exhibition = true
			break
		}
	}
	if !exhibition {
		return
	}
	e.Tags = append(e.Tags, "exhibition")

	if start, end, ok := dayrange.Find(e.Description); ok {
		e.Start, e.End = start, end
		return
	}
	var first, last time.Time
	for _, o := range occurrences {
		if t, ok := parseEventTime(str(o["startDate"])); ok && (first.IsZero() || t.Before(first)) {
			first = t
		}
		end, ok := parseEventTime(str(o["endDate"]))
		if !ok {
			end, ok = parseEventTime(str(o["startDate"]))
		}
		if ok && end.After(last) {
			last = end
		}
	}
	if first.IsZero() || last.IsZero() {
		return
	}
	f, l := first.In(zsnBucharest), last.In(zsnBucharest)
	e.Start = time.Date(f.Year(), f.Month(), f.Day(), 0, 0, 0, 0, zsnBucharest)
	e.End = time.Date(l.Year(), l.Month(), l.Day(), 23, 59, 59, 0, zsnBucharest)
}

var zsnBucharest = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Bucharest")
	if err != nil {
		return time.UTC
	}
	return loc
}()
