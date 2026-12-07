// Package event defines the normalized event model shared by all sources,
// the store, and the feed renderer.
package event

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
)

// Event is a single happening in Bucharest, normalized from any source.
type Event struct {
	ID          string // stable hash of Source + URL; used as the feed GUID
	Title       string
	Start       time.Time
	End         time.Time // zero if unknown
	Venue       string
	URL         string // canonical link to the event page
	Price       string // free-form, e.g. "from 50 RON"; empty if unknown
	Image       string
	Description string
	Tags        []string
	Source      string    // name of the source that produced it
	FirstSeen   time.Time // set by the store on first insert
}

// NewID derives the stable ID for an event from its source name and URL.
// The same event seen again in a later run gets the same ID.
func NewID(source, url string) string {
	h := sha256.Sum256([]byte(strings.TrimSpace(source) + "\n" + strings.TrimSpace(url)))
	return hex.EncodeToString(h[:])
}
