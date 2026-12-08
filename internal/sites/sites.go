// Package sites scrapes event sites that have no feed or API we can use.
//
// It is deliberately separate from internal/source, so the RSS-based sources
// are unaffected by anything here. Each site works in two steps: a discovery
// step lists event page URLs, then each event page's schema.org Event markup
// gives the details. Requests are rate limited and detail pages are cached.
package sites

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"where-to-go/internal/event"
	"where-to-go/internal/fold"
	"where-to-go/internal/htmltext"
)

const (
	userAgent        = "where-to-go/0.1 (personal event feed; contact: owner)"
	defaultGap       = time.Second // minimum time between requests to one site
	cacheTTL         = 24 * time.Hour
	maxDetailFetches = 400 // detail pages fetched per run; cached pages don't count
	maxBodyBytes     = 10 << 20
)

// discoverFunc returns absolute event page URLs for a site.
type discoverFunc func(ctx context.Context, s *site) ([]string, error)

// site is a scraped source. It implements source.Source.
type site struct {
	name     string
	base     string // site root or listing URL from config
	discover discoverFunc
	tags     func(pageURL string) []string // optional: the site's own labels for an event page
	// descDiv, when set, finds the opening tag of the page element that holds
	// the full description (see divWithClass). The schema.org description is
	// often cut short (Eventbook's stops at 300 characters), so the longer of
	// the two is kept.
	descDiv *regexp.Regexp
	// refine, when set, adjusts an event read from its page, given the whole
	// page (e.g. Zile și Nopți, whose exhibition dates need the page's text).
	refine func(page []byte, e *event.Event)
	client *http.Client
	gap    time.Duration
	log    *slog.Logger

	mu      sync.Mutex
	lastReq time.Time
	cache   map[string]cacheEntry
}

type cacheEntry struct {
	ev   event.Event
	keep bool // false for events outside Bucharest, so they are not refetched
	at   time.Time
}

func newSite(name, base string, discover discoverFunc, log *slog.Logger) *site {
	if log == nil {
		log = slog.Default()
	}
	return &site{
		name:     name,
		base:     strings.TrimRight(base, "/"),
		discover: discover,
		client:   &http.Client{Timeout: 30 * time.Second},
		gap:      defaultGap,
		cache:    make(map[string]cacheEntry),
		log:      log,
	}
}

func (s *site) Name() string { return s.name }

// Fetch returns the Bucharest events currently listed on the site. Detail pages
// that fail to load are skipped and logged; only a discovery failure is returned
// as an error.
func (s *site) Fetch(ctx context.Context) ([]event.Event, error) {
	urls, err := s.discover(ctx, s)
	if err != nil {
		return nil, fmt.Errorf("%s: discover: %w", s.name, err)
	}

	var out []event.Event
	var todo []string
	cachedHits := 0
	for _, u := range urls {
		if c, ok := s.cached(u); ok {
			cachedHits++
			if c.keep {
				out = append(out, c.ev)
			}
			continue
		}
		todo = append(todo, u)
	}
	if len(todo) > maxDetailFetches {
		todo = todo[:maxDetailFetches]
	}
	s.log.Info("discovered event pages", "source", s.name,
		"urls", len(urls), "cached", cachedHits, "to_fetch", len(todo))

	failed := 0
	for i, u := range todo {
		ev, locality, street, err := s.fetchDetail(ctx, u)
		if err != nil {
			if ctx.Err() != nil {
				s.log.Warn("stopped early", "source", s.name, "done", i, "of", len(todo), "err", ctx.Err())
				return out, ctx.Err()
			}
			failed++
			s.log.Warn("event page failed", "source", s.name, "url", u, "err", err)
			continue
		}
		keep := inBucharest(locality, street)
		s.store(u, cacheEntry{ev: ev, keep: keep, at: time.Now()})
		if keep {
			out = append(out, ev)
		}
		if (i+1)%25 == 0 || i+1 == len(todo) {
			s.log.Info("progress", "source", s.name, "done", i+1, "of", len(todo), "bucharest_events", len(out))
		}
	}
	s.log.Info("source done", "source", s.name, "events", len(out), "failed_pages", failed)
	return out, nil
}

func (s *site) cached(u string) (cacheEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cache[u]
	if !ok || time.Since(c.at) > cacheTTL {
		return cacheEntry{}, false
	}
	return c, true
}

func (s *site) store(u string, c cacheEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cache[u] = c
}

// get fetches a URL, waiting so that requests to one site are at least gap apart.
func (s *site) get(ctx context.Context, u string) ([]byte, error) {
	s.mu.Lock()
	wait := s.gap - time.Since(s.lastReq)
	if wait < 0 {
		wait = 0
	}
	s.lastReq = time.Now().Add(wait)
	s.mu.Unlock()

	if wait > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/json,text/csv;q=0.9,*/*;q=0.8")

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", u, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: HTTP %d", u, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", u, err)
	}
	return body, nil
}

// fetchDetail loads an event page and returns its event, plus the locality and
// street address used to decide whether it is in Bucharest.
func (s *site) fetchDetail(ctx context.Context, u string) (event.Event, string, string, error) {
	body, err := s.get(ctx, u)
	if err != nil {
		return event.Event{}, "", "", err
	}
	base, err := url.Parse(u)
	if err != nil {
		return event.Event{}, "", "", fmt.Errorf("parse %s: %w", u, err)
	}
	obj, ok := findEvent(body)
	if !ok {
		return event.Event{}, "", "", fmt.Errorf("no Event markup at %s", u)
	}

	name := html.UnescapeString(str(obj["name"]))
	link := resolve(base, str(obj["url"]))
	if link == "" {
		link = u
	}
	if name == "" {
		return event.Event{}, "", "", fmt.Errorf("event at %s has no name", u)
	}

	loc, _ := obj["location"].(map[string]any)
	addr, _ := loc["address"].(map[string]any)
	locality := str(addr["addressLocality"])
	street := str(addr["streetAddress"])
	venue := html.UnescapeString(str(loc["name"]))

	start, _ := parseEventTime(str(obj["startDate"]))
	end, _ := parseEventTime(str(obj["endDate"]))
	if len(str(obj["endDate"])) == len("2006-01-02") && !end.IsZero() {
		end = end.Add(24*time.Hour - time.Second) // a date-only end lasts through that day
	}

	var tags []string
	if s.tags != nil {
		tags = s.tags(u)
	}

	desc := plain(str(obj["description"]))
	if s.descDiv != nil {
		if full := plain(innerDiv(body, s.descDiv)); len(full) > len(desc) {
			desc = full
		}
	}

	ev := event.Event{
		ID:          event.NewID(s.name, link),
		Title:       name,
		Start:       start,
		End:         end,
		Venue:       venue,
		URL:         link,
		Price:       price(obj["offers"]),
		Image:       imageSource(resolve(base, firstString(obj["image"]))),
		Description: desc,
		Tags:        tags,
		Source:      s.name,
	}
	if s.refine != nil {
		s.refine(body, &ev)
	}
	return ev, locality, street, nil
}

// allEvents returns every schema.org Event object in the page's JSON-LD, in
// page order. Some sites list one per opening day of the same exhibition.
func allEvents(page []byte) []map[string]any {
	var out []map[string]any
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case []any:
			for _, i := range x {
				walk(i)
			}
		case map[string]any:
			if t, _ := x["@type"].(string); strings.HasSuffix(t, "Event") {
				out = append(out, x)
			}
			if g, ok := x["@graph"]; ok {
				walk(g)
			}
		}
	}
	for _, m := range jsonLDRe.FindAllSubmatch(page, -1) {
		var doc any
		if json.Unmarshal(m[1], &doc) == nil {
			walk(doc)
		}
	}
	return out
}

// findEvent returns the first schema.org Event object in the page's JSON-LD.
func findEvent(page []byte) (map[string]any, bool) {
	for _, m := range jsonLDRe.FindAllSubmatch(page, -1) {
		var doc any
		if err := json.Unmarshal(m[1], &doc); err != nil {
			continue
		}
		if obj, ok := walkEvent(doc); ok {
			return obj, true
		}
	}
	return nil, false
}

func walkEvent(v any) (map[string]any, bool) {
	switch x := v.(type) {
	case []any:
		for _, i := range x {
			if obj, ok := walkEvent(i); ok {
				return obj, true
			}
		}
	case map[string]any:
		if t, _ := x["@type"].(string); strings.HasSuffix(t, "Event") {
			return x, true
		}
		if g, ok := x["@graph"]; ok {
			return walkEvent(g)
		}
	}
	return nil, false
}

// inBucharest reports whether the locality (or, if missing, the street address)
// names Bucharest. Diacritics are ignored, so "București" matches too.
func inBucharest(locality, street string) bool {
	text := locality
	if strings.TrimSpace(text) == "" {
		text = street
	}
	n := fold.String(text)
	return strings.Contains(n, "bucuresti") || strings.Contains(n, "bucharest")
}

// divWithClass returns a pattern for the opening tag of a <div> whose class
// list includes class as a whole word. Scrapers build it once.
func divWithClass(class string) *regexp.Regexp {
	return regexp.MustCompile(`<div\b[^>]*\bclass="(?:[^"]*\s)?` + regexp.QuoteMeta(class) + `(?:\s[^"]*)?"[^>]*>`)
}

// innerDiv returns the HTML inside the first <div> whose opening tag matches
// open (see divWithClass), or "" if there is none. Nested divs are matched up,
// so the whole element is returned, not just the text up to its first inner </div>.
func innerDiv(page []byte, open *regexp.Regexp) string {
	loc := open.FindIndex(page)
	if loc == nil {
		return ""
	}
	rest := page[loc[1]:]
	depth := 1
	for _, m := range divTagRe.FindAllSubmatchIndex(rest, -1) {
		if m[2] != m[3] { // a closing tag: the "/" group matched
			depth--
		} else {
			depth++
		}
		if depth == 0 {
			return string(rest[:m[0]])
		}
	}
	return "" // unbalanced markup: better nothing than half the page
}

var (
	divTagRe = regexp.MustCompile(`<(/?)div\b[^>]*>`)
	jsonLDRe = regexp.MustCompile(`(?s)<script[^>]*type="application/ld\+json"[^>]*>(.*?)</script>`)
)

func str(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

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
	if p == "0" || p == "0.0" {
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

// imageSource unwraps an image CDN proxy URL, such as
// https://imgcdn.example/<key>/<options>/https%3A%2F%2Fsite.example%2Fimg.jpg,
// back to the original image. iabilet's markup uses these, and the proxy returns
// HTTP 400 for some of them, while the original image loads. Other URLs are
// returned unchanged.
// proxyMarker finds the encoded original address in a proxy URL, in either case.
var proxyMarker = regexp.MustCompile(`(?i)/https%3A%2F%2F`)

func imageSource(u string) string {
	loc := proxyMarker.FindStringIndex(u)
	if loc == nil {
		return u
	}
	orig, err := url.PathUnescape(u[loc[0]+1:])
	if err != nil || !strings.HasPrefix(orig, "https://") {
		return u
	}
	return orig
}

// parseEventTime accepts RFC 3339 timestamps and date-only values. Date-only
// values are read as Bucharest midnight.
func parseEventTime(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	bucharest, err := time.LoadLocation("Europe/Bucharest")
	if err != nil {
		bucharest = time.UTC
	}
	if t, err := time.ParseInLocation("2006-01-02", s, bucharest); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func plain(s string) string {
	return htmltext.Text(s)
}
