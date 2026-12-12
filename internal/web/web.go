// Package web serves the event browser page, its htmx fragment, and the RSS feeds.
package web

import (
	"bytes"
	"context"
	"embed"
	"html/template"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"where-to-go/internal/config"
	"where-to-go/internal/dedupe"
	"where-to-go/internal/event"
	"where-to-go/internal/feed"
	"where-to-go/internal/filter"
	"where-to-go/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// Go doesn't know the web app manifest's extension, and on Linux it depends on
// the system's mime.types, so register it for the home-screen install.
func init() {
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
}

// Server holds what the handlers need.
type Server struct {
	cfg     *config.Config
	store   *store.Store
	horizon time.Duration
	log     *slog.Logger
	tmpl    *template.Template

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
		"section": func(id, label string, events []view, autoOpen bool) section {
			return section{ID: id, Label: label, Events: events, AutoOpen: autoOpen}
		},
		"catClass": func(name string) string {
			return "cat-" + strconv.Itoa(index[name]%catPalette)
		},
	}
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
	mux.Handle("GET /static/", revalidate(http.StripPrefix("/static/", http.FileServerFS(static))))
	mux.HandleFunc("GET /{$}", s.handlePage)
	mux.HandleFunc("GET /events", s.handleEvents)
	mux.HandleFunc("GET /events/more", s.handleMore)
	mux.HandleFunc("GET /events/{id}", s.handleDetail)
	mux.HandleFunc("POST /events/{id}/discard", s.handleDiscard)
	mux.HandleFunc("POST /events/{id}/restore", s.handleRestore)
	mux.HandleFunc("POST /events/{id}/favorite", s.handleFavorite)
	mux.HandleFunc("POST /events/{id}/unfavorite", s.handleUnfavorite)
	mux.HandleFunc("GET /feed.xml", s.handleFeed)
	mux.HandleFunc("GET /{category}", s.handleCategoryFeed)
}

// revalidate makes browsers check for a newer copy of a static file on every
// page load instead of reusing a cached one. Without it, a browser can keep an
// old app.css after an update, so new markup shows without its styles.
// Unchanged files are answered with 304 Not Modified, so this costs little.
func revalidate(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		h.ServeHTTP(w, r)
	})
}

type option struct{ Value, Label string }

type view struct {
	Event      event.Event
	When       string
	Categories []string
	Primary    string // category for the placeholder icon and colour (see config.PrimaryCategory)
	// ShowDiscarded gives the card a Restore button instead of Discard.
	ShowDiscarded bool
	// Favorite fills the card's star. FavoritesOnly means the list shows only
	// favorites, so unstarring removes the card instead of emptying the star.
	Favorite      bool
	FavoritesOnly bool
	// EndsIn ("Ending in 3 days") is set on the cards of the Ending soon box.
	EndsIn string
}

// section is one of the collapsible boxes above the list (Ending soon, On
// now), for the "running" template.
type section struct {
	ID, Label string
	Events    []view
	AutoOpen  bool // opened by the server, when there is nothing else to show
}

type day struct {
	Label     string
	Events    []view
	Continued bool // the day started on the previous page, so the heading is not repeated
}

// page is the data for every template.
type page struct {
	Q           filter.Query
	Categories  []string
	Sources     []string
	Venues      []venueOption
	Whens       []option
	EndingSoon  []view // running events that end within endingSoonDays, soonest first
	OnNow       []view // the other running events (exhibitions and the like), in their own collapsed section
	Days        []day  // the rest, grouped by day and paged
	Count       int    // all matching events, running ones included
	HiddenSaved int    // in the favorites list, saved events the other filters hide
	HasMore     bool   // another page follows
	NextURL     string // htmx URL that loads the next page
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
	now := time.Now() // one reading, so sorting and headings agree
	res, err := s.listing(r, q, now)
	if err != nil {
		s.fail(w, "page", err)
		return
	}
	s.render(w, "page", s.pageData(q, res, pageNum(r), now))
}

// handleEvents returns the results fragment for htmx and updates the browser
// URL to match the filters, so the view can be bookmarked.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	q := filter.Parse(r.URL.Query(), s.cfg)
	now := time.Now() // one reading, so sorting and headings agree
	res, err := s.listing(r, q, now)
	if err != nil {
		s.fail(w, "events", err)
		return
	}
	push := "/"
	if enc := q.Values().Encode(); enc != "" {
		push = "/?" + enc
	}
	w.Header().Set("HX-Push-Url", push)
	s.render(w, "fragment", s.pageData(q, res, pageNum(r), now))
}

// handleMore returns the next page's cards for the infinite scroll. It does not
// change the browser URL or the feed link.
func (s *Server) handleMore(w http.ResponseWriter, r *http.Request) {
	q := filter.Parse(r.URL.Query(), s.cfg)
	now := pinnedNow(r)
	res, err := s.listing(r, q, now)
	if err != nil {
		s.fail(w, "more", err)
		return
	}
	s.render(w, "moreResults", s.pageData(q, res, pageNum(r), now))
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
	events, err := s.matching(r, q, time.Now())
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

// marks are the user's choices about events: the IDs discarded and saved.
type marks struct {
	discarded, favorite map[string]bool
}

// groups returns the upcoming, non-excluded events from enabled sources,
// grouped so that the same event listed by several sources is one group (see
// dedupe), and the discarded and saved event IDs.
func (s *Server) groups(ctx context.Context, now time.Time) ([][]event.Event, marks, error) {
	var m marks
	all, err := s.store.All(ctx)
	if err != nil {
		return nil, m, err
	}
	if m.discarded, err = s.store.DiscardedIDs(ctx); err != nil {
		return nil, m, err
	}
	if m.favorite, err = s.store.FavoriteIDs(ctx); err != nil {
		return nil, m, err
	}
	var candidates []event.Event
	for _, e := range s.cfg.Filters.Apply(feed.Upcoming(all, now, s.horizon)) {
		if s.cfg.SourceEnabled(e.Source) {
			candidates = append(candidates, e)
		}
	}
	return dedupe.Groups(candidates), m, nil
}

// collect returns the events to show for q, one per group, in display order.
// all ignores q.Venue (it feeds the venue dropdown); matched applies it.
//
// A group is shown if any of its copies passes the filters, and the copy
// shown is the best of those that pass, so a filtered view never shows a copy
// that doesn't match. A group counts as discarded if any copy is discarded;
// discarded groups are left out unless q.ShowDiscarded asks for only those.
// Likewise a group is a favorite if any copy is saved, and q.Favorites keeps
// only favorites.
//
// res holds the matched events, starred IDs and saved count; the caller adds
// the venue dropdown, built from all.
func (s *Server) collect(r *http.Request, q filter.Query, now time.Time) (all []event.Event, res results, err error) {
	groups, m, err := s.groups(r.Context(), now)
	if err != nil {
		return nil, results{}, err
	}
	res.starred = make(map[string]bool)
	var matched []event.Event
	anyVenue := q
	anyVenue.Venue = ""
	for _, group := range groups {
		gone, fav := false, false
		for _, e := range group {
			gone = gone || m.discarded[e.ID]
			fav = fav || m.favorite[e.ID]
		}
		if gone != q.ShowDiscarded || (q.Favorites && !fav) {
			continue
		}
		if fav {
			res.saved++
			for _, e := range group {
				res.starred[e.ID] = true
			}
		}
		var passAny, passAll []event.Event
		for _, e := range group {
			if anyVenue.Match(s.cfg, e, now) {
				passAny = append(passAny, e)
			}
			if q.Match(s.cfg, e, now) {
				passAll = append(passAll, e)
			}
		}
		if len(passAny) > 0 {
			all = append(all, dedupe.Best(passAny))
		}
		if len(passAll) > 0 {
			matched = append(matched, dedupe.Best(passAll))
		}
	}
	// The copies shown may differ in dates from the ones the groups were
	// ordered by, so sort again.
	feed.SortForDisplay(all, now)
	feed.SortForDisplay(matched, now)
	res.events = matched
	return all, res, nil
}

// matching returns the events that pass q, one per group, in display order.
func (s *Server) matching(r *http.Request, q filter.Query, now time.Time) ([]event.Event, error) {
	_, res, err := s.collect(r, q, now)
	return res.events, err
}

// eventID matches the hex SHA-256 IDs that event.NewID produces.
var eventID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// handleDetail returns one event's details for the info dialog: the card's
// information plus the full description.
func (s *Server) handleDetail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !eventID.MatchString(id) {
		http.Error(w, "bad event id", http.StatusBadRequest)
		return
	}
	e, ok, err := s.store.Get(r.Context(), id)
	if err != nil {
		s.fail(w, "detail", err)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.render(w, "eventDetail", newView(e, s.cfg, time.Now()))
}

func (s *Server) handleDiscard(w http.ResponseWriter, r *http.Request) {
	s.mark(w, r, "discard", s.store.Discard, true)
}

func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	s.mark(w, r, "restore", s.store.Restore, true)
}

func (s *Server) handleFavorite(w http.ResponseWriter, r *http.Request) {
	s.mark(w, r, "favorite", s.store.Favorite, false)
}

func (s *Server) handleUnfavorite(w http.ResponseWriter, r *http.Request) {
	s.mark(w, r, "unfavorite", s.store.Unfavorite, false)
}

// mark applies a discard, restore, favorite or unfavorite to an event and to
// every other copy of it (see dedupe), so a merged event never ends up half
// marked.
//
// A card that leaves the list on screen is removed: the response's main
// content is empty, and htmx swaps the card with it. Discard and restore
// always remove it (removes is true). A favorite change removes it only from
// the favorites and discarded lists; elsewhere the card stays and the response
// is its new star button.
func (s *Server) mark(w http.ResponseWriter, r *http.Request, what string, apply func(context.Context, ...string) error, removes bool) {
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
	// Check the event exists first, so an unknown ID leaves no mark behind.
	e, ok, err := s.store.Get(r.Context(), id)
	if err != nil {
		s.fail(w, what, err)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	ids, err := s.copyIDs(r.Context(), id)
	if err != nil {
		s.fail(w, what, err)
		return
	}
	if err := apply(r.Context(), ids...); err != nil {
		s.fail(w, what, err)
		return
	}

	// The buttons sit in the filter form, so htmx sends the form's values with
	// the request: the response is computed for the filters on screen.
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	q := filter.Parse(r.PostForm, s.cfg)
	if !removes && !q.Favorites && !q.ShowDiscarded {
		s.render(w, "star", view{Event: e, Favorite: what == "favorite"})
		return
	}
	// The On now box and the event count come along as out-of-band updates.
	now := time.Now()
	res, err := s.listing(r, q, now)
	if err != nil {
		s.fail(w, what, err)
		return
	}
	s.render(w, "oobUpdates", s.pageData(q, res, 1, now))
}

// copyIDs returns the IDs of every copy of the event with this ID, itself
// included: the copies are the events dedupe merged it with.
func (s *Server) copyIDs(ctx context.Context, id string) ([]string, error) {
	groups, _, err := s.groups(ctx, time.Now())
	if err != nil {
		return nil, err
	}
	for _, g := range groups {
		if !containsID(g, id) {
			continue
		}
		ids := make([]string, 0, len(g))
		for _, e := range g {
			ids = append(ids, e.ID)
		}
		return ids, nil
	}
	return []string{id}, nil
}

// pageData builds page n. Running events go into EndingSoon (those ending
// within endingSoonDays) and OnNow, all of them, shown in collapsed sections on
// the first page; only the dated events are paged.
func (s *Server) pageData(q filter.Query, res results, n int, now time.Time) page {
	events := res.events
	ongoing, dated := splitOngoing(events, now)
	soon, ongoing := splitEndingSoon(ongoing, now)

	start, end := pageBounds(len(dated), n, s.cfg.PageSize)
	prevLabel := ""
	if start > 0 {
		prevLabel = dayLabel(dated[start-1])
	}
	// Each card is told whether it is a favorite and which list it is in.
	dress := func(v *view) {
		v.ShowDiscarded = q.ShowDiscarded
		v.Favorite = res.starred[v.Event.ID]
		v.FavoritesOnly = q.Favorites
	}
	days := groupByDay(dated[start:end], s.cfg, prevLabel, now)
	for i := range days {
		for j := range days[i].Events {
			dress(&days[i].Events[j])
		}
	}
	var onNow, endingSoon []view
	for _, e := range ongoing {
		v := newView(e, s.cfg, now)
		dress(&v)
		onNow = append(onNow, v)
	}
	for _, e := range soon {
		v := newView(e, s.cfg, now)
		v.EndsIn = endsInText(daysLeft(e.End, now))
		dress(&v)
		endingSoon = append(endingSoon, v)
	}

	next := q.Values()
	next.Set("page", strconv.Itoa(n+1))
	next.Set("at", strconv.FormatInt(now.Unix(), 10))
	return page{
		Q:           q,
		Categories:  s.cfg.CategoryNames(),
		Sources:     s.cfg.SourceNames(),
		Venues:      res.venues,
		Whens:       whenLabels,
		EndingSoon:  endingSoon,
		OnNow:       onNow,
		Days:        days,
		Count:       len(events),
		HiddenSaved: hiddenSaved(q, res),
		HasMore:     end < len(dated),
		NextURL:     "/events/more?" + next.Encode(),
	}
}

// hiddenSaved is how many favorites the filters other than Saved hide, so the
// favorites list can say why it is shorter than expected. Zero outside it.
func hiddenSaved(q filter.Query, res results) int {
	if !q.Favorites {
		return 0
	}
	return res.saved - len(res.events)
}

// pinnedNow is the time the first page was built, carried in the "load more"
// URL (at=unix seconds), so every page of one list splits running and dated
// events the same way. Without it, an event starting between two scrolls would
// move to On now and shift the later pages by one. A missing or implausible
// value (more than a day off) falls back to the current time.
func pinnedNow(r *http.Request) time.Time {
	now := time.Now()
	at, err := strconv.ParseInt(r.URL.Query().Get("at"), 10, 64)
	if err != nil {
		return now
	}
	t := time.Unix(at, 0)
	if d := now.Sub(t); d < -time.Hour || d > 24*time.Hour {
		return now
	}
	return t
}

func containsID(events []event.Event, id string) bool {
	for _, e := range events {
		if e.ID == id {
			return true
		}
	}
	return false
}

// splitOngoing separates running events from the rest, keeping their order.
func splitOngoing(events []event.Event, now time.Time) (ongoing, dated []event.Event) {
	for _, e := range events {
		if feed.Ongoing(e, now) {
			ongoing = append(ongoing, e)
		} else {
			dated = append(dated, e)
		}
	}
	return ongoing, dated
}

// endingSoonDays is how close (in calendar days) a running event's last day
// must be for it to move from On now to Ending soon.
const endingSoonDays = 7

// splitEndingSoon takes the running events whose last day is at most
// endingSoonDays away out of ongoing, soonest first.
func splitEndingSoon(ongoing []event.Event, now time.Time) (soon, rest []event.Event) {
	for _, e := range ongoing {
		if daysLeft(e.End, now) <= endingSoonDays {
			soon = append(soon, e)
		} else {
			rest = append(rest, e)
		}
	}
	sort.SliceStable(soon, func(i, j int) bool { return soon[i].End.Before(soon[j].End) })
	return soon, rest
}

// daysLeft counts the calendar days in Bucharest from now to end: 0 if it ends
// today, 1 tomorrow. It goes by end's date, as the card's "Until" line does.
func daysLeft(end, now time.Time) int {
	day := func(t time.Time) time.Time {
		y, m, d := t.In(feed.Bucharest).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	return int(day(end).Sub(day(now)).Hours() / 24)
}

// endsInText is the Ending soon note for an event days calendar days from its end.
func endsInText(days int) string {
	switch days {
	case 0:
		return "Ending today"
	case 1:
		return "Ending tomorrow"
	}
	return "Ending in " + strconv.Itoa(days) + " days"
}

// newView is what a card shows for e.
func newView(e event.Event, cfg *config.Config, now time.Time) view {
	return view{
		Event:      e,
		When:       feed.WhenText(e, now),
		Categories: cfg.CategoriesOf(e),
		Primary:    cfg.PrimaryCategory(e),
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

// results are what a page of the list is built from.
type results struct {
	events  []event.Event   // the events to show, in display order
	venues  []venueOption   // the venue dropdown
	starred map[string]bool // IDs of favorite events
	saved   int             // favorite events that aren't discarded, before the other filters
}

// listing returns the events for the page and the venue dropdown. The dropdown
// is built from events matching the other filters, so it only offers venues
// that have results. The venue filter is applied after that.
func (s *Server) listing(r *http.Request, q filter.Query, now time.Time) (results, error) {
	all, res, err := s.collect(r, q, now)
	if err != nil {
		return results{}, err
	}
	res.venues = venueOptions(all)

	if q.Venue == "" {
		return res, nil
	}
	// Keep a selected venue in the dropdown even if no current event has it,
	// so the user can see which filter is active.
	found := false
	for _, v := range res.venues {
		if strings.EqualFold(v.Name, q.Venue) {
			found = true
			break
		}
	}
	if !found {
		res.venues = append(res.venues, venueOption{Name: q.Venue})
	}

	// matched already applies the venue, per copy: a merged event is found
	// by either copy's venue name.
	return res, nil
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

// dayLabel is the heading an event is listed under: its Bucharest calendar day.
func dayLabel(e event.Event) string {
	return e.Start.In(feed.Bucharest).Format("Mon 02 Jan 2006")
}

// groupByDay buckets dated events under their day headings. Input must be
// sorted by start. prevLabel is the heading of the last event on the previous
// page, if any.
func groupByDay(events []event.Event, cfg *config.Config, prevLabel string, now time.Time) []day {
	var days []day
	for _, e := range events {
		label := dayLabel(e)
		if len(days) == 0 || days[len(days)-1].Label != label {
			days = append(days, day{Label: label, Continued: len(days) == 0 && label == prevLabel})
		}
		d := &days[len(days)-1]
		d.Events = append(d.Events, newView(e, cfg, now))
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
