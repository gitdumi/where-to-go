package sites

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
)

// NewEventbook returns a source for eventbook.ro. Eventbook's listing pages are
// built in the browser and its API is disallowed by robots.txt, so event URLs
// come from the site's public /feed/ export. Each event's details come from its
// page's schema.org markup.
func NewEventbook(name, siteURL string, log *slog.Logger) *site {
	s := newSite(name, siteURL, discoverEventbook, log)
	s.tags = eventbookSection
	s.descDiv = divWithClass("event-info-text") // credits (director, cast, genre) and the full synopsis
	return s
}

// eventbookSection tags an event with the site section in its URL, e.g. "film"
// for /film/bilete-naza or "theater" for /theater/bilete-x. Category keywords
// can then match it. The catch-all "other" section is left out.
func eventbookSection(pageURL string) []string {
	u, err := url.Parse(pageURL)
	if err != nil {
		return nil
	}
	section, rest, ok := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
	if !ok || !strings.HasPrefix(rest, "bilete-") || section == "" || section == "other" {
		return nil
	}
	return []string{section}
}

// eventbookPath matches event paths such as /film/bilete-title?p=123. It matches
// the path only, so it works with absolute URLs in the export.
var eventbookPath = regexp.MustCompile(`/[a-z]+/bilete-[^\s",<>]+\?p=\d+`)

func discoverEventbook(ctx context.Context, s *site) ([]string, error) {
	body, err := s.get(ctx, s.base+"/feed/")
	if err != nil {
		return nil, err
	}
	base, err := url.Parse(s.base)
	if err != nil {
		return nil, fmt.Errorf("parse base: %w", err)
	}
	return uniqueResolved(base, eventbookPath.FindAllString(string(body), -1)), nil
}

// NewIabilet returns a source for iabilet.ro. The listing URL in config (for
// example https://www.iabilet.ro/bilete-concerte) is paged with ?page=N.
func NewIabilet(name, listingURL string, log *slog.Logger) *site {
	s := newSite(name, listingURL, discoverIabilet, log)
	s.descDiv = divWithClass("event-detail")
	return s
}

// iabiletLink matches event links on listing pages. Venue pages (-venue-N) are
// excluded in code.
var iabiletLink = regexp.MustCompile(`href="(/bilete-[a-z0-9-]+-\d+/)[^"]*"`)

// maxListingPages stops a listing crawl even if pages keep producing links.
const maxListingPages = 5

func discoverIabilet(ctx context.Context, s *site) ([]string, error) {
	base, err := url.Parse(s.base)
	if err != nil {
		return nil, fmt.Errorf("parse base: %w", err)
	}

	var out []string
	seen := make(map[string]bool)
	for page := 1; page <= maxListingPages; page++ {
		listing := s.base
		if page > 1 {
			listing = fmt.Sprintf("%s?page=%d", s.base, page)
		}
		body, err := s.get(ctx, listing)
		if err != nil {
			if page == 1 {
				return nil, err
			}
			break // later pages failing just ends the crawl
		}

		added := 0
		for _, m := range iabiletLink.FindAllSubmatch(body, -1) {
			path := string(m[1])
			if strings.Contains(path, "-venue-") {
				continue
			}
			full := resolve(base, path)
			if full != "" && !seen[full] {
				seen[full] = true
				out = append(out, full)
				added++
			}
		}
		if added == 0 {
			break
		}
	}
	return out, nil
}

func uniqueResolved(base *url.URL, refs []string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, ref := range refs {
		u := resolve(base, ref)
		if u != "" && !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	return out
}
