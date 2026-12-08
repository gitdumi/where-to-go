package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

const schemaDiscarded = `
CREATE TABLE IF NOT EXISTS discarded (
	id           TEXT PRIMARY KEY,
	discarded_at INTEGER NOT NULL
);`

// Discard hides events from the page and feeds until they are restored.
// Discards are kept in their own table, so scrapes never clear them. A
// discarded event can't also be a favorite, so this unsaves them.
func (s *Store) Discard(ctx context.Context, ids ...string) error {
	now := time.Now().Unix()
	return s.eachID(ctx, "discard", ids, func(tx *sql.Tx, id string) error {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR REPLACE INTO discarded (id, discarded_at) VALUES (?, ?)`, id, now); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM favorites WHERE id = ?`, id)
		return err
	})
}

// Restore undoes Discard. Restoring an event that isn't discarded is a no-op.
func (s *Store) Restore(ctx context.Context, ids ...string) error {
	return s.eachID(ctx, "restore", ids, func(tx *sql.Tx, id string) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM discarded WHERE id = ?`, id)
		return err
	})
}

// DiscardedIDs returns the set of discarded event IDs.
func (s *Store) DiscardedIDs(ctx context.Context) (map[string]bool, error) {
	return s.idSet(ctx, `SELECT id FROM discarded`)
}

// eachID runs fn for every ID in one transaction, so the copies of a merged
// event are marked together or not at all.
func (s *Store) eachID(ctx context.Context, what string, ids []string, fn func(*sql.Tx, string) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("%s: begin tx: %w", what, err)
	}
	defer tx.Rollback() // no-op after a successful Commit
	for _, id := range ids {
		if err := fn(tx, id); err != nil {
			return fmt.Errorf("%s %s: %w", what, id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%s: commit: %w", what, err)
	}
	return nil
}
