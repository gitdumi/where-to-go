package notify

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bucharest-events/internal/event"
)

func TestNoEventsSendsNothing(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	defer srv.Close()

	n := &Ntfy{BaseURL: srv.URL, Topic: "t", Client: srv.Client()}
	if err := n.NotifyNew(context.Background(), nil); err != nil {
		t.Fatalf("NotifyNew: %v", err)
	}
	if called {
		t.Fatal("server was contacted for zero new events")
	}
}

func TestPostsOneMessageWithTitleAndBody(t *testing.T) {
	var gotPath, gotTitle, gotClick string
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotTitle = r.Header.Get("Title")
		gotClick = r.Header.Get("Click")
		gotBody, _ = io.ReadAll(r.Body)
	}))
	defer srv.Close()

	n := &Ntfy{BaseURL: srv.URL + "/", Topic: "my-topic", Client: srv.Client()}
	evs := []event.Event{{
		Title: "Jazz Night",
		Start: time.Date(2026, 12, 20, 19, 0, 0, 0, time.UTC),
		URL:   "https://example.com/jazz",
	}}
	if err := n.NotifyNew(context.Background(), evs); err != nil {
		t.Fatalf("NotifyNew: %v", err)
	}

	if gotPath != "/my-topic" {
		t.Errorf("path = %q, want /my-topic", gotPath)
	}
	if gotTitle != "1 new Bucharest event(s)" {
		t.Errorf("title = %q", gotTitle)
	}
	if gotClick != "https://example.com/jazz" {
		t.Errorf("click = %q", gotClick)
	}
	if !strings.Contains(string(gotBody), "Jazz Night") {
		t.Errorf("body missing title: %q", gotBody)
	}
}

func TestErrorOnNon2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusTooManyRequests)
	}))
	defer srv.Close()

	n := &Ntfy{BaseURL: srv.URL, Topic: "t", Client: srv.Client()}
	err := n.NotifyNew(context.Background(), []event.Event{{Title: "x"}})
	if err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("expected 429 error, got %v", err)
	}
}
