---
name: ui-change
description: Conventions and a checklist for changing the where-to-go web UI (internal/web templates, app.css, htmx behaviour, cards, filters, On now box, modals). Use for any change to how the page looks or behaves, however small, including restyling, moving a button, mobile tweaks, scrollbars, colours or new controls.
---

# Change the where-to-go UI

The page is one Go `html/template` file (`internal/web/templates/index.html`)
with htmx, Tailwind v4 and daisyUI v5 (Rosé Pine themes: `rose-dawn` light,
`rose-moon` dark), and Tom Select for the venue dropdown. The user checks every
change on desktop and on an iPhone, so mobile matters as much as desktop.

## Look at the current page in the browser first

The template alone doesn't show what the user sees: the htmx swaps, sticky
headings, daisyUI defaults and the iOS layout only show up rendered. Before
changing anything, open the running page and look at the part the request is
about.

1. Start the app if it isn't running: `make run` in the background. It serves
   `http://localhost:8666` (the `listen` in `config.yaml`) with hot reload:
   template and CSS edits show on the next page load, and Go edits restart the
   server. Check first with `curl -s -o /dev/null -w '%{http_code}' localhost:8666/healthz`,
   because the user often already has it running.
2. Open it with a browser tool if this session has one: Claude in Chrome
   (`mcp__claude-in-chrome__*`, read its skill first) or the built-in browser
   (`mcp__Claude_Browser__*`, read its skill first). Take a screenshot of the
   area in question at desktop width, and at phone width (~390px) for anything
   on mobile.
3. Inspect the live DOM and computed styles of the element being changed,
   e.g. which rule actually sets a colour or scrollbar. Several past bugs were
   a daisyUI default overriding our CSS, which you can only see in the
   browser.
4. Reproduce the user's complaint before fixing it, and describe what you see,
   so you both mean the same thing.
5. After the change, reload and take the same screenshots again to compare.
   Click through the interaction too: toggle the filter, star or discard a
   card, open and close On now.

If no browser tool is available, say so, check what you can by fetching
`/events?...` fragments with curl, and ask the user to look at the result.
Don't claim it looks right without having seen it.

## Formatting

- Format `index.html` by hand, in its existing style: 2-space indent, long
  tags with one attribute per line, and template actions like
  `{{if .Q.Favorites}}checked{{end}}` on one line.
- Don't use Prettier or any JS formatter. The user doesn't want them, and they
  split Go template actions across lines. gofmt is for Go files only.
- Keep the HTML comments that explain non-obvious layout choices. Update them
  when the layout changes.

## Styles

- Use Tailwind or daisyUI classes in the template. Custom CSS goes in
  `internal/web/src/app.css`, with a comment saying why.
- Use the theme colours (`text-rp-rose`, `bg-rp-pine/15`,
  `var(--color-rp-rose)`), not hex values, so both themes work.
- After any template or CSS change, run `make assets`. Tailwind only generates
  the classes it finds, and the built `internal/web/static/app.css` is
  committed.
- Mobile first: a bare class is the phone layout, and `sm:` restores the
  roomier desktop one. Phones need tight padding and small headings, because
  height is scarce.

## Mobile traps already solved; don't regress them

- iOS zooms into inputs under 16px, so filter fields are 16px under `sm`.
- The custom 2px rose scrollbar applies only under
  `(hover: hover) and (pointer: fine)`. On iOS the sticky day headings cut it
  into pieces, so touch devices use the native one.
- The scrolling lists use `overscroll-behavior: none`.
- The filter panel collapses on phones (`#filter-panel[data-collapsed]`).

## htmx structure to keep in sync

- Filter changes request `GET /events` and swap `#results`. The `oobUpdates`
  template also replaces `#on-now-box` (innerHTML) and `#event-count`
  out of band.
- Card actions (discard, restore, favorite) `POST` from inside the filter form,
  so the server knows the active filters. They either remove the card
  (`hx-target="closest .event"`, empty body plus `oobUpdates`) or swap just the
  button. A new card action should follow the same pattern via `mark` in
  `web.go`.
- The On now `<details>` keeps its open state and scroll position across
  out-of-band swaps (the scripts at the bottom of the page). Collapsing on
  filter change is deliberate.
- An `htmx:afterSettle` script removes day sections left empty and adds the
  empty-state note. Keep its messages matching the server-rendered ones in the
  `results` template.
- If state lives on a button (like `aria-pressed` on `.star-btn`), style the
  card from it with `:has()`, so swapping only the button updates the card.

## Verify

1. `go test ./internal/web/`. Add a test when you add markup the server
   depends on (button targets, labels).
2. Remember that `html/template` strips HTML comments, and that `aria-label`s
   repeat titles, when asserting on rendered HTML in tests.
3. Do the browser check from the top of this skill again on the changed page:
   desktop and phone widths, and both themes if colours changed.
4. Tell the user to hard reload if they say a style didn't apply.
