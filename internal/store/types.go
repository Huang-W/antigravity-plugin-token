// Package store provides SQLite WAL persistence for token usage events, file tail offsets, and watcher metadata.
package store

import "database/sql"

// Store provides SQLite WAL persistence for token events, file offsets, and metadata.
type Store struct {
	db       *sql.DB
	readOnly bool
}
