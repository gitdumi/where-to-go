package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"where-to-go/internal/event"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

const minimal = `
sources:
  - name: meetup
    url: https://www.meetup.com/find/ro--bucharest/
    enabled: true
`

func TestLoadDefaults(t *testing.T) {
	t.Setenv("EVENTS_REFRESH_TOKEN", "")
	t.Setenv("EVENTS_NTFY_TOPIC", "")
	cfg, err := Load(writeConfig(t, minimal))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Listen != ":8080" || cfg.DBPath != "events.db" {
		t.Errorf("listen/db defaults: %q %q", cfg.Listen, cfg.DBPath)
	}
	if cfg.Interval != time.Hour || cfg.HorizonDays != 60 {
		t.Errorf("interval/horizon defaults: %v %d", cfg.Interval, cfg.HorizonDays)
	}
	if cfg.Ntfy.Server != "https://ntfy.sh" {
		t.Errorf("ntfy server default: %q", cfg.Ntfy.Server)
	}
	if cfg.PageSize != 20 {
		t.Errorf("page_size default: %d", cfg.PageSize)
	}
}

func TestPageSizeMustBePositive(t *testing.T) {
	if _, err := Load(writeConfig(t, minimal+"page_size: -5\n")); err == nil {
		t.Error("negative page_size should be rejected")
	}
	cfg, err := Load(writeConfig(t, minimal+"page_size: 7\n"))
	if err != nil || cfg.PageSize != 7 {
		t.Errorf("page_size 7: cfg=%+v err=%v", cfg, err)
	}
}

func TestEnvOverridesSecrets(t *testing.T) {
	t.Setenv("EVENTS_REFRESH_TOKEN", "from-env")
	t.Setenv("EVENTS_NTFY_TOPIC", "topic-from-env")
	cfg, err := Load(writeConfig(t, minimal+"refresh_token: from-file\nntfy:\n  topic: from-file\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.RefreshToken != "from-env" || cfg.Ntfy.Topic != "topic-from-env" {
		t.Errorf("env did not override: token=%q topic=%q", cfg.RefreshToken, cfg.Ntfy.Topic)
	}
}

func TestUnknownKeyRejected(t *testing.T) {
	_, err := Load(writeConfig(t, minimal+"horizon: 60d\n"))
	if err == nil || !strings.Contains(err.Error(), "horizon") {
		t.Fatalf("expected error for unknown key, got %v", err)
	}
}

func TestValidation(t *testing.T) {
	cases := map[string]string{
		"no enabled sources": "sources:\n  - name: a\n    url: https://x.example\n    enabled: false\n",
		"duplicate names":    "sources:\n  - name: a\n    url: https://x.example\n    enabled: true\n  - name: a\n    url: https://y.example\n    enabled: true\n",
		"bad url":            "sources:\n  - name: a\n    url: not-a-url\n    enabled: true\n",
		"zero horizon":       minimal + "horizon_days: -1\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(writeConfig(t, body)); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestFilters(t *testing.T) {
	f := Filters{Include: []string{"jazz"}, Exclude: []string{"karaoke"}}
	evs := []event.Event{
		{Title: "Jazz Night"},
		{Title: "Jazz karaoke"},
		{Title: "Techno", Description: "with JAZZ guests"},
		{Title: "Photo walk"},
	}
	got := f.Apply(evs)
	if len(got) != 2 || got[0].Title != "Jazz Night" || got[1].Title != "Techno" {
		t.Fatalf("Apply = %+v", got)
	}

	open := Filters{Exclude: []string{"pub crawl"}}
	if n := len(open.Apply(evs)); n != 4 {
		t.Errorf("no include list: kept %d, want 4", n)
	}
}

func TestCategories(t *testing.T) {
	body := minimal + `
categories:
  music: [concert, jazz]
  art: [art, photo]
`
	cfg, err := Load(writeConfig(t, body))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.HasCategory("music") || cfg.HasCategory("sport") {
		t.Fatal("HasCategory wrong")
	}

	e := event.Event{Title: "Jazz Concert", Description: "Live photo session"}
	got := cfg.CategoriesOf(e)
	if len(got) != 2 || got[0] != "art" || got[1] != "music" {
		t.Errorf("CategoriesOf = %v, want [art music]", got)
	}
	if !cfg.InCategory(e, "music") || cfg.InCategory(e, "sport") {
		t.Error("InCategory wrong")
	}

	// The venue and the source's tags count too.
	if !cfg.InCategory(event.Event{Title: "Naza", Venue: "Jazz Book Club"}, "music") {
		t.Error("venue not matched")
	}
	if got := cfg.CategoriesOf(event.Event{Title: "Naza", Tags: []string{"concert"}}); len(got) != 1 || got[0] != "music" {
		t.Errorf("tags not matched: %v", got)
	}

	// A two-word keyword matches across a line break in the description.
	clubs, err := Load(writeConfig(t, minimal+`
categories:
  community: [book club]
`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !clubs.InCategory(event.Event{Title: "Friday", Description: "Join our book\nclub tonight"}, "community") {
		t.Error("two-word keyword did not match across a line break")
	}

	// Whole words only: "art" must not match "party" or "start".
	if cfg.InCategory(event.Event{Title: "Christmas party, start 9pm"}, "art") {
		t.Error("art matched inside another word")
	}
}

func TestCategoryValidation(t *testing.T) {
	cases := map[string]string{
		"reserved name": minimal + "categories:\n  healthz: [x]\n",
		"bad name":      minimal + "categories:\n  Music!: [x]\n",
		"no keywords":   minimal + "categories:\n  music: []\n",
		"empty keyword": minimal + "categories:\n  music: [\" \"]\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(writeConfig(t, body)); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestSourceTypeValidation(t *testing.T) {
	ok := "sources:\n  - name: q\n    url: https://quantic.pub\n    type: tribe\n    enabled: true\n"
	if _, err := Load(writeConfig(t, ok)); err != nil {
		t.Fatalf("tribe type should load: %v", err)
	}
	bad := "sources:\n  - name: q\n    url: https://quantic.pub\n    type: rss\n    enabled: true\n"
	if _, err := Load(writeConfig(t, bad)); err == nil {
		t.Fatal("unknown source type should be rejected")
	}
}

func TestDisabledSourcesAreHidden(t *testing.T) {
	cfg, err := Load(writeConfig(t, `
sources:
  - name: meetup
    url: https://www.meetup.com/find/ro--bucharest/
    enabled: true
  - name: old
    url: https://example.com/
    enabled: false
`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	names := cfg.SourceNames()
	if len(names) != 1 || names[0] != "meetup" {
		t.Errorf("SourceNames = %v, want only enabled sources", names)
	}
	if cfg.SourceEnabled("old") || !cfg.SourceEnabled("meetup") {
		t.Error("SourceEnabled wrong for enabled/disabled sources")
	}
}

func TestPrimaryCategory(t *testing.T) {
	cfg, err := Load(writeConfig(t, minimal+`
categories:
  art: [design, art]
  theatre: [teatrul, theatre]
  film: [film]
`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cases := []struct {
		name string
		e    event.Event
		want string
	}{
		{"source label wins", event.Event{Title: "Naza", Tags: []string{"film"}, Description: "art design"}, "film"},
		{"venue beats description", event.Event{Title: "Orgiile Otiliei", Venue: "Teatrul Infinit", Description: "costume design"}, "theatre"},
		{"alphabetical when only the description matches", event.Event{Title: "X", Description: "film and design"}, "art"},
		{"none", event.Event{Title: "Board games"}, ""},
	}
	for _, c := range cases {
		if got := cfg.PrimaryCategory(c.e); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
