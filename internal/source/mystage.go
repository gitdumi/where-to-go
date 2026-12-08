package source

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"where-to-go/internal/event"
	"where-to-go/internal/fold"
)

// mystageSource reads mySTAGE's public product feed, an RSS 2.0 file in Google
// Merchant format (https://www.mystage.ro/feeds/google-products.xml). Each item
// is one performance date of a show. The feed has no real event fields, so the
// city, venue and date come from its custom labels and description.
type mystageSource struct {
	name   string
	url    string
	client *http.Client
	now    func() time.Time // for tests; the year of each date is inferred from it
}

// NewMystage returns a Source that reads Bucharest events from the mySTAGE feed.
func NewMystage(name, feedURL string) Source {
	return mystageSource{
		name:   name,
		url:    feedURL,
		client: &http.Client{Timeout: 30 * time.Second},
		now:    time.Now,
	}
}

func (m mystageSource) Name() string { return m.name }

type mystageFeed struct {
	Items []mystageItem `xml:"channel>item"`
}

type mystageItem struct {
	Title       string `xml:"http://base.google.com/ns/1.0 title"`
	Description string `xml:"http://base.google.com/ns/1.0 description"`
	Link        string `xml:"http://base.google.com/ns/1.0 link"`
	Image       string `xml:"http://base.google.com/ns/1.0 image_link"`
	Price       string `xml:"http://base.google.com/ns/1.0 price"`
	ProductType string `xml:"http://base.google.com/ns/1.0 product_type"`
	City        string `xml:"http://base.google.com/ns/1.0 custom_label_0"`
	DateLabel   string `xml:"http://base.google.com/ns/1.0 custom_label_2"` // e.g. "9 Decembrie"
	Venue       string `xml:"http://base.google.com/ns/1.0 custom_label_3"` // custom_label_1 is the organizer
}

func (m mystageSource) Fetch(ctx context.Context) ([]event.Event, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.url, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: build request: %w", m.name, err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/rss+xml, application/xml")

	resp, err := m.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: fetch: %w", m.name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", m.name, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes))
	if err != nil {
		return nil, fmt.Errorf("%s: read: %w", m.name, err)
	}
	return parseMystage(body, m.name, m.url, m.now())
}

// parseMystage converts the feed's Bucharest items into events. Items in other
// cities, or without a title, link or readable date, are skipped.
func parseMystage(body []byte, sourceName, feedURL string, now time.Time) ([]event.Event, error) {
	var feed mystageFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		return nil, fmt.Errorf("%s: decode feed: %w", sourceName, err)
	}
	base, err := url.Parse(feedURL)
	if err != nil {
		return nil, fmt.Errorf("%s: parse feed url: %w", sourceName, err)
	}

	var out []event.Event
	seen := make(map[string]bool)
	for _, it := range feed.Items {
		if !isBucharest(it.City) {
			continue
		}
		link := resolve(base, strings.TrimSpace(it.Link))
		title := mystageTitle(it.Title)
		start, ok := mystageStart(it.Description, it.DateLabel, now)
		if link == "" || title == "" || !ok {
			continue
		}
		e := event.Event{
			ID:          event.NewID(sourceName, link),
			Title:       title,
			Start:       start,
			Venue:       strings.TrimSpace(it.Venue),
			URL:         link,
			Price:       mystagePrice(it.Price),
			Image:       resolve(base, strings.TrimSpace(it.Image)),
			Description: plain(it.Description),
			Tags:        mystageTags(it.ProductType),
			Source:      sourceName,
		}
		if !seen[e.ID] {
			seen[e.ID] = true
			out = append(out, e)
		}
	}
	return out, nil
}

// isBucharest reports whether the feed's city label is Bucharest, with or
// without diacritics. Nearby towns such as Popești-Leordeni don't count.
func isBucharest(city string) bool {
	c := fold.String(strings.TrimSpace(city))
	return c == "bucuresti" || c == "bucharest"
}

// mystageTitle drops the date the feed appends to titles, e.g. "ROSTO - 9
// Decembrie". Only a real date is dropped: the word must be a month, so a show
// called "Cehov - 3 surori" keeps its name.
func mystageTitle(s string) string {
	s = strings.TrimSpace(s)
	m := titleDateRe.FindStringSubmatchIndex(s)
	if m == nil {
		return s
	}
	if _, isMonth := roMonths[fold.String(s[m[2]:m[3]])]; !isMonth {
		return s
	}
	return strings.TrimSpace(s[:m[0]])
}

// titleDateRe matches a trailing " - 9 Decembrie" or " - 9 Decembrie 2026";
// group 1 is the month word.
var titleDateRe = regexp.MustCompile(`\s+-\s+\d{1,2}\s+(\p{L}+)(?:\s+\d{4})?$`)

// descDateRe reads the date in descriptions such as
// "Data: Miercuri, 9 Decembrie La 19:30." The year and time are optional.
var descDateRe = regexp.MustCompile(`(?i)Data:\s*(\p{L}+),\s*(\d{1,2})\s+(\p{L}+)(?:\s+(\d{4}))?(?:\s+(?:la|ora)\s+(\d{1,2}):(\d{2}))?`)

// labelDateRe reads the date label, e.g. "9 Decembrie".
var labelDateRe = regexp.MustCompile(`^(\d{1,2})\s+(\p{L}+)(?:\s+(\d{4}))?$`)

// mystageStart works out when a performance starts. The feed gives day and
// month but usually no year, so the year is the one that puts the date in the
// near future (a day of grace for tonight's shows) and, when the weekday is
// given, the one where the weekday matches.
func mystageStart(desc, label string, now time.Time) (time.Time, bool) {
	var weekday, dayS, monthS, yearS, hourS, minS string
	if m := descDateRe.FindStringSubmatch(desc); m != nil {
		weekday, dayS, monthS, yearS, hourS, minS = m[1], m[2], m[3], m[4], m[5], m[6]
	} else if m := labelDateRe.FindStringSubmatch(strings.TrimSpace(label)); m != nil {
		dayS, monthS, yearS = m[1], m[2], m[3]
	} else {
		return time.Time{}, false
	}

	day, _ := strconv.Atoi(dayS)
	month, ok := roMonths[fold.String(monthS)]
	if !ok || day < 1 || day > 31 {
		return time.Time{}, false
	}
	hour, minute := 0, 0
	if hourS != "" {
		hour, _ = strconv.Atoi(hourS)
		minute, _ = strconv.Atoi(minS)
	}
	at := func(year int) time.Time {
		return time.Date(year, month, day, hour, minute, 0, 0, bucharest)
	}

	if yearS != "" {
		year, _ := strconv.Atoi(yearS)
		return at(year), true
	}

	cutoff := now.In(bucharest).AddDate(0, 0, -1)
	wd, hasWeekday := roWeekdays[fold.String(weekday)]
	var fallback time.Time
	for _, year := range []int{now.In(bucharest).Year(), now.In(bucharest).Year() + 1} {
		t := at(year)
		if t.Before(cutoff) || t.Day() != day { // also rejects 29 February in other years
			continue
		}
		if !hasWeekday || t.Weekday() == wd {
			return t, true
		}
		if fallback.IsZero() {
			fallback = t
		}
	}
	return fallback, !fallback.IsZero()
}

// mystagePrice tidies "69.00 RON" to "69 RON", and a zero price to "free".
func mystagePrice(s string) string {
	s = strings.TrimSpace(s)
	amount, currency, _ := strings.Cut(s, " ")
	if f, err := strconv.ParseFloat(amount, 64); err == nil {
		if f == 0 {
			return "free"
		}
		amount = strconv.FormatFloat(f, 'f', -1, 64)
		return strings.TrimSpace(amount + " " + currency)
	}
	return s
}

// mystageTags tags an event with the genre from its product type, e.g. "theatre"
// from "Event Tickets > Theatre > Live Performance", so category keywords can
// match it. The other levels are left out: "Live Performance" is on every item
// and would match a "live" music keyword.
func mystageTags(productType string) []string {
	parts := strings.Split(productType, ">")
	if len(parts) < 2 {
		return nil
	}
	if genre := strings.ToLower(strings.TrimSpace(parts[1])); genre != "" {
		return []string{genre}
	}
	return nil
}

var roMonths = map[string]time.Month{
	"ianuarie": time.January, "februarie": time.February, "martie": time.March,
	"aprilie": time.April, "mai": time.May, "iunie": time.June,
	"iulie": time.July, "august": time.August, "septembrie": time.September,
	"octombrie": time.October, "noiembrie": time.November, "decembrie": time.December,
}

var roWeekdays = map[string]time.Weekday{
	"luni": time.Monday, "marti": time.Tuesday, "miercuri": time.Wednesday,
	"joi": time.Thursday, "vineri": time.Friday, "sambata": time.Saturday,
	"duminica": time.Sunday,
}
