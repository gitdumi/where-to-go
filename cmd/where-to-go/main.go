// Command where-to-go scrapes Bucharest event sites on a schedule, stores
// what it finds, sends an ntfy notification for new upcoming events, and serves
// an RSS feed of upcoming events.
package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"where-to-go/internal/config"
	"where-to-go/internal/event"
	"where-to-go/internal/feed"
	"where-to-go/internal/notify"
	"where-to-go/internal/sites"
	"where-to-go/internal/source"
	"where-to-go/internal/store"
	"where-to-go/internal/web"
)

var errBusy = errors.New("a scrape is already running")

// sourceTimeout bounds one source per scrape. HTML scrapers can take many
// minutes on the first run, because they fetch every event page.
const sourceTimeout = 20 * time.Minute

type app struct {
	cfg      *config.Config
	store    *store.Store
	sources  []source.Source
	notifier *notify.Ntfy // nil when notifications are disabled
	log      *slog.Logger
	running  chan struct{}   // capacity 1; holding the token means a scrape is in progress
	devMode  bool            // serve web assets from disk (-dev)
	ctx      context.Context // cancelled on shutdown; background scrapes run on it
}

func main() {
	cfgPath := flag.String("config", "config.yaml", "path to the config file")
	devMode := flag.Bool("dev", false, "read web templates and CSS from internal/web on disk, so edits show on reload")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stdout, nil))

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Error("load config", "err", err)
		os.Exit(1)
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		log.Error("open store", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	a := &app{
		cfg:     cfg,
		store:   st,
		log:     log,
		running: make(chan struct{}, 1),
		devMode: *devMode,
	}
	for _, s := range cfg.Sources {
		if !s.Enabled {
			continue
		}
		switch s.Type {
		case config.SourceTribe:
			a.sources = append(a.sources, source.NewTribeAPI(s.Name, s.URL))
		case config.SourceEventbook:
			a.sources = append(a.sources, sites.NewEventbook(s.Name, s.URL, a.log))
		case config.SourceIabilet:
			a.sources = append(a.sources, sites.NewIabilet(s.Name, s.URL, a.log))
		default:
			a.sources = append(a.sources, source.NewJSONLDPage(s.Name, s.URL))
		}
	}
	if cfg.Ntfy.Topic != "" {
		a.notifier = notify.NewNtfy(cfg.Ntfy.Topic)
		a.notifier.BaseURL = cfg.Ntfy.Server
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	a.ctx = ctx

	go a.loop(ctx)

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           a.routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()

	log.Info("listening", "addr", cfg.Listen, "sources", len(a.sources), "interval", cfg.Interval)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("serve", "err", err)
		os.Exit(1)
	}
}

// loop scrapes once at startup, then every cfg.Interval until ctx is cancelled.
func (a *app) loop(ctx context.Context) {
	a.scrapeLogged(ctx)

	ticker := time.NewTicker(a.cfg.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.scrapeLogged(ctx)
		}
	}
}

func (a *app) scrapeLogged(ctx context.Context) {
	if _, err := a.scrape(ctx); err != nil && !errors.Is(err, errBusy) {
		a.log.Error("scrape", "err", err)
	}
}

// scrape runs every source once, stores the results, and notifies about new
// upcoming events. It returns the number of newly discovered events.
// A failing source is logged and skipped; the others still run.
func (a *app) scrape(ctx context.Context) (int, error) {
	select {
	case a.running <- struct{}{}:
	default:
		return 0, errBusy
	}
	defer func() { <-a.running }()
	return a.scrapeHeld(ctx)
}

// StartRefresh starts a scrape in the background and reports whether it
// started; it returns false when one is already running. The scrape runs on
// the app's context, so it outlives the request that started it.
func (a *app) StartRefresh() bool {
	select {
	case a.running <- struct{}{}:
	default:
		return false
	}
	go func() {
		defer func() { <-a.running }()
		if _, err := a.scrapeHeld(a.ctx); err != nil {
			a.log.Error("refresh", "err", err)
		}
	}()
	return true
}

// Refreshing reports whether a scrape is in progress.
func (a *app) Refreshing() bool {
	return len(a.running) > 0
}

// scrapeHeld does the work of scrape. The caller must hold the running token.
func (a *app) scrapeHeld(ctx context.Context) (int, error) {
	// Each source is saved as soon as it finishes, so fast sources show up
	// without waiting for slow HTML scrapes.
	var added []event.Event
	for _, src := range a.sources {
		fctx, cancel := context.WithTimeout(ctx, sourceTimeout)
		evs, err := src.Fetch(fctx)
		cancel()
		if err != nil {
			// Keep whatever the source returned before failing. Scrapers
			// return partial results when they run out of time.
			a.log.Warn("source failed", "source", src.Name(), "err", err, "partial", len(evs))
		}
		a.log.Info("fetched", "source", src.Name(), "events", len(evs))

		newOnes, err := a.store.Upsert(ctx, a.cfg.Filters.Apply(evs))
		if err != nil {
			return len(added), fmt.Errorf("store %s: %w", src.Name(), err)
		}
		added = append(added, newOnes...)
	}

	fresh := feed.Upcoming(added, time.Now(), a.horizon())
	if a.notifier != nil && len(fresh) > 0 {
		if err := a.notifier.NotifyNew(ctx, fresh); err != nil {
			a.log.Warn("notify failed", "err", err)
		}
	}
	a.log.Info("scrape done", "new", len(added), "notified", len(fresh))
	return len(added), nil
}

func (a *app) horizon() time.Duration {
	return time.Duration(a.cfg.HorizonDays) * 24 * time.Hour
}

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("POST /refresh", a.handleRefresh)
	webSrv := web.New(a.cfg, a.store, a.horizon(), a.log)
	webSrv.SetRefresher(a)
	if a.devMode {
		webSrv.UseDiskAssets("internal/web")
	}
	webSrv.Register(mux)
	return mux
}

// handleRefresh triggers a scrape. It is disabled unless refresh_token is set,
// and requires "Authorization: Bearer <token>".
func (a *app) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if a.cfg.RefreshToken == "" {
		http.NotFound(w, r)
		return
	}
	want := "Bearer " + a.cfg.RefreshToken
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(want)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	n, err := a.scrape(r.Context())
	switch {
	case errors.Is(err, errBusy):
		http.Error(w, "a scrape is already running", http.StatusConflict)
	case err != nil:
		a.log.Error("refresh", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	default:
		fmt.Fprintf(w, "ok: %d new\n", n)
	}
}
