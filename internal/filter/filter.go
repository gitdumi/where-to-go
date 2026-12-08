// Package filter parses and applies the search criteria shared by the web page
// and the RSS feeds.
package filter

import (
	"net/url"
	"strings"
	"time"

	"where-to-go/internal/config"
	"where-to-go/internal/event"
	"where-to-go/internal/feed"
	"where-to-go/internal/fold"
)

// Query is a set of filters. The zero Query matches every event.
type Query struct {
	Categories []string // OR: an event matches if it is in any of these
	Source     string   // exact match on the source name
	Venue      string   // venue name, matched case-insensitively
	When       string   // "", "today", "weekend", "week" or "30days"
	Text       string   // substring of title, description or venue; ignores case and Romanian diacritics

	// ShowDiscarded selects the discarded events instead of the others. The
	// web page uses it to review and restore discards; feeds never set it.
	ShowDiscarded bool
	// Favorites keeps only the saved events. Feeds honour it too (fav=1).
	Favorites bool
}

// Whens lists the valid values of Query.When.
var Whens = []string{"", "today", "weekend", "week", "30days"}

// Parse reads a Query from URL parameters: cat (repeatable), source, venue,
// when, q, discarded and fav.
// Unknown categories and unknown when values are ignored.
func Parse(v url.Values, cfg *config.Config) Query {
	q := Query{
		Source:        strings.TrimSpace(v.Get("source")),
		Venue:         strings.TrimSpace(v.Get("venue")),
		Text:          strings.TrimSpace(v.Get("q")),
		ShowDiscarded: v.Get("discarded") == "1",
		Favorites:     v.Get("fav") == "1",
	}
	// Favorites and discards exclude each other, so asking for both would
	// always be empty. The discarded list wins.
	if q.ShowDiscarded {
		q.Favorites = false
	}
	for _, c := range v["cat"] {
		if cfg.HasCategory(c) && !contains(q.Categories, c) {
			q.Categories = append(q.Categories, c)
		}
	}
	for _, w := range Whens {
		if v.Get("when") == w {
			q.When = w
		}
	}
	return q
}

// Values encodes the query as URL parameters, the inverse of Parse.
func (q Query) Values() url.Values {
	v := url.Values{}
	for _, c := range q.Categories {
		v.Add("cat", c)
	}
	if q.Source != "" {
		v.Set("source", q.Source)
	}
	if q.Venue != "" {
		v.Set("venue", q.Venue)
	}
	if q.When != "" {
		v.Set("when", q.When)
	}
	if q.Text != "" {
		v.Set("q", q.Text)
	}
	if q.ShowDiscarded {
		v.Set("discarded", "1")
	}
	if q.Favorites {
		v.Set("fav", "1")
	}
	return v
}

// Match reports whether e passes every active filter at time now.
// The caller is responsible for restricting events to upcoming ones.
func (q Query) Match(cfg *config.Config, e event.Event, now time.Time) bool {
	if len(q.Categories) > 0 {
		matched := false
		for _, c := range q.Categories {
			if cfg.InCategory(e, c) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if q.Source != "" && e.Source != q.Source {
		return false
	}
	if q.Venue != "" && !strings.EqualFold(strings.TrimSpace(e.Venue), q.Venue) {
		return false
	}
	if q.Text != "" && !fold.Contains(oneLine(e.Title+" "+e.Description+" "+e.Venue), oneLine(q.Text)) {
		return false
	}
	if q.When != "" {
		// An event matches if it overlaps the window, so an exhibition running
		// all month counts for "this weekend". Without an end, it is its start.
		lo, hi := window(q.When, now)
		if !e.Start.Before(hi) {
			return false
		}
		if e.End.After(e.Start) {
			// The end is exclusive: a show over at Saturday 00:00 is not on
			// at the weekend.
			if !e.End.After(lo) {
				return false
			}
		} else if e.Start.Before(lo) {
			return false
		}
	}
	return true
}

// window returns the half-open time range [lo, hi) for a When value, in Bucharest time.
func window(when string, now time.Time) (time.Time, time.Time) {
	n := now.In(feed.Bucharest)
	day := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, feed.Bucharest)

	switch when {
	case "today":
		return day, day.AddDate(0, 0, 1)
	case "weekend":
		// Saturday and Sunday of the current week. On a Sunday the window
		// starts at the Saturday just gone, which is harmless because past
		// events are removed before matching.
		wd := int(n.Weekday())
		sat := day.AddDate(0, 0, 6-wd)
		if wd == 0 {
			sat = day.AddDate(0, 0, -1)
		}
		return sat, sat.AddDate(0, 0, 2)
	case "30days":
		return now, now.AddDate(0, 0, 30)
	default: // "week"
		return now, now.AddDate(0, 0, 7)
	}
}

// oneLine collapses all whitespace, including the line breaks kept in
// descriptions, to single spaces, so a phrase matches across a line break.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
