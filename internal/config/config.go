// Package config loads and validates the YAML configuration file.
package config

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"where-to-go/internal/event"
)

// Config is the full configuration. See config.yaml.
type Config struct {
	Listen       string              `yaml:"listen"`        // address to serve on, e.g. ":8080"
	DBPath       string              `yaml:"db_path"`       // SQLite file
	PublicURL    string              `yaml:"public_url"`    // used as the feed's link
	Interval     time.Duration       `yaml:"interval"`      // how often to scrape, e.g. "1h"
	HorizonDays  int                 `yaml:"horizon_days"`  // show events starting within this many days
	PageSize     int                 `yaml:"page_size"`     // events per page on the browser page; more load on scroll
	RefreshToken string              `yaml:"refresh_token"` // enables POST /refresh when set; env EVENTS_REFRESH_TOKEN overrides
	Ntfy         Ntfy                `yaml:"ntfy"`
	Sources      []Source            `yaml:"sources"`
	Filters      Filters             `yaml:"filters"`
	Categories   map[string][]string `yaml:"categories"` // name -> keywords; each gets a feed at /<name>

	categoryRes map[string][]*regexp.Regexp // compiled from Categories at load time
}

// Ntfy configures push notifications. Notifications are off when Topic is empty.
type Ntfy struct {
	Server string `yaml:"server"`
	Topic  string `yaml:"topic"` // env EVENTS_NTFY_TOPIC overrides
}

// Source is one site to scrape.
type Source struct {
	Name    string `yaml:"name"` // unique; part of event IDs, so don't rename casually
	URL     string `yaml:"url"`
	Enabled bool   `yaml:"enabled"`
	// Type is how the events are read: "jsonld" (default) for schema.org event
	// markup on a page, "tribe" for a WordPress site running The Events Calendar,
	// "eventbook" or "iabilet" for those sites' pages, "mystage" for mySTAGE's
	// feed, "artrabbit" for an Art Rabbit listing page, "artlogic" for the
	// exhibitions page of a gallery site built on Artlogic, or "zilesinopti"
	// for Zile și Nopți's exhibition program.
	Type string `yaml:"type"`
}

// Source types accepted in config.
const (
	SourceJSONLD    = "jsonld"
	SourceTribe     = "tribe"
	SourceEventbook = "eventbook"
	SourceIabilet   = "iabilet"
	SourceMystage   = "mystage"
	SourceArtRabbit = "artrabbit"
	SourceArtlogic  = "artlogic"
	SourceZSN       = "zilesinopti"
)

// Filters decide which events are kept. Matching is case-insensitive and
// checks the title and description.
type Filters struct {
	Include []string `yaml:"include"` // if non-empty, keep only events matching one of these
	Exclude []string `yaml:"exclude"` // drop events matching any of these
}

// Load reads path, applies defaults and environment overrides, and validates.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	cfg := &Config{}
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true) // catch typos like "horizon" instead of "horizon_days"
	if err := dec.Decode(cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	cfg.applyDefaults()
	cfg.applyEnv()
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}
	return cfg, nil
}

func (c *Config) applyDefaults() {
	if c.Listen == "" {
		c.Listen = ":8080"
	}
	if c.DBPath == "" {
		c.DBPath = "events.db"
	}
	if c.PublicURL == "" {
		c.PublicURL = "http://localhost" + c.Listen
	}
	if c.Interval == 0 {
		c.Interval = time.Hour
	}
	if c.HorizonDays == 0 {
		c.HorizonDays = 60
	}
	if c.PageSize == 0 {
		c.PageSize = 20
	}
	if c.Ntfy.Server == "" {
		c.Ntfy.Server = "https://ntfy.sh"
	}
}

func (c *Config) applyEnv() {
	if v := os.Getenv("EVENTS_REFRESH_TOKEN"); v != "" {
		c.RefreshToken = v
	}
	if v := os.Getenv("EVENTS_NTFY_TOPIC"); v != "" {
		c.Ntfy.Topic = v
	}
}

func (c *Config) validate() error {
	if c.Interval <= 0 {
		return fmt.Errorf("interval must be positive")
	}
	if c.HorizonDays <= 0 {
		return fmt.Errorf("horizon_days must be positive")
	}
	if c.PageSize <= 0 {
		return fmt.Errorf("page_size must be positive")
	}

	seen := make(map[string]bool)
	enabled := 0
	for _, s := range c.Sources {
		if s.Name == "" {
			return fmt.Errorf("a source has no name")
		}
		if seen[s.Name] {
			return fmt.Errorf("duplicate source name %q", s.Name)
		}
		seen[s.Name] = true
		u, err := url.Parse(s.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("source %q: invalid url %q", s.Name, s.URL)
		}
		switch s.Type {
		case "", SourceJSONLD, SourceTribe, SourceEventbook, SourceIabilet, SourceMystage, SourceArtRabbit, SourceArtlogic, SourceZSN:
		default:
			return fmt.Errorf("source %q: unknown type %q", s.Name, s.Type)
		}
		if s.Enabled {
			enabled++
		}
	}
	if enabled == 0 {
		return fmt.Errorf("no sources are enabled")
	}
	return c.compileCategories()
}

var categoryName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// reservedPaths are routes the server already uses, so a category can't take them.
var reservedPaths = map[string]bool{"healthz": true, "refresh": true, "feed": true, "events": true, "static": true}

func (c *Config) compileCategories() error {
	c.categoryRes = make(map[string][]*regexp.Regexp, len(c.Categories))
	for name, words := range c.Categories {
		if !categoryName.MatchString(name) || reservedPaths[name] {
			return fmt.Errorf("category name %q must be lowercase letters, digits or dashes, and not reserved", name)
		}
		if len(words) == 0 {
			return fmt.Errorf("category %q has no keywords", name)
		}
		for _, w := range words {
			w = strings.TrimSpace(w)
			if w == "" {
				return fmt.Errorf("category %q has an empty keyword", name)
			}
			// Whole-word match: "art" must not match "party".
			re, err := regexp.Compile(`(?i)(^|[^\p{L}\p{N}])` + regexp.QuoteMeta(w) + `($|[^\p{L}\p{N}])`)
			if err != nil {
				return fmt.Errorf("category %q keyword %q: %w", name, w, err)
			}
			c.categoryRes[name] = append(c.categoryRes[name], re)
		}
	}
	return nil
}

// HasCategory reports whether a category with this name is configured.
func (c *Config) HasCategory(name string) bool {
	_, ok := c.categoryRes[name]
	return ok
}

// categoryText is what category keywords are matched against: the title,
// venue, the source's own tags (e.g. Eventbook's "film" section) and the
// description. The venue matters for places like "Cinema Union", whose events
// often don't say "film" anywhere else.
// Whitespace, including the line breaks kept in descriptions, is collapsed so
// a keyword like "book club" still matches when the words are on two lines.
func categoryText(e event.Event) string {
	return strings.Join(strings.Fields(e.Title+" "+e.Venue+" "+strings.Join(e.Tags, " ")+" "+e.Description), " ")
}

// CategoriesOf returns the sorted names of every category the event matches.
func (c *Config) CategoriesOf(e event.Event) []string {
	text := categoryText(e)
	var out []string
	for name, res := range c.categoryRes {
		for _, re := range res {
			if re.MatchString(text) {
				out = append(out, name)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

// PrimaryCategory picks the one category that best describes the event, for
// its icon and colour when it has no image: first one matched by the source's
// own labels (e.g. Eventbook's "film" section), then one matched by the title
// or venue, and only then the first in alphabetical order. So a play whose
// description mentions "design" shows as theatre, not art. "" if none match.
func (c *Config) PrimaryCategory(e event.Event) string {
	cats := c.CategoriesOf(e)
	if len(cats) == 0 {
		return ""
	}
	for _, text := range []string{strings.Join(e.Tags, " "), e.Title + " " + e.Venue} {
		for _, name := range cats {
			for _, re := range c.categoryRes[name] {
				if re.MatchString(text) {
					return name
				}
			}
		}
	}
	return cats[0]
}

// InCategory reports whether the event matches the named category.
func (c *Config) InCategory(e event.Event, name string) bool {
	text := categoryText(e)
	for _, re := range c.categoryRes[name] {
		if re.MatchString(text) {
			return true
		}
	}
	return false
}

// Apply returns the events that pass the include/exclude filters.
func (f Filters) Apply(in []event.Event) []event.Event {
	out := make([]event.Event, 0, len(in))
	for _, e := range in {
		if f.keep(e) {
			out = append(out, e)
		}
	}
	return out
}

func (f Filters) keep(e event.Event) bool {
	text := strings.ToLower(e.Title + " " + e.Description)
	for _, x := range f.Exclude {
		if x = strings.ToLower(strings.TrimSpace(x)); x != "" && strings.Contains(text, x) {
			return false
		}
	}
	if len(f.Include) == 0 {
		return true
	}
	for _, x := range f.Include {
		if x = strings.ToLower(strings.TrimSpace(x)); x != "" && strings.Contains(text, x) {
			return true
		}
	}
	return false
}

// CategoryNames returns the configured category names, sorted.
func (c *Config) CategoryNames() []string {
	names := make([]string, 0, len(c.categoryRes))
	for n := range c.categoryRes {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// SourceNames returns the names of the enabled sources.
func (c *Config) SourceNames() []string {
	names := make([]string, 0, len(c.Sources))
	for _, s := range c.Sources {
		if s.Enabled {
			names = append(names, s.Name)
		}
	}
	return names
}

// SourceEnabled reports whether a source with this name is enabled. Events
// stored from a disabled source are hidden, even though they remain in the database.
func (c *Config) SourceEnabled(name string) bool {
	for _, s := range c.Sources {
		if s.Name == name {
			return s.Enabled
		}
	}
	return false
}
