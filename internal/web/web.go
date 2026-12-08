// Package web serves the event browser page, its htmx fragment, and the RSS feeds.
package web

import (
	"bytes"
	"embed"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"where-to-go/internal/config"
	"where-to-go/internal/event"
	"where-to-go/internal/feed"
	"where-to-go/internal/filter"
	"where-to-go/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// Server holds what the handlers need.
type Server struct {
	cfg     *config.Config
	store   *store.Store
	horizon time.Duration
	log     *slog.Logger
	tmpl    *template.Template

	refresher Refresher // nil hides the Refresh button

	// devDir, when set, makes templates and static files load from disk on
	// every request, so edits show up on a page reload without a rebuild.
	devDir string
}

// New parses the embedded templates. It panics if they are invalid, which is a
// programming error that should show up immediately.
func New(cfg *config.Config, st *store.Store, horizon time.Duration, log *slog.Logger) *Server {
	s := &Server{cfg: cfg, store: st, horizon: horizon, log: log}
	s.tmpl = template.Must(template.New("").Funcs(s.funcs()).ParseFS(templateFS, "templates/*.html"))
	return s
}

// catPalette is how many category colours app.css defines (cat-0 … cat-5).
const catPalette = 6

// funcs are the template helpers. catClass gives each category its colour: the
// categories are numbered in sorted order, so every category gets its own colour
// until the palette wraps.
func (s *Server) funcs() template.FuncMap {
	index := make(map[string]int)
	for i, name := range s.cfg.CategoryNames() {
		index[name] = i
	}
	return template.FuncMap{
		"has": has,
		"catClass": func(name string) string {
			return "cat-" + strconv.Itoa(index[name]%catPalette)
		},
	}
}

// Refresher runs scrapes on demand for the page's Refresh button.
type Refresher interface {
	StartRefresh() bool // starts a background scrape; false if one is already running
	Refreshing() bool   // reports whether a scrape is in progress
}

// SetRefresher enables the Refresh button. Call it before Register.
func (s *Server) SetRefresher(r Refresher) {
	s.refresher = r
}

// UseDiskAssets makes the server read templates and static files from dir
// (the internal/web directory) instead of the copies built into the binary.
// It is for development. Call it before Register.
func (s *Server) UseDiskAssets(dir string) {
	s.devDir = dir
}

// templates returns the parsed templates. In development mode it re-parses
// them from disk, so template edits show up without a restart.
func (s *Server) templates() *template.Template {
	if s.devDir == "" {
		return s.tmpl
	}
	t, err := template.New("").Funcs(s.funcs()).ParseGlob(filepath.Join(s.devDir, "templates", "*.html"))
	if err != nil {
		s.log.Error("parse templates", "err", err)
		return s.tmpl
	}
	return t
}

// Register adds the page, fragment, feed and static routes to mux.
func (s *Server) Register(mux *http.ServeMux) {
	var static fs.FS
	if s.devDir != "" {
		static = os.DirFS(filepath.Join(s.devDir, "static"))
	} else {
		sub, err := fs.Sub(staticFS, "static")
		if err != nil {
			panic(err)
		}
		static = sub
	}
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /{$}", s.handlePage)
	mux.HandleFunc("GET /events", s.handleEvents)
	mux.HandleFunc("GET /events/more", s.handleMore)
	if s.refresher != nil {
		mux.HandleFunc("POST /events/refresh", s.handleRefresh)
		mux.HandleFunc("GET /events/refresh", s.handleRefreshStatus)
	}
	mux.HandleFunc("POST /events/{id}/discard", s.handleDiscard)
	mux.HandleFunc("POST /events/{id}/restore", s.handleRestore)
	mux.HandleFunc("GET /feed.xml", s.handleFeed)
	mux.HandleFunc("GET /{category}", s.handleCategoryFeed)
}

type option struct{ Value, Label string }

type view struct {
	Event      event.Event
	When       string
	Categories []string
}

type day struct {
	Label     string
	Events    []view
	Continued bool // the day started on the previous page, so the heading is not repeated
}

// page is the data for every template.
type page struct {
	Q          filter.Query
	Categories []string
	Sources    []string
	Venues     []venueOption
	Whens      []option
	Days       []day
	Count      int
	HasMore    bool   // another page follows
	NextURL    string // htmx URL that loads the next page
	CanRefresh bool   // show the Refresh button
	Refreshing bool   // a scrape is in progress
}

var whenLabels = []option{
	{"", "Anytime"},
	{"today", "Today"},
	{"weekend", "This weekend"},
	{"week", "Next 7 days"},
	{"30days", "Next 30 days"},
}

func (s *Server) handlePage(w http.ResponseWriter, r *http.Request) {
	q := filter.Parse(r.URL.Query(), s.cfg)
	events, venues, err := s.listing(r, q)
	if err != nil {
		s.fail(w, "page", err)
		return
	}
	s.render(w, "page", s.pageData(q, events, venues, pageNum(r)))
}

// handleEvents returns the results fragment for htmx and updates the browser
// URL to match the filters, so the view can be bookmarked.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	q := filter.Parse(r.URL.Query(), s.cfg)
	events, venues, err := s.listing(r, q)
	if err != nil {
		s.fail(w, "events", err)
		return
	}
	push := "/"
	if enc := q.Values().Encode(); enc != "" {
		push = "/?" + enc
	}
	w.Header().Set("HX-Push-Url", push)
	s.render(w, "fragment", s.pageData(q, events, venues, pageNum(r)))
}

// handleMore returns the next page's cards for the infinite scroll. It does not
// change the browser URL or the feed link.
func (s *Server) handleMore(w http.ResponseWriter, r *http.Request) {
	q := filter.Parse(r.URL.Query(), s.cfg)
	events, venues, err := s.listing(r, q)
	if err != nil {
		s.fail(w, "more", err)
		return
	}
	s.render(w, "moreResults", s.pageData(q, events, venues, pageNum(r)))
}

// pageNum reads the 1-based page number from the request, defaulting to 1.
func pageNum(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil || n < 1 {
		return 1
	}
	return n
}

func (s *Server) handleFeed(w http.ResponseWriter, r *http.Request) {
	s.writeFeed(w, r, filter.Parse(r.URL.Query(), s.cfg), "Bucharest events")
}

// handleCategoryFeed serves one category, e.g. /music.
func (s *Server) handleCategoryFeed(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("category")
	if !s.cfg.HasCategory(name) {
		http.NotFound(w, r)
		return
	}
	s.writeFeed(w, r, filter.Query{Categories: []string{name}}, "Bucharest events: "+name)
}

func (s *Server) writeFeed(w http.ResponseWriter, r *http.Request, q filter.Query, title string) {
	events, err := s.matching(r, q)
	if err != nil {
		s.fail(w, "feed", err)
		return
	}
	for i := range events {
		events[i].Tags = s.cfg.CategoriesOf(events[i])
	}
	body, err := feed.RSS(title, s.cfg.PublicURL, "Upcoming events in Bucharest", events)
	if err != nil {
		s.fail(w, "feed", err)
		return
	}
	w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	w.Write([]byte(body))
}

// matching returns the upcoming, non-excluded events that pass q, soonest first.
// Discarded events are left out unless q.ShowDiscarded asks for only those.
func (s *Server) matching(r *http.Request, q filter.Query) ([]event.Event, error) {
	all, err := s.store.All(r.Context())
	if err != nil {
		return nil, err
	}
	discarded, err := s.store.DiscardedIDs(r.Context())
	if err != nil {
		return nil, err
	}
	now := time.Now()
	var out []event.Event
	for _, e := range s.cfg.Filters.Apply(feed.Upcoming(all, now, s.horizon)) {
		if !s.cfg.SourceEnabled(e.Source) || discarded[e.ID] != q.ShowDiscarded {
			continue
		}
		if q.Match(s.cfg, e, now) {
			out = append(out, e)
		}
	}
	return out, nil
}

// eventID matches the hex SHA-256 IDs that event.NewID produces.
// handleRefresh starts a scrape from the page's Refresh button and answers
// with the button in its busy state, which polls handleRefreshStatus.
func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	// Same forgery check as discard: only htmx sends HX-Request.
	if r.Header.Get("HX-Request") != "true" {
		http.Error(w, "htmx requests only", http.StatusBadRequest)
		return
	}
	s.refresher.StartRefresh() // if one is already running, just show its progress
	s.render(w, "refresh", true)
}

// handleRefreshStatus is polled while a scrape runs. Once it is done it
// returns the idle button and fires a "refreshed" event, which reloads the
// results with the current filters.
func (s *Server) handleRefreshStatus(w http.ResponseWriter, r *http.Request) {
	busy := s.refresher.Refreshing()
	if !busy {
		w.Header().Set("HX-Trigger", "refreshed")
	}
	s.render(w, "refresh", busy)
}

var eventID = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (s *Server) handleDiscard(w http.ResponseWriter, r *http.Request) {
	s.setDiscarded(w, r, true)
}

func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	s.setDiscarded(w, r, false)
}

// setDiscarded changes an event's discard state. It answers with an empty
// body, which htmx uses to remove the event's card from the page.
func (s *Server) setDiscarded(w http.ResponseWriter, r *http.Request, discard bool) {
	// Only htmx sends HX-Request. A plain cross-site form cannot set it, so this
	// blocks forged requests from other websites.
	if r.Header.Get("HX-Request") != "true" {
		http.Error(w, "htmx requests only", http.StatusBadRequest)
		return
	}
	id := r.PathValue("id")
	if !eventID.MatchString(id) {
		http.Error(w, "bad event id", http.StatusBadRequest)
		return
	}
	var err error
	if discard {
		err = s.store.Discard(r.Context(), id)
	} else {
		err = s.store.Restore(r.Context(), id)
	}
	if err != nil {
		s.fail(w, "discard", err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) pageData(q filter.Query, events []event.Event, venues []venueOption, n int) page {
	start, end := pageBounds(len(events), n, s.cfg.PageSize)
	prevLabel := ""
	if start > 0 {
		prevLabel = dayLabel(events[start-1].Start)
	}
	next := q.Values()
	next.Set("page", strconv.Itoa(n+1))
	return page{
		Q:          q,
		Categories: s.cfg.CategoryNames(),
		Sources:    s.cfg.SourceNames(),
		Venues:     venues,
		Whens:      whenLabels,
		Days:       groupByDay(events[start:end], s.cfg, prevLabel),
		Count:      len(events),
		HasMore:    end < len(events),
		NextURL:    "/events/more?" + next.Encode(),
		CanRefresh: s.refresher != nil,
		Refreshing: s.refresher != nil && s.refresher.Refreshing(),
	}
}

// pageBounds returns the [start, end) range of events on 1-based page n.
// A size of zero or less means no paging.
func pageBounds(total, n, size int) (int, int) {
	if size <= 0 {
		return 0, total
	}
	if n > total/size+1 {
		return total, total
	}
	start := (n - 1) * size
	end := start + size
	if end > total {
		end = total
	}
	return start, end
}

// venueOption is one entry of the venue dropdown.
type venueOption struct {
	Name  string
	Count int
}

// listing returns the events for the page and the venue dropdown. The dropdown
// is built from events matching the other filters, so it only offers venues
// that have results. The venue filter is applied after that.
func (s *Server) listing(r *http.Request, q filter.Query) ([]event.Event, []venueOption, error) {
	base := q
	base.Venue = ""
	events, err := s.matching(r, base)
	if err != nil {
		return nil, nil, err
	}
	venues := venueOptions(events)

	if q.Venue == "" {
		return events, venues, nil
	}
	// Keep a selected venue in the dropdown even if no current event has it,
	// so the user can see which filter is active.
	found := false
	for _, v := range venues {
		if strings.EqualFold(v.Name, q.Venue) {
			found = true
			break
		}
	}
	if !found {
		venues = append(venues, venueOption{Name: q.Venue})
	}

	var kept []event.Event
	for _, e := range events {
		if strings.EqualFold(strings.TrimSpace(e.Venue), q.Venue) {
			kept = append(kept, e)
		}
	}
	return kept, venues, nil
}

// venueOptions counts events per venue, case-insensitively, sorted by name.
func venueOptions(events []event.Event) []venueOption {
	byKey := make(map[string]*venueOption)
	for _, e := range events {
		name := strings.TrimSpace(e.Venue)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if v, ok := byKey[key]; ok {
			v.Count++
		} else {
			byKey[key] = &venueOption{Name: name, Count: 1}
		}
	}
	out := make([]venueOption, 0, len(byKey))
	for _, v := range byKey {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// dayLabel is the Bucharest calendar day heading for t.
func dayLabel(t time.Time) string {
	return t.In(feed.Bucharest).Format("Mon 02 Jan 2006")
}

// groupByDay buckets events by Bucharest calendar day. Input must be sorted by start.
// prevLabel is the day of the last event on the previous page, if any.
func groupByDay(events []event.Event, cfg *config.Config, prevLabel string) []day {
	var days []day
	for _, e := range events {
		label := dayLabel(e.Start)
		if len(days) == 0 || days[len(days)-1].Label != label {
			days = append(days, day{Label: label, Continued: len(days) == 0 && label == prevLabel})
		}
		d := &days[len(days)-1]
		d.Events = append(d.Events, view{
			Event:      e,
			When:       feed.FormatWhen(e.Start, e.End),
			Categories: cfg.CategoriesOf(e),
		})
	}
	return days
}

func (s *Server) render(w http.ResponseWriter, name string, data any) {
	var buf bytes.Buffer
	if err := s.templates().ExecuteTemplate(&buf, name, data); err != nil {
		s.fail(w, name, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(buf.Bytes())
}

func (s *Server) fail(w http.ResponseWriter, what string, err error) {
	s.log.Error("web handler", "handler", what, "err", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

func has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
