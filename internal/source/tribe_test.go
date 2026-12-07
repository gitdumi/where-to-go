package source

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func tribeServer(t *testing.T) *httptest.Server {
	t.Helper()
	pages := map[string]string{
		"1": `{"total_pages": 2, "events": [{
			"title": "MorbidFest &amp; Friends", "description": "<p>Live <b>metal</b></p>",
			"url": "https://quantic.pub/eveniment/morbidfest/", "start_date": "2026-12-07 18:00:00",
			"end_date": "2026-12-07 23:59:00", "timezone": "Europe/Athens", "cost": "50 RON",
			"venue": {"venue": "Quantic", "address": "Soseaua Grozavesti 82"},
			"image": {"url": "https://quantic.pub/wp-content/a.jpeg"}
		}]}`,
		"2": `{"total_pages": 2, "events": [{
			"title": "Jam session", "description": "",
			"url": "/eveniment/jam/", "start_date": "2026-12-12 20:00:00",
			"timezone": "", "cost": "", "venue": false, "image": false
		}]}`,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/wp-json/tribe/events/v1/events", func(w http.ResponseWriter, r *http.Request) {
		body, ok := pages[r.URL.Query().Get("page")]
		if !ok {
			http.Error(w, "no such page", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestTribeFetchesAllPagesAndMapsFields(t *testing.T) {
	srv := tribeServer(t)
	evs, err := NewTribeAPI("quantic", srv.URL).Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(evs) != 2 {
		t.Fatalf("got %d events, want 2 (both pages)", len(evs))
	}

	m := evs[0]
	if m.Title != "MorbidFest & Friends" {
		t.Errorf("title = %q", m.Title)
	}
	if m.Description != "Live metal" {
		t.Errorf("description = %q", m.Description)
	}
	if m.Venue != "Quantic" || m.Price != "50 RON" || m.Source != "quantic" {
		t.Errorf("venue/price/source = %q/%q/%q", m.Venue, m.Price, m.Source)
	}
	if m.Image != "https://quantic.pub/wp-content/a.jpeg" {
		t.Errorf("image = %q", m.Image)
	}
	// 18:00 in Athens (same offset as Bucharest in December) = 16:00 UTC.
	if !m.Start.Equal(time.Date(2026, 12, 7, 16, 0, 0, 0, time.UTC)) {
		t.Errorf("start = %v", m.Start)
	}
	if m.ID == "" {
		t.Error("missing ID")
	}

	j := evs[1]
	if j.URL != srv.URL+"/eveniment/jam/" {
		t.Errorf("relative url not resolved against the site: %q", j.URL)
	}
	if j.Venue != "" || j.Image != "" {
		t.Errorf("false venue/image should be empty: %q / %q", j.Venue, j.Image)
	}
	// No timezone given: falls back to Bucharest, 20:00 local = 18:00 UTC.
	if !j.Start.Equal(time.Date(2026, 12, 12, 18, 0, 0, 0, time.UTC)) {
		t.Errorf("fallback timezone start = %v", j.Start)
	}
}

func TestTribeHTTPErrorIsReported(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	if _, err := NewTribeAPI("x", srv.URL).Fetch(context.Background()); err == nil {
		t.Fatal("expected error for HTTP 404")
	}
}
