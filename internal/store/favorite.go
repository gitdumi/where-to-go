package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

const schemaFavorites = `
CREATE TABLE IF NOT EXISTS favorites (
	id       TEXT PRIMARY KEY,
	saved_at INTEGER NOT NULL
);`

// Favorite saves events. A favorite can't also be discarded, so this restores
// them if they were. Like discards, favorites have their own table, and events
// are never deleted, so a favorite outlives the event's listing.
func (s *Store) Favorite(ctx context.Context, ids ...string) error {
	now := time.Now().Unix()
	return s.eachID(ctx, "favorite", ids, func(tx *sql.Tx, id string) error {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO favorites (id, saved_at) VALUES (?, ?)`, id, now); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM discarded WHERE id = ?`, id)
		return err
	})
}

// Unfavorite undoes Favorite. Unfavoriting an event that isn't saved is a no-op.
func (s *Store) Unfavorite(ctx context.Context, ids ...string) error {
	return s.eachID(ctx, "unfavorite", ids, func(tx *sql.Tx, id string) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM favorites WHERE id = ?`, id)
		return err
	})
}

// FavoriteIDs returns the set of saved event IDs.
func (s *Store) FavoriteIDs(ctx context.Context) (map[string]bool, error) {
	return s.idSet(ctx, `SELECT id FROM favorites`)
}

// idSet runs a query that selects one ID column and returns the IDs as a set.
func (s *Store) idSet(ctx context.Context, query string) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("query ids: %w", err)
	}
	defer rows.Close()

	out := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan id: %w", err)
		}
		out[id] = true
	}
	return out, rows.Err()
}
