package store

import (
	"context"
	"fmt"
	"time"

	"github.com/huang-w/antigravity-token-watcher/internal/schema"
)

// QueryTokenEvents returns token events within [start, end] matching the optional modelFilter.
// It is equivalent to QueryTokenEventsFiltered with an empty conversation filter.
func (s *Store) QueryTokenEvents(ctx context.Context, start, end time.Time, modelFilter string) ([]schema.TokenEvent, error) {
	return s.QueryTokenEventsFiltered(ctx, start, end, modelFilter, "")
}

// DistinctModels returns distinct non-empty model names ordered by total tokens descending
// (then name), capped at limit when limit > 0.
func (s *Store) DistinctModels(ctx context.Context, limit int) ([]string, error) {
	q := `SELECT model FROM token_events WHERE model <> '' GROUP BY model ORDER BY SUM(total_tokens) DESC, model ASC`
	var args []any
	if limit > 0 {
		q += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("query distinct models: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, fmt.Errorf("scan model: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
