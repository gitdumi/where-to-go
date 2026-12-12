# where-to-go

Scrapes event listings in Bucharest and serves them as an RSS feed and a browsable web page, with push notifications for new events.

## Features

- **Multiple sources:** Meetup, AllEvents, and Eventbrite, read from their schema.org JSON-LD event data.
- **WordPress Events Calendar sources** (`type: tribe`): reads the public REST API of sites running The Events Calendar plugin, e.g. Quantic.
- **mySTAGE feed** (`type: mystage`): reads mySTAGE's public RSS product feed, which lists mostly theatre. Only Bucharest performances are kept. The feed gives dates without a year, so the year is inferred from the date and weekday.
- **Art Rabbit listing** (`type: artrabbit`): reads the Bucharest exhibitions listed on Art Rabbit, one page per scrape. Exhibitions run for weeks, so they are kept until they close and appear in the "On now" box at the top of the page, or in "Ending soon" above it during their last 7 days.
- **Artlogic gallery sites** (`type: artlogic`): reads the exhibitions page of a gallery website built on Artlogic, such as Mobius Gallery. One request per scrape; the gallery's own name is the venue.
- **Zile și Nopți exhibitions** (`type: zilesinopti`): reads a week of the Bucharest exhibition program, then each exhibition's page (schema.org markup, one request a second, cached for 24 hours). The real date range comes from the exhibition's description, since its markup lists each opening day separately.
- **HTML-scraped sources** (`type: eventbook`, `type: iabilet`): read event links from listing pages, then each event page's schema.org markup. Only Bucharest events are kept. The code lives in `internal/sites`, separate from the RSS and tribe code. Requests go one per second, and detail pages are cached for 24 hours.
- **Scheduled scraping:** runs at startup and then every `interval`. Each source is saved as soon as it finishes.
- **Deduplication:** each event has a stable ID, so it is stored once and `first_seen` is kept across runs.
- **Disabled sources** are hidden from the page, the feeds and the source filter. Their stored events are kept, so re-enabling a source brings them back.
- **RSS feed** at `/feed.xml`: upcoming events only, within `horizon_days`. Newest discoveries appear first, each item's GUID is its event ID, and each item carries its image as an enclosure.
- **Category feeds** at `/<category>` (e.g. `/music`, `/art`), defined by whole-word keywords in config. Items list their matching categories.
- **Web page** at `/`:
  - Cards show a thumbnail, date and time, venue, price, categories and source.
  - Filters for categories, date range, venue, source and free text. Results update live (htmx), and the URL is bookmarkable.
  - Venue is a searchable dropdown (Tom Select) with a clear button. Enter picks the highlighted venue.
  - Results load `page_size` at a time as you scroll.
  - The page shows the feed URL for the current filters.
- **Discard events:** each card has a Discard button. Discards are kept in SQLite, so scrapes don't bring them back, and they are hidden from the page and feeds. "Show discarded events" lists them with Restore buttons.
- **Favorites:** the star on a card saves the event (the card gets a rose outline). the "Saved" chip next to the event count lists the saved ones, and `fav=1` works on `/feed.xml` too. Saving a discarded event restores it, and discarding a saved one unsaves it, so the two lists are never on at once. Favorites are kept in SQLite, and events are never deleted, so a favorite stays even after its source stops listing it.
- **Push notifications** via [ntfy.sh](https://ntfy.sh) when new upcoming events are found. Nothing is sent when there is nothing new.
- **Include/exclude filters** on title and description, case-insensitive.
- **Manual refresh** with `POST /refresh` (bearer token required).
- **Health check** at `/healthz`.
- **Single binary, SQLite storage.** Pure Go, no cgo, so it cross-compiles easily. The CSS and JavaScript are embedded.
- **Failure isolation:** a source that fails is logged and skipped; the others still run.

## Quick start

Requires Go and Node.js (Node is only needed to build the CSS).

```sh
make run
```

`make run` builds the CSS and starts the server with hot reload, using `config.yaml`. Then open `http://localhost:8666/` for the web page, or `http://localhost:8666/feed.xml` in any feed reader.

Hot reload: Go code and `config.yaml` changes restart the server. Template and CSS changes show on a page reload.

Other commands:

- `make build` builds the binary into `bin/`.
- `make assets` rebuilds the CSS and copies the Tom Select files into `internal/web/static/`.
- `make test` runs the tests. `make check` runs vet and the tests.
- `make clean` removes `bin/`.

Secrets can be set in the environment instead of the config file:

- `EVENTS_REFRESH_TOKEN`: enables `POST /refresh`
- `EVENTS_NTFY_TOPIC`: enables notifications

## Configuration

[`config.yaml`](config.yaml) is the config, and it is committed, so keep secrets in the environment (see above). Unknown keys are rejected at startup. The Docker image uses it too, but always listens on `:8080` and stores the database in `/data`. The main options:

- `page_size`: events per page on the web page (default 20).
- `horizon_days`: how far ahead events are shown.
- `sources`: each has a `name`, `url`, `enabled` flag and optional `type`.
- `categories`: each category has keywords, and gets a feed at `/<category>`. Keywords match the title, venue, description and the source's own labels (e.g. Eventbook's `film` section).

## Design

The web page uses [Tailwind CSS](https://tailwindcss.com) v4 with [daisyUI](https://daisyui.com) v5 components, and [Tom Select](https://tom-select.js.org) for the venue dropdown. htmx is embedded for live filtering and infinite scroll. The built files are committed in `internal/web/static/`, so Go builds don't need Node. To change styles, edit `internal/web/src/app.css` or the templates, then run `make assets` (`make run` does this too).

## Development

```sh
make test                                                  # unit tests
LIVE=1 go test ./internal/source -run TestLiveSources -v   # hits real sites
LIVE=1 go test ./internal/sites -run TestLiveDiscovery -v  # checks Eventbook and iaBilet listings
LIVE=1 go test ./internal/source -run TestLiveMystage -v    # reads the mySTAGE feed
LIVE=1 go test ./internal/source -run TestLiveArtRabbit -v  # reads the Art Rabbit listing
LIVE=1 go test ./internal/source -run TestLiveArtlogic -v   # reads Mobius Gallery's exhibitions
```

## Layout

```
cmd/where-to-go/        entry point, scheduler, HTTP routes
internal/config/        YAML loading, defaults, validation, filters
internal/event/         Event type and stable IDs
internal/source/        JSON-LD parser, page fetcher and WordPress Events Calendar API
internal/sites/         HTML-scraped sources (Eventbook, iaBilet), isolated from the rest
internal/store/         SQLite storage, dedupe, discards and favorites
internal/feed/          RSS rendering (with image enclosures) and horizon filter
internal/filter/        search filters shared by the page and feeds
internal/notify/        ntfy notifier
internal/web/           web page, htmx fragments, templates, CSS source and static assets
scripts/dev.sh          hot-reload runner used by `make run`
```
