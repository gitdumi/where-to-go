package source

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// artrabbitItem returns one listing item in the shape Art Rabbit publishes.
func artrabbitItem(path, kind, title, dates, venue, city string) string {
	return fmt.Sprintf(`<article class="m_listing-item m_col-item" data-ident="1" data-lon="26.09" data-lat="44.43">
	<a class="m_listing-link" href="%s" >
		<div class="m_listing-image"><picture>
			<source type="image/webp" srcset="//img.artrabbit.com/a/350x487/a.webp 350w" />
			<img loading="lazy" src="//img.artrabbit.com/a/350x487/a.jpg" alt="%s">
		</picture></div>
		<div class="m_listing-text">
			<p class="b_categorical-heading">%s</p>
			<p class="b_small-heading mod--primary">%s</p>
			<p class="b_small-heading mod--colour">%s</p>
			<p class="b_instructional-text mod--large">%s</p>
			<p class="b_instructional-text mod--large">%s</p>
		</div>
	</a>
	<ul class="m_listing-options"><li><span class="m_listing-options-button-text">Save / follow</span></li></ul>
</article>`, path, title, kind, title, dates, venue, city)
}

func TestParseArtRabbit(t *testing.T) {
	page := "<html><body>" +
		artrabbitItem("/events/bad-gregor-schneider", "Exhibition", "BAD &#8211; Gregor Schneider",
			"24 Oct 2026 &#8211; 14 Mar 2027", "MNAR – National Museum of Art of Romania", "Bucharest, Romania") +
		artrabbitItem("/events/cluj-show", "Exhibition", "Elsewhere", "01 Dec 2026 &#8211; 20 Dec 2026", "Fabrica de Pensule", "Cluj-Napoca, Romania") +
		artrabbitItem("/events/no-dates", "Event", "Undated", "", "Nicodim Gallery Bucharest", "Bucharest, Romania") +
		"</body></html>"

	evs, err := parseArtRabbit([]byte(page), "artrabbit", "https://www.artrabbit.com/all-listings/romania/bucharest")
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 {
		t.Fatalf("got %d events, want only the Bucharest one with dates: %+v", len(evs), evs)
	}
	e := evs[0]
	if e.Title != "BAD – Gregor Schneider" || e.Venue != "MNAR – National Museum of Art of Romania" {
		t.Errorf("title=%q venue=%q", e.Title, e.Venue)
	}
	if e.URL != "https://www.artrabbit.com/events/bad-gregor-schneider" {
		t.Errorf("url=%q", e.URL)
	}
	if e.Image != "" {
		t.Errorf("image = %q, want none: Art Rabbit blocks its images on other sites", e.Image)
	}
	if want := time.Date(2026, 10, 24, 0, 0, 0, 0, bucharest); !e.Start.Equal(want) {
		t.Errorf("start = %v, want %v", e.Start, want)
	}
	if want := time.Date(2027, 3, 14, 23, 59, 59, 0, bucharest); !e.End.Equal(want) {
		t.Errorf("end = %v, want %v (end of the closing day)", e.End, want)
	}
	if strings.Join(e.Tags, ",") != "exhibition" || e.Source != "artrabbit" || e.ID == "" {
		t.Errorf("tags=%v source=%q id=%q", e.Tags, e.Source, e.ID)
	}
}

func TestArtRabbitFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, artrabbitItem("/events/x", "Exhibition", "X", "01 Dec 2026 – 20 Dec 2026", "Galeria Y", "Bucharest, Romania"))
	}))
	defer srv.Close()
	evs, err := NewArtRabbit("artrabbit", srv.URL+"/all-listings/romania/bucharest").Fetch(context.Background())
	if err != nil || len(evs) != 1 || evs[0].URL != srv.URL+"/events/x" {
		t.Fatalf("Fetch: %v %+v", err, evs)
	}
}
