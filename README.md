# Bucharest Events

Scrapes event listings in Bucharest and serves them as an RSS feed, with push notifications for new events.

## Features

- **Multiple sources:** Meetup, AllEvents, and Eventbrite, read from their schema.org JSON-LD event data.
- **WordPress Events Calendar sources** (`type: tribe`): reads the public REST API of sites running The Events Calendar plugin, e.g. Quantic.
- **HTML-scraped sources** (`type: eventbook`, `type: iabilet`): read event links from listing pages (Eventbook's `/feed/` export, iaBilet's listing), then each event page's schema.org markup. Only Bucharest events are kept. They live in `internal/sites`, separate from the RSS and tribe code. Requests go one per second, and detail pages are cached for 24 hours.
- **Scheduled scraping:** runs at startup and then every `interval`.
- **Deduplication:** each event has a stable ID, so it is stored once and `first_seen` is kept across runs.
- **RSS feed** at `/feed.xml`: upcoming events only, within `horizon_days`. Newest discoveries appear first, and each item's GUID is its event ID.
- **Push notifications** via [ntfy.sh](https://ntfy.sh) when new upcoming events are found. Nothing is sent when there is nothing new.
- **Include/exclude filters** on title and description, case-insensitive.
- **Category feeds** at `/<category>` (e.g. `/music`, `/art`), defined by whole-word keywords in config. Items list their matching categories.
- **Web page** at `/`: filter by category, source, date range, and free text. Filters update live (htmx), the URL is bookmarkable, and the page shows the feed URL for the current filters. htmx is embedded, so it works offline.
- **Discard events:** each card has a Discard button. Discards are kept in SQLite, so scrapes don't bring them back, and they are hidden from the page and feeds. "Show discarded events instead" lists them with Restore buttons.
- **Manual refresh** with `POST /refresh` (bearer token required).
- **Health check** at `/healthz`.
- **Single binary, SQLite storage.** Pure Go, no cgo, so it cross-compiles easily.
- **Failure isolation:** a source that fails is logged and skipped; the others still run.

## Quick start

```sh
cp config.example.yaml config.yaml   # edit as needed
go run ./cmd/bucharest-events -config config.yaml
```

Then open `http://localhost:8080/feed.xml` in any feed reader.

Secrets can be set in the environment instead of the config file:

- `EVENTS_REFRESH_TOKEN`: enables `POST /refresh`
- `EVENTS_NTFY_TOPIC`: enables notifications

## Configuration

See [`config.example.yaml`](config.example.yaml) for all options. Unknown keys are rejected at startup.

## Development

```sh
go test ./...                        # unit tests
LIVE=1 go test ./internal/source -run TestLiveSources -v   # hits real sites
```

## Layout

```
cmd/bucharest-events/   entry point, scheduler, HTTP routes
internal/config/        YAML loading, defaults, validation, filters
internal/event/         Event type and stable IDs
internal/source/        JSON-LD parser and page fetcher
internal/store/         SQLite storage and dedupe
internal/feed/          RSS rendering and horizon filter
internal/notify/        ntfy notifier
internal/sites/         HTML-scraped sources (Eventbook, iaBilet), isolated from the rest
```
