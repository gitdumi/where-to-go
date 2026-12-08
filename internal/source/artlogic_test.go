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

// artlogicItem returns one exhibitions-list item in the shape Artlogic sites publish.
func artlogicItem(path, title, dates, desc string) string {
	return fmt.Sprintf(`<li class="last" data-width="1580" data-height="2048">
        <a href="%s" >
            <span class="image"><span>
                <img src="data:image/gif;base64,R0lGOD" data-responsive-src="{'750': 'x'}" data-src="https://static-assets.artlogic.net/w_1200,c_limit,f_auto/ws-g/usr/images/exhibitions/1.png" alt="%s" />
            </span></span>
            <div class="content">
                <h2>%s</h2>
                <span class="date">%s</span>
                <span class="description prose">%s</span>
                <span class="link"><span class="read_more">Read more</span></span>
            </div>
        </a>
    </li>`, path, title, title, dates, desc)
}

func artlogicPage(items ...string) string {
	return `<html><head><title>EXHIBITIONS | Mobius Gallery</title>
<meta property="og:site_name" content="Mobius Gallery" /></head><body>
<div class="records_list"><ul class="clearwithin">` + strings.Join(items, "\n") + `</ul></div>
<ul class="menu"><li><a href="/artists/">Artists</a></li></ul></body></html>`
}

func TestParseArtlogic(t *testing.T) {
	page := artlogicPage(
		artlogicItem("/exhibitions/102-lea-rasovsaky-i-met-you-later-in-life/", "Lea Rasovsaky: I Met You Later in Life",
			"13 November - 13 December 2026", "I Met You Later in Life is Lea Rasovszky&rsquo;s exhibition of recent works, curated by Diana Marincu..."),
		artlogicItem("/exhibitions/99-synthetic/", "Synthetic Configurations of Open Space", "14 - 17 May 2026", "A short show."),
		artlogicItem("/exhibitions/98-undated/", "Undated", "Coming soon", ""),
	)
	evs, err := parseArtlogic([]byte(page), "mobius", "https://www.mobius-gallery.com/exhibitions/")
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 {
		t.Fatalf("got %d events, want the 2 with dates: %+v", len(evs), evs)
	}
	e := evs[0]
	if e.Title != "Lea Rasovsaky: I Met You Later in Life" || e.Venue != "Mobius Gallery" {
		t.Errorf("title=%q venue=%q", e.Title, e.Venue)
	}
	if e.URL != "https://www.mobius-gallery.com/exhibitions/102-lea-rasovsaky-i-met-you-later-in-life/" {
		t.Errorf("url = %q", e.URL)
	}
	if want := time.Date(2026, 11, 13, 0, 0, 0, 0, bucharest); !e.Start.Equal(want) {
		t.Errorf("start = %v, want %v", e.Start, want)
	}
	if want := time.Date(2026, 12, 13, 23, 59, 59, 0, bucharest); !e.End.Equal(want) {
		t.Errorf("end = %v, want %v", e.End, want)
	}
	if e.Image != "https://static-assets.artlogic.net/w_600,c_limit,f_auto/ws-g/usr/images/exhibitions/1.png" {
		t.Errorf("image = %q, want the 600px version", e.Image)
	}
	if !strings.Contains(e.Description, "Rasovszky’s exhibition") || strings.Join(e.Tags, ",") != "exhibition" {
		t.Errorf("description=%q tags=%v", e.Description, e.Tags)
	}
	if got := evs[1]; !got.Start.Equal(time.Date(2026, 5, 14, 0, 0, 0, 0, bucharest)) {
		t.Errorf("short range start = %v", got.Start)
	}
}

func TestArtlogicVenueFallsBackToTitle(t *testing.T) {
	if got := artlogicVenue([]byte(`<title>EXHIBITIONS | Galeria X</title>`)); got != "Galeria X" {
		t.Errorf("venue = %q", got)
	}
}

func TestArtlogicFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, artlogicPage(artlogicItem("/exhibitions/1-x/", "X", "1 - 20 December 2026", "")))
	}))
	defer srv.Close()
	evs, err := NewArtlogic("mobius", srv.URL+"/exhibitions/").Fetch(context.Background())
	if err != nil || len(evs) != 1 || evs[0].URL != srv.URL+"/exhibitions/1-x/" {
		t.Fatalf("Fetch: %v %+v", err, evs)
	}
}
