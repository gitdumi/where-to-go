package source

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"bucharest-events/internal/event"
)

const (
	tribePerPage  = 50
	tribeMaxPages = 5 // safety cap: 250 events per scrape
)

// tribeSource reads The Events Calendar, a WordPress plugin, through its public
// REST API at {site}/wp-json/tribe/events/v1/events.
type tribeSource struct {
	name   string
	site   string
	client *http.Client
}

// NewTribeAPI returns a Source that reads upcoming events from a WordPress site
// running The Events Calendar, e.g. https://quantic.pub.
func NewTribeAPI(name, siteURL string) Source {
	return tribeSource{
		name:   name,
		site:   strings.TrimRight(siteURL, "/"),
		client: &http.Client{Timeout: 30 * time.Second},
	}
}

func (t tribeSource) Name() string { return t.name }

type tribeResponse struct {
	Events     []tribeEvent `json:"events"`
	TotalPages int          `json:"total_pages"`
}

// tribeEvent holds the fields we use. Venue and image are decoded as any
// because the API returns false or an empty list when they are missing.
type tribeEvent struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	URL         string `json:"url"`
	StartDate   string `json:"start_date"`
	EndDate     string `json:"end_date"`
	Timezone    string `json:"timezone"`
	Cost        string `json:"cost"`
	Venue       any    `json:"venue"`
	Image       any    `json:"image"`
}

func (t tribeSource) Fetch(ctx context.Context) ([]event.Event, error) {
	base, err := url.Parse(t.site)
	if err != nil {
		return nil, fmt.Errorf("%s: parse site url: %w", t.name, err)
	}

	var out []event.Event
	for page := 1; page <= tribeMaxPages; page++ {
		resp, err := t.fetchPage(ctx, page)
		if err != nil {
			return nil, err
		}
		for _, raw := range resp.Events {
			if e, ok := tribeToEvent(raw, t.name, base); ok {
				out = append(out, e)
			}
		}
		if page >= resp.TotalPages {
			break
		}
	}
	return out, nil
}

func (t tribeSource) fetchPage(ctx context.Context, page int) (tribeResponse, error) {
	endpoint := fmt.Sprintf("%s/wp-json/tribe/events/v1/events?per_page=%d&page=%d", t.site, tribePerPage, page)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return tribeResponse{}, fmt.Errorf("%s: build request: %w", t.name, err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := t.client.Do(req)
	if err != nil {
		return tribeResponse{}, fmt.Errorf("%s: fetch page %d: %w", t.name, page, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return tribeResponse{}, fmt.Errorf("%s: page %d: HTTP %d", t.name, page, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes))
	if err != nil {
		return tribeResponse{}, fmt.Errorf("%s: read page %d: %w", t.name, page, err)
	}
	var out tribeResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return tribeResponse{}, fmt.Errorf("%s: decode page %d: %w", t.name, page, err)
	}
	return out, nil
}

func tribeToEvent(raw tribeEvent, sourceName string, base *url.URL) (event.Event, bool) {
	title := html.UnescapeString(strings.TrimSpace(raw.Title))
	link := resolve(base, strings.TrimSpace(raw.URL))
	if title == "" || link == "" {
		return event.Event{}, false
	}

	// LoadLocation("") silently returns UTC, so only load a zone that is set.
	loc := bucharest
	if raw.Timezone != "" {
		if l, err := time.LoadLocation(raw.Timezone); err == nil {
			loc = l
		}
	}
	start, _ := parseLocal(raw.StartDate, loc)
	end, _ := parseLocal(raw.EndDate, loc)

	return event.Event{
		ID:          event.NewID(sourceName, link),
		Title:       title,
		Start:       start,
		End:         end,
		Venue:       tribeVenue(raw.Venue),
		URL:         link,
		Price:       strings.TrimSpace(raw.Cost),
		Image:       resolve(base, firstString(raw.Image)),
		Description: plain(raw.Description),
		Source:      sourceName,
	}, true
}

// tribeVenue returns the venue name, or the address if the name is missing.
func tribeVenue(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	if name := html.UnescapeString(str(m["venue"])); name != "" {
		return name
	}
	return html.UnescapeString(str(m["address"]))
}

// parseLocal reads the "2006-01-02 15:04:05" local time format the API uses.
func parseLocal(s string, loc *time.Location) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("2006-01-02 15:04:05", s, loc)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}
