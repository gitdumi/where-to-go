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

	"bucharest-events/internal/event"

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

// Upcoming returns the events that start between now and now+horizon,
// sorted by start time. Events without a start time are dropped.
func Upcoming(events []event.Event, now time.Time, horizon time.Duration) []event.Event {
	var out []event.Event
	end := now.Add(horizon)
	for _, e := range events {
		if e.Start.IsZero() {
			continue
		}
		if e.Start.Before(now) || e.Start.After(end) {
			continue
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out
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
