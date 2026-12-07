// Package source defines the interface every event source implements.
package source

import (
	"context"

	"bucharest-events/internal/event"
)

// Source fetches events from one upstream site or API.
//
// Implementations must be safe to call from a single goroutine at a time.
// A returned error means this source failed for this run; the caller logs it
// and continues with the other sources.
type Source interface {
	// Name is a short, unique, stable identifier (e.g. "eventbook").
	// It is stored with each event and used in event IDs, so do not change it.
	Name() string

	// Fetch returns the events currently listed by the source.
	// Implementations should respect ctx cancellation and set Event.Source to Name().
	Fetch(ctx context.Context) ([]event.Event, error)
}
