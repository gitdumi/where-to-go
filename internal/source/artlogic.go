package source

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"where-to-go/internal/dayrange"
	"where-to-go/internal/event"
)

// artlogicSource reads the exhibitions page of a gallery website built on
// Artlogic, a common gallery platform, e.g. https://www.mobius-gallery.com/exhibitions/.
// The page lists every exhibition, past and coming, with a title, a day range,
// a short description and an image, so one request per scrape is enough. The
// venue is the gallery itself, named by the site's og:site_name.
type artlogicSource struct {
	name   string
	url    string
	client *http.Client
}

// NewArtlogic returns a Source for an Artlogic gallery's exhibitions page.
func NewArtlogic(name, exhibitionsURL string) Source {
	return artlogicSource{
		name:   name,
		url:    exhibitionsURL,
		client: &http.Client{Timeout: 30 * time.Second},
	}
}

func (a artlogicSource) Name() string { return a.name }

func (a artlogicSource) Fetch(ctx context.Context) ([]event.Event, error) {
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
	return parseArtlogic(body, a.name, a.url)
}

var (
	alItemRe     = regexp.MustCompile(`(?s)<li\b[^>]*>\s*<a\b[^>]*href="([^"]*/exhibitions/[^"]+)"[^>]*>(.*?)</a>`)
	alTitleRe    = regexp.MustCompile(`(?s)<h2[^>]*>(.*?)</h2>`)
	alDateRe     = regexp.MustCompile(`(?s)<span class="date">(.*?)</span>`)
	alDescRe     = regexp.MustCompile(`(?s)<span class="description[^"]*">(.*?)</span>`)
	alImageRe    = regexp.MustCompile(`\bdata-src="([^"]+)"`)
	alSiteNameRe = regexp.MustCompile(`<meta[^>]+property="og:site_name"[^>]+content="([^"]*)"`)
	alTitleTagRe = regexp.MustCompile(`(?s)<title>(.*?)</title>`)
	// Artlogic image URLs carry their width, e.g. /w_1200,c_limit,...; cards
	// need far less.
	alWidthRe = regexp.MustCompile(`/w_\d+,`)
)

// parseArtlogic converts an exhibitions page into events. Items without a
// title, link or readable day range are skipped. Past exhibitions are kept;
// the page shows only the running and coming ones.
func parseArtlogic(page []byte, sourceName, pageURL string) ([]event.Event, error) {
	base, err := url.Parse(pageURL)
	if err != nil {
		return nil, fmt.Errorf("%s: parse url: %w", sourceName, err)
	}
	venue := artlogicVenue(page)

	var out []event.Event
	seen := make(map[string]bool)
	for _, m := range alItemRe.FindAllSubmatch(page, -1) {
		link := resolve(base, html.UnescapeString(string(m[1])))
		item := m[2]

		title, dates := "", ""
		if t := alTitleRe.FindSubmatch(item); t != nil {
			title = arText(string(t[1]))
		}
		if d := alDateRe.FindSubmatch(item); d != nil {
			dates = arText(string(d[1]))
		}
		start, end, ok := dayrange.Parse(dates)
		if title == "" || link == "" || !ok {
			continue
		}
		desc := ""
		if d := alDescRe.FindSubmatch(item); d != nil {
			desc = plain(string(d[1]))
		}
		image := ""
		if img := alImageRe.FindSubmatch(item); img != nil {
			image = resolve(base, alWidthRe.ReplaceAllString(html.UnescapeString(string(img[1])), "/w_600,"))
		}

		e := event.Event{
			ID:          event.NewID(sourceName, link),
			Title:       title,
			Start:       start,
			End:         end,
			Venue:       venue,
			URL:         link,
			Image:       image,
			Description: desc,
			Tags:        []string{"exhibition"},
			Source:      sourceName,
		}
		if !seen[e.ID] {
			seen[e.ID] = true
			out = append(out, e)
		}
	}
	return out, nil
}

// artlogicVenue is the gallery's name: og:site_name, or failing that the part
// of the page title after its last "|" ("EXHIBITIONS | Mobius Gallery").
func artlogicVenue(page []byte) string {
	if m := alSiteNameRe.FindSubmatch(page); m != nil {
		if v := strings.TrimSpace(html.UnescapeString(string(m[1]))); v != "" {
			return v
		}
	}
	if m := alTitleTagRe.FindSubmatch(page); m != nil {
		t := html.UnescapeString(string(m[1]))
		if i := strings.LastIndex(t, "|"); i >= 0 {
			return strings.TrimSpace(t[i+1:])
		}
	}
	return ""
}
