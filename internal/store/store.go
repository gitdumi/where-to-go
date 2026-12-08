// Package store persists events in SQLite so that each run can tell which
// events are new.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"where-to-go/internal/event"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, registers "sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS events (
	id          TEXT PRIMARY KEY,
	title       TEXT NOT NULL,
	start_ts    INTEGER NOT NULL,
	end_ts      INTEGER NOT NULL,
	venue       TEXT NOT NULL,
	url         TEXT NOT NULL,
	price       TEXT NOT NULL,
	image       TEXT NOT NULL,
	description TEXT NOT NULL,
	tags        TEXT NOT NULL, -- JSON array
	source      TEXT NOT NULL,
	first_seen  INTEGER NOT NULL,
	last_seen   INTEGER NOT NULL
);`

// Store is a SQLite-backed event store. It is safe for concurrent use.
type Store struct {
	db *sql.DB
}

// Open opens (creating if needed) the SQLite database at path.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite allows one writer at a time; a single connection avoids SQLITE_BUSY.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema + schemaDiscarded + schemaFavorites); err != nil {
		db.Close()
		return nil, fmt.Errorf("create schema: %w", err)
	}
	return &Store{db: db}, nil
}

// Close releases the database handle.
func (s *Store) Close() error {
	return s.db.Close()
}

// Upsert stores the given events in one transaction. Events whose ID is not
// yet in the store are inserted and returned, with FirstSeen set to now.
// Events already present have their mutable fields refreshed (title, time,
// venue, price, ...) and keep their original FirstSeen. Returned events are
// therefore exactly the "new since last run" set.
func (s *Store) Upsert(ctx context.Context, events []event.Event) ([]event.Event, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback() // no-op after a successful Commit

	now := time.Now()
	var added []event.Event

	for _, e := range events {
		tags, err := json.Marshal(e.Tags)
		if err != nil {
			return nil, fmt.Errorf("encode tags for %q: %w", e.URL, err)
		}

		res, err := tx.ExecContext(ctx, `
			INSERT INTO events
				(id, title, start_ts, end_ts, venue, url, price, image, description, tags, source, first_seen, last_seen)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO NOTHING`,
			e.ID, e.Title, unixOrZero(e.Start), unixOrZero(e.End), e.Venue, e.URL,
			e.Price, e.Image, e.Description, string(tags), e.Source,
			now.Unix(), now.Unix(),
		)
		if err != nil {
			return nil, fmt.Errorf("insert %q: %w", e.ID, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return nil, fmt.Errorf("rows affected: %w", err)
		}
		if n == 1 {
			e.FirstSeen = now
			added = append(added, e)
			continue
		}

		_, err = tx.ExecContext(ctx, `
			UPDATE events
			SET title = ?, start_ts = ?, end_ts = ?, venue = ?, url = ?,
			    price = ?, image = ?, description = ?, tags = ?, last_seen = ?
			WHERE id = ?`,
			e.Title, unixOrZero(e.Start), unixOrZero(e.End), e.Venue, e.URL,
			e.Price, e.Image, e.Description, string(tags), now.Unix(), e.ID,
		)
		if err != nil {
			return nil, fmt.Errorf("update %q: %w", e.ID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return added, nil
}

// All returns every stored event.
func (s *Store) All(ctx context.Context) ([]event.Event, error) {
	return s.query(ctx, "")
}

// Get returns the event with this ID. ok is false if there is none.
func (s *Store) Get(ctx context.Context, id string) (e event.Event, ok bool, err error) {
	evs, err := s.query(ctx, "WHERE id = ?", id)
	if err != nil || len(evs) == 0 {
		return event.Event{}, false, err
	}
	return evs[0], true, nil
}

// query returns the events matching an optional WHERE clause.
func (s *Store) query(ctx context.Context, where string, args ...any) ([]event.Event, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, title, start_ts, end_ts, venue, url, price, image, description, tags, source, first_seen
		FROM events `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("query events: %w", err)
	}
	defer rows.Close()

	var out []event.Event
	for rows.Next() {
		var e event.Event
		var start, end, first int64
		var tags string
		if err := rows.Scan(&e.ID, &e.Title, &start, &end, &e.Venue, &e.URL, &e.Price,
			&e.Image, &e.Description, &tags, &e.Source, &first); err != nil {
			return nil, fmt.Errorf("scan event: %w", err)
		}
		e.Start = fromUnix(start)
		e.End = fromUnix(end)
		e.FirstSeen = time.Unix(first, 0)
		if err := json.Unmarshal([]byte(tags), &e.Tags); err != nil {
			return nil, fmt.Errorf("decode tags for %s: %w", e.ID, err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func fromUnix(n int64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(n, 0)
}
