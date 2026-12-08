package source

import (
	"context"
	"fmt"
	"html"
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

// artrabbitSource reads an Art Rabbit listing page, e.g.
// https://www.artrabbit.com/all-listings/romania/bucharest. Each listing item
// is an exhibition or event with a date range and a venue. Exhibitions run for
// weeks or months, so they are stored with an end date and show as "on now".
// The listing has no descriptions, and no detail pages are fetched. Images are
// left out: img.artrabbit.com answers 403 to pages on other sites, so they
// would show as broken.
type artrabbitSource struct {
	name   string
	url    string
	client *http.Client
}

// NewArtRabbit returns a Source that reads Bucharest listings from Art Rabbit.
func NewArtRabbit(name, listingURL string) Source {
	return artrabbitSource{
		name:   name,
		url:    listingURL,
		client: &http.Client{Timeout: 30 * time.Second},
	}
}

func (a artrabbitSource) Name() string { return a.name }

func (a artrabbitSource) Fetch(ctx context.Context) ([]event.Event, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: build request: %w", a.name, err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html")

	resp, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: fetch: %w", a.name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", a.name, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes))
	if err != nil {
		return nil, fmt.Errorf("%s: read: %w", a.name, err)
	}
	return parseArtRabbit(body, a.name, a.url)
}

var (
	arItemRe  = regexp.MustCompile(`(?s)<article\b[^>]*class="m_listing-item\b[^"]*"[^>]*>(.*?)</article>`)
	arLinkRe  = regexp.MustCompile(`<a\b[^>]*class="m_listing-link"[^>]*href="([^"]+)"`)
	arParaRe  = regexp.MustCompile(`(?s)<p\b[^>]*class="([^"]*)"[^>]*>(.*?)</p>`)
	arDashRe  = regexp.MustCompile(`\s*[–—-]\s*`)
	arTimeRe  = regexp.MustCompile(`,?\s*\d{1,2}[:.]\d{2}\b`) // ", 18:00" after a date
	arMonths  = map[string]time.Month{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}
	arTagStrp = regexp.MustCompile(`<[^>]*>`)
)

// parseArtRabbit converts a listing page into events. Items outside Bucharest,
// or without a title, link or readable dates, are skipped.
func parseArtRabbit(page []byte, sourceName, pageURL string) ([]event.Event, error) {
	base, err := url.Parse(pageURL)
	if err != nil {
		return nil, fmt.Errorf("%s: parse url: %w", sourceName, err)
	}

	var out []event.Event
	seen := make(map[string]bool)
	for _, m := range arItemRe.FindAllSubmatch(page, -1) {
		item := string(m[1])

		var kind, title, dates string
		var places []string // venue, then city
		for _, p := range arParaRe.FindAllStringSubmatch(item, -1) {
			class, text := p[1], arText(p[2])
			switch {
			case strings.Contains(class, "b_categorical-heading"):
				kind = text
			case strings.Contains(class, "mod--primary"):
				title = text
			case strings.Contains(class, "mod--colour"):
				dates = text
			case strings.Contains(class, "b_instructional-text"):
				places = append(places, text)
			}
		}
		if len(places) > 0 && !inBucharest(places[len(places)-1]) {
			continue
		}

		link := ""
		if l := arLinkRe.FindStringSubmatch(item); l != nil {
			link = resolve(base, html.UnescapeString(l[1]))
		}
		start, end, ok := parseDayRange(dates)
		if title == "" || link == "" || !ok {
			continue
		}
		venue := ""
		if len(places) > 1 {
			venue = places[0]
		}
		var tags []string
		if kind != "" {
			tags = []string{strings.ToLower(kind)}
		}

		e := event.Event{
			ID:     event.NewID(sourceName, link),
			Title:  title,
			Start:  start,
			End:    end,
			Venue:  venue,
			URL:    link,
			Tags:   tags,
			Source: sourceName,
		}
		if !seen[e.ID] {
			seen[e.ID] = true
			out = append(out, e)
		}
	}
	return out, nil
}

// arText is the plain text of an HTML fragment on one line.
func arText(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(arTagStrp.ReplaceAllString(s, " "))), " ")
}

// inBucharest reports whether a city line such as "Bucharest, Romania" or
// "București" names Bucharest.
func inBucharest(city string) bool {
	c := fold.String(city)
	return strings.Contains(c, "bucharest") || strings.Contains(c, "bucuresti")
}

// parseDayRange reads a day range as galleries write it: "24 Oct 2026 – 14
// Mar 2027", "13 November - 13 December 2026", and the shorter
// "24 Oct – 14 Mar 2027", "24 – 30 Oct 2026" and "05 Dec 2026" forms, with or
// without spaces around the dash, ignoring any time of day. The
// start is midnight on the first day and the end is the last second of the
// last day, in Bucharest time, so an exhibition stays on through its closing day.
func parseDayRange(s string) (start, end time.Time, ok bool) {
	s = arTimeRe.ReplaceAllString(s, "") // the listing is by day; a time, if any, is dropped
	parts := arDashRe.Split(strings.TrimSpace(s), 2)
	last, ok := arDay(parts[len(parts)-1], 0, 0)
	if !ok {
		return time.Time{}, time.Time{}, false
	}
	first := last
	if len(parts) == 2 {
		// Missing month and year on the first date come from the last one.
		first, ok = arDay(parts[0], last.Month(), last.Year())
		if !ok {
			return time.Time{}, time.Time{}, false
		}
		if first.After(last) { // "20 Dec – 10 Jan 2027": the first date is in the year before
			first = first.AddDate(-1, 0, 0)
		}
	}
	return first, time.Date(last.Year(), last.Month(), last.Day(), 23, 59, 59, 0, bucharest), true
}

// arDay parses "24 Oct 2026", "24 Oct" or "24", taking a missing month or year
// from the defaults. It returns midnight of that day in Bucharest.
func arDay(s string, month time.Month, year int) (time.Time, bool) {
	f := strings.Fields(s)
	if len(f) == 0 || len(f) > 3 {
		return time.Time{}, false
	}
	day, err := strconv.Atoi(f[0])
	if err != nil || day < 1 || day > 31 {
		return time.Time{}, false
	}
	if len(f) >= 2 {
		// Slice the lowercased word by its own length: lowercasing can change
		// the byte length (the Kelvin sign K becomes a one-byte k).
		lw := []rune(strings.ToLower(f[1]))
		m, ok := arMonths[string(lw[:min(3, len(lw))])]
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
	t := time.Date(year, month, day, 0, 0, 0, 0, bucharest)
	if t.Day() != day { // 31 Nov and the like
		return time.Time{}, false
	}
	return t, true
}
