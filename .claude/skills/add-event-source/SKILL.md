---
name: add-event-source
description: Add a new event source (venue, gallery, ticketing site, listing site) to where-to-go. Use whenever the user names a website or venue and asks to add it, scrape it, "tap into" its events, check whether an existing source already covers it, or investigates a source from .research/. Covers researching how the site publishes events, choosing or writing a source type, config, tests, dedupe checks and docs.
---

# Add an event source

where-to-go scrapes Bucharest events from several sources into SQLite. A new
source is worth adding only if it brings events the existing ones don't. Answer
that question first, because the user has twice decided a source wasn't
worth it once they saw the overlap (Expirat was already covered by iaBilet, and
SAC was a hand-edited Squarespace page).

## 1. Check coverage before writing code

- Look at `config.yaml` `sources:` and query the local `events.db` (or ask the
  user to check the Pi) for the venue name:
  `sqlite3 events.db "select source, count(*) from events where venue like '%<name>%' group by source"`.
- Aggregators that often already list a venue: iabilet, eventbook, Zile și
  Nopți (exhibitions), Art Rabbit (galleries), mySTAGE (theatre).
- If it's covered, report which source has it and how many events, then stop
  unless the user still wants it.

## 2. Find how the site publishes events

Try these, cheapest and most stable first, and report what you found:

1. schema.org JSON-LD `Event` objects on the listing or detail pages. This is
   the default source type (`jsonld`), so it may need only a config entry.
2. A feed: RSS/Atom, Google Merchant RSS (as mySTAGE uses), iCal.
3. A JSON API, e.g. WordPress The Events Calendar (`/wp-json/tribe/events/v1/events`, type `tribe`).
4. A known platform: Artlogic gallery sites (`artlogic`), Squarespace, Wix.
5. Plain HTML listing pages: scrape with the `internal/sites` discover → detail
   machinery (1 request per second, 24h cache).

Respect the site: no browser impersonation, no getting around hotlink or bot
protection. If images are hotlink-protected (Art Rabbit's are), drop the images
and let the category placeholder show instead. If events are only on
Instagram, say so; there's nothing to scrape.

## 3. Implement

Reuse an existing type if one fits, so the change is just config. Otherwise:

- A new type needs all four of these, or it won't load or run:
  - a constant in `internal/config/config.go` (next to `SourceArtlogic`)
  - its case in the type validation switch in the same file
  - the constructor in the `switch s.Type` in `cmd/where-to-go/main.go`
  - the implementation: `internal/source/<name>.go` for feeds and APIs, or
    `internal/sites/` for crawled HTML
- Implement `source.Source`: `Name()` returns the config name, and `Fetch`
  sets `Event.Source` and `Event.ID = event.NewID(name, url)`.
- Dates are Bucharest time (`feed.Bucharest`). A date-only end means the whole
  day, so 23:59:59. Use `internal/dayrange` for "8-19 decembrie 2026"-style
  ranges, Romanian or English.
- Descriptions go through `internal/htmltext.Text` to keep paragraphs.
- Exhibitions and other running events need a real End so they show in "On now".
- Tag events (`exhibition`, a genre) so `config.yaml` categories pick them up.
  Check the keywords don't over-match: "live" once matched "Live Performance".

## 4. Test

- Unit test in the style of `internal/source/artrabbit_test.go`: build trimmed
  copies of the real markup inline (a small helper per item) and serve them
  from an `httptest` server. Don't hit the network in normal tests.
- Add a `TestLive<Name>` to `internal/source/live_test.go` (or the sites
  equivalent) that skips unless `LIVE=1`, then run it:
  `LIVE=1 go test ./internal/source -run TestLive<Name> -v`.
- Report the event count and a few sample titles, dates and venues from the
  live run, so the user can sanity-check them.
- Run `go vet ./... && go test ./...`.

## 5. Check duplicates across sources

`internal/dedupe` merges the same event listed by several sources: matching
titles, overlapping dates, and a shared venue word of 4+ letters that isn't
generic. After a local scrape, look for the new source's events appearing
twice next to an existing source's copy. If a venue's name is too generic to
match, extend `genericVenueWords` or the title keys instead of special-casing
the source.

## 6. Config and docs

- Add the entry to `config.yaml` (committed, so no secrets in it) with
  `enabled: true`.
- Add the source to the README's source list and live test commands.
- Keep `gofmt` clean. Don't commit or push unless asked; shipping is the
  `ship-to-pi` skill.
