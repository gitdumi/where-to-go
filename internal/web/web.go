// Package web serves the event browser page, its htmx fragment, and the RSS feeds.
package web

import (
	"bytes"
	"embed"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"bucharest-events/internal/config"
	"bucharest-events/internal/event"
	"bucharest-events/internal/feed"
	"bucharest-events/internal/filter"
	"bucharest-events/internal/store"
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
}

// New parses the embedded templates. It panics if they are invalid, which is a
// programming error that should show up immediately.
func New(cfg *config.Config, st *store.Store, horizon time.Duration, log *slog.Logger) *Server {
	tmpl := template.Must(template.New("").Funcs(template.FuncMap{"has": has}).ParseFS(templateFS, "templates/*.html"))
	return &Server{cfg: cfg, store: st, horizon: horizon, log: log, tmpl: tmpl}
}

// Register adds the page, fragment, feed and static routes to mux.
func (s *Server) Register(mux *http.ServeMux) {
	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err)
	}
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /{$}", s.handlePage)
	mux.HandleFunc("GET /events", s.handleEvents)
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
	Label  string
	Events []view
}

// page is the data for every template.
type page struct {
	Q          filter.Query
	Categories []string
	Sources    []string
	Whens      []option
	Days       []day
	Count      int
	FeedURL    string
}

var whenLabels = []option{
	{"", "Any time"},
	{"today", "Today"},
	{"weekend", "This weekend"},
	{"week", "Next 7 days"},
}

func (s *Server) handlePage(w http.ResponseWriter, r *http.Request) {
	q := filter.Parse(r.URL.Query(), s.cfg)
	events, err := s.matching(r, q)
	if err != nil {
		s.fail(w, "page", err)
		return
	}
	s.render(w, "page", s.pageData(q, events))
}

// handleEvents returns the results fragment for htmx and updates the browser
// URL to match the filters, so the view can be bookmarked.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	q := filter.Parse(r.URL.Query(), s.cfg)
	events, err := s.matching(r, q)
	if err != nil {
		s.fail(w, "events", err)
		return
	}
	push := "/"
	if enc := q.Values().Encode(); enc != "" {
		push = "/?" + enc
	}
	w.Header().Set("HX-Push-Url", push)
	s.render(w, "fragment", s.pageData(q, events))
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
		if discarded[e.ID] != q.ShowDiscarded {
			continue
		}
		if q.Match(s.cfg, e, now) {
			out = append(out, e)
		}
	}
	return out, nil
}

// eventID matches the hex SHA-256 IDs that event.NewID produces.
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

func (s *Server) pageData(q filter.Query, events []event.Event) page {
	feedURL := s.cfg.PublicURL + "/feed.xml"
	if enc := q.Values().Encode(); enc != "" {
		feedURL += "?" + enc
	}
	return page{
		Q:          q,
		Categories: s.cfg.CategoryNames(),
		Sources:    s.cfg.SourceNames(),
		Whens:      whenLabels,
		Days:       groupByDay(events, s.cfg),
		Count:      len(events),
		FeedURL:    feedURL,
	}
}

// groupByDay buckets events by Bucharest calendar day. Input must be sorted by start.
func groupByDay(events []event.Event, cfg *config.Config) []day {
	var days []day
	for _, e := range events {
		label := e.Start.In(feed.Bucharest).Format("Mon 02 Jan 2006")
		if len(days) == 0 || days[len(days)-1].Label != label {
			days = append(days, day{Label: label})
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
	if err := s.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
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
