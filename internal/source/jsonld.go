package source

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata" // embedded tz database for Europe/Bucharest

	"where-to-go/internal/event"
	"where-to-go/internal/htmltext"
)

const (
	userAgent    = "where-to-go/0.1 (personal event feed; contact: owner)"
	maxPageBytes = 10 << 20
)

var (
	ldJSONRe  = regexp.MustCompile(`(?s)<script[^>]*type="application/ld\+json"[^>]*>(.*?)</script>`)
	bucharest = loadLocation("Europe/Bucharest")
)

func loadLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}

// ParseJSONLD extracts schema.org Event objects from an HTML page's
// <script type="application/ld+json"> blocks. Events are found at top level,
// inside arrays, @graph, ItemList/ListItem, and any "*Event" type.
// Malformed blocks and events without a name or URL are skipped.
func ParseJSONLD(page []byte, sourceName, baseURL string) ([]event.Event, error) {
	base, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse base url: %w", err)
	}

	var out []event.Event
	seen := make(map[string]bool)
	for _, m := range ldJSONRe.FindAllSubmatch(page, -1) {
		var doc any
		if err := json.Unmarshal(m[1], &doc); err != nil {
			continue
		}
		walk(doc, func(obj map[string]any) {
			e, ok := toEvent(obj, sourceName, base)
			if !ok || seen[e.ID] {
				return
			}
			seen[e.ID] = true
			out = append(out, e)
		})
	}
	return out, nil
}

func walk(v any, fn func(map[string]any)) {
	switch x := v.(type) {
	case []any:
		for _, item := range x {
			walk(item, fn)
		}
	case map[string]any:
		switch t, _ := x["@type"].(string); {
		case t == "ItemList":
			walk(x["itemListElement"], fn)
		case t == "ListItem":
			walk(x["item"], fn)
		case strings.HasSuffix(t, "Event"):
			fn(x)
		}
		if g, ok := x["@graph"]; ok {
			walk(g, fn)
		}
	}
}

func toEvent(obj map[string]any, sourceName string, base *url.URL) (event.Event, bool) {
	name := html.UnescapeString(str(obj["name"]))
	link := resolve(base, str(obj["url"]))
	if name == "" || link == "" {
		return event.Event{}, false
	}
	start, _ := parseTime(str(obj["startDate"]))
	end, _ := parseEnd(str(obj["endDate"]))

	return event.Event{
		ID:          event.NewID(sourceName, link),
		Title:       name,
		Start:       start,
		End:         end,
		Venue:       html.UnescapeString(venue(obj["location"])),
		URL:         link,
		Price:       price(obj["offers"]),
		Image:       resolve(base, firstString(obj["image"])),
		Description: plain(str(obj["description"])),
		Source:      sourceName,
	}, true
}

func str(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

// firstString returns v if it is a string, the first string of a list, or
// the "url" of an ImageObject.
func firstString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		for _, i := range x {
			if s := firstString(i); s != "" {
				return s
			}
		}
	case map[string]any:
		return str(x["url"])
	}
	return ""
}

func venue(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case []any:
		if len(x) > 0 {
			return venue(x[0])
		}
	case map[string]any:
		if n := str(x["name"]); n != "" {
			return n
		}
		if addr, ok := x["address"].(map[string]any); ok {
			return str(addr["streetAddress"])
		}
	}
	return ""
}

func price(v any) string {
	if arr, ok := v.([]any); ok && len(arr) > 0 {
		v = arr[0]
	}
	m, ok := v.(map[string]any)
	if !ok || m["price"] == nil {
		return ""
	}
	p := fmt.Sprint(m["price"])
	if p == "0" {
		return "free"
	}
	if c := str(m["priceCurrency"]); c != "" {
		p += " " + c
	}
	return p
}

func resolve(base *url.URL, ref string) string {
	if ref == "" {
		return ""
	}
	u, err := base.Parse(ref)
	if err != nil {
		return ""
	}
	return u.String()
}

// parseTime accepts RFC 3339 timestamps, and date or local date-time strings
// with no zone, which are read as Bucharest local time.
func parseTime(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, true
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, bucharest); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// parseEnd is parseTime for an end date: a date without a time means the end
// of that day, so a show is still on during its last day.
func parseEnd(s string) (time.Time, bool) {
	t, ok := parseTime(s)
	if ok && len(strings.TrimSpace(s)) == len("2006-01-02") {
		t = t.Add(24*time.Hour - time.Second)
	}
	return t, ok
}

// plain turns an HTML description into text, keeping its paragraphs.
func plain(s string) string {
	return htmltext.Text(s)
}

// pageSource fetches one HTML page and extracts its JSON-LD events.
type pageSource struct {
	name   string
	url    string
	client *http.Client
}

// NewJSONLDPage returns a Source that fetches pageURL and reads its schema.org
// Event JSON-LD. Use it for any site that publishes that markup.
func NewJSONLDPage(name, pageURL string) Source {
	return pageSource{
		name:   name,
		url:    pageURL,
		client: &http.Client{Timeout: 30 * time.Second},
	}
}

func (p pageSource) Name() string { return p.name }

func (p pageSource) Fetch(ctx context.Context) ([]event.Event, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.url, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: build request: %w", p.name, err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html")

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: fetch: %w", p.name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", p.name, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes))
	if err != nil {
		return nil, fmt.Errorf("%s: read body: %w", p.name, err)
	}
	events, err := ParseJSONLD(body, p.name, p.url)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p.name, err)
	}
	return events, nil
}
