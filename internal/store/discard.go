package store

import (
	"context"
	"fmt"
	"time"
)

const schemaDiscarded = `
CREATE TABLE IF NOT EXISTS discarded (
	id           TEXT PRIMARY KEY,
	discarded_at INTEGER NOT NULL
);`

// Discard hides an event from the page and feeds until it is restored.
// Discards are kept in their own table, so scrapes never clear them.
func (s *Store) Discard(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO discarded (id, discarded_at) VALUES (?, ?)`, id, time.Now().Unix())
	if err != nil {
		return fmt.Errorf("discard %s: %w", id, err)
	}
	return nil
}

// Restore undoes Discard. Restoring an event that isn't discarded is a no-op.
func (s *Store) Restore(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM discarded WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("restore %s: %w", id, err)
	}
	return nil
}

// DiscardedIDs returns the set of discarded event IDs.
func (s *Store) DiscardedIDs(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM discarded`)
	if err != nil {
		return nil, fmt.Errorf("query discarded: %w", err)
	}
	defer rows.Close()

	out := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan discarded: %w", err)
		}
		out[id] = true
	}
	return out, rows.Err()
}
