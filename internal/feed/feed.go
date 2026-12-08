// Package feed renders stored events as an RSS 2.0 document.
package feed

import (
	"fmt"
	"mime"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"where-to-go/internal/event"

	"github.com/gorilla/feeds"
	_ "time/tzdata" // embed tz database so Europe/Bucharest resolves in minimal containers
)

// Bucharest is the timezone used for displaying event times in item text.
var Bucharest = mustLoad("Europe/Bucharest")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}

// Upcoming returns the events to show: those starting between now and now+horizon,
// plus those already running (see Ongoing), such as an exhibition that opened
// last month and closes in March. Running events come first, closing soonest
// first; the rest follow by start time.
func Upcoming(events []event.Event, now time.Time, horizon time.Duration) []event.Event {
	var out []event.Event
	end := now.Add(horizon)
	for _, e := range events {
		if e.Start.IsZero() {
			continue
		}
		if Ongoing(e, now) || (!e.Start.Before(now) && !e.Start.After(end)) {
			out = append(out, e)
		}
	}
	SortForDisplay(out, now)
	return out
}

// SortForDisplay puts events in the order they are shown: running events
// first, closing soonest first, then the rest by start time.
func SortForDisplay(events []event.Event, now time.Time) {
	sort.SliceStable(events, func(i, j int) bool {
		a, b := Ongoing(events[i], now), Ongoing(events[j], now)
		switch {
		case a && b:
			return events[i].End.Before(events[j].End)
		case a != b:
			return a
		default:
			return events[i].Start.Before(events[j].Start)
		}
	})
}

// Ongoing reports whether e has started but not yet ended at now. Events
// without an end time are never ongoing: once started, they are over.
func Ongoing(e event.Event, now time.Time) bool {
	return !e.End.IsZero() && e.Start.Before(now) && !e.End.Before(now)
}

// WhenText is the date line shown for an event: "Until Sun 14 Mar 2027" while
// it is running, otherwise its start (and end) as FormatWhen gives them.
func WhenText(e event.Event, now time.Time) string {
	if !Ongoing(e, now) {
		return FormatWhen(e.Start, e.End)
	}
	end := e.End.In(Bucharest)
	if isMidnight(e.Start.In(Bucharest)) {
		return "Until " + end.Format("Mon 02 Jan 2006")
	}
	return "Until " + end.Format("Mon 02 Jan 2006, 15:04")
}

// RSS renders events as an RSS 2.0 document. Items are ordered by FirstSeen,
// newest first, and their pubDate is FirstSeen, so feed readers mark each event
// as unread once, when it is first discovered. The GUID is the event ID, so
// readers never show the same event twice.
func RSS(title, link, description string, events []event.Event) (string, error) {
	f := &feeds.Feed{
		Title:       title,
		Link:        &feeds.Link{Href: link},
		Description: description,
	}

	sorted := make([]event.Event, len(events))
	copy(sorted, events)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].FirstSeen.After(sorted[j].FirstSeen)
	})

	for _, e := range sorted {
		if e.ID == "" {
			return "", fmt.Errorf("event %q has no ID", e.Title)
		}
		f.Items = append(f.Items, &feeds.Item{
			Id:          e.ID,
			Title:       e.Title,
			Link:        &feeds.Link{Href: e.URL},
			Description: itemDescription(e),
			Created:     e.FirstSeen,
			Enclosure:   enclosure(e),
		})
	}

	return f.ToRss()
}

// enclosure attaches the event image, which feed readers show as a picture.
// The type comes from the file extension and defaults to JPEG.
func enclosure(e event.Event) *feeds.Enclosure {
	if e.Image == "" {
		return nil
	}
	typ := "image/jpeg"
	if u, err := url.Parse(e.Image); err == nil {
		if t := mime.TypeByExtension(path.Ext(u.Path)); strings.HasPrefix(t, "image/") {
			typ = t
		}
	}
	return &feeds.Enclosure{Url: e.Image, Type: typ, Length: "0"}
}

// formatWhen shows a date only when the source gave no time of day (midnight
// Bucharest time), and otherwise a time range. An end on the same day shows
// only its time; a later end shows its full date and time.
func FormatWhen(start, end time.Time) string {
	s := start.In(Bucharest)
	if isMidnight(s) {
		if end.IsZero() || sameDay(end, s) {
			return s.Format("Mon 02 Jan 2006")
		}
		return s.Format("Mon 02 Jan 2006") + " – " + end.In(Bucharest).Format("Mon 02 Jan 2006")
	}

	out := s.Format("Mon 02 Jan 2006, 15:04")
	if end.IsZero() {
		return out
	}
	e := end.In(Bucharest)
	if sameDay(e, s) {
		return out + " – " + e.Format("15:04")
	}
	return out + " – " + e.Format("Mon 02 Jan 2006, 15:04")
}

func isMidnight(t time.Time) bool {
	return t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0
}

func sameDay(a, b time.Time) bool {
	a, b = a.In(Bucharest), b.In(Bucharest)
	return a.Year() == b.Year() && a.YearDay() == b.YearDay()
}

// itemDescription builds the plain-text body shown in the reader.
func itemDescription(e event.Event) string {
	var parts []string
	if !e.Start.IsZero() {
		parts = append(parts, "When: "+FormatWhen(e.Start, e.End))
	}
	if e.Venue != "" {
		parts = append(parts, "Venue: "+e.Venue)
	}
	if e.Price != "" {
		parts = append(parts, "Price: "+e.Price)
	}
	if len(e.Tags) > 0 {
		parts = append(parts, "Tags: "+strings.Join(e.Tags, ", "))
	}
	if e.Source != "" {
		parts = append(parts, "Source: "+e.Source)
	}
	head := strings.Join(parts, "\n")
	if e.Description == "" {
		return head
	}
	return head + "\n\n" + e.Description
}
