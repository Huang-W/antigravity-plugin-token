package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Huang-W/antigravity-plugin-token/internal/schema"
	_ "modernc.org/sqlite"
)

// Open opens the SQLite database at dbPath and returns a configured Store.
// When readOnly is true, the database is opened in read-only query-only mode and verified with Ping.
// When readOnly is false, Open creates parent directories as needed (unless dbPath is ":memory:"),
// configures WAL journal mode with a single write connection, and runs schema migrations.
func Open(dbPath string, readOnly bool) (*Store, error) {
	if dbPath == "" {
		return nil, errors.New("dbPath must not be empty")
	}

	if !readOnly && dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("create db parent dir: %w", err)
		}
	}

	var dsn string
	if dbPath == ":memory:" {
		if readOnly {
			dsn = ":memory:?mode=ro&_pragma=busy_timeout(5000)&_pragma=query_only(ON)"
		} else {
			dsn = ":memory:?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
		}
	} else {
		if readOnly {
			dsn = fmt.Sprintf("file:%s?mode=ro&_pragma=busy_timeout(5000)&_pragma=query_only(ON)", dbPath)
		} else {
			dsn = fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)", dbPath)
		}
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	if !readOnly {
		// Serialize writes within this process to avoid intra-process SQLITE_BUSY.
		db.SetMaxOpenConns(1)
	}

	s := &Store{
		db:       db,
		readOnly: readOnly,
	}

	if readOnly {
		if err := db.Ping(); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("ping read-only sqlite: %w", err)
		}
		return s, nil
	}

	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate sqlite schema: %w", err)
	}

	return s, nil
}

// Close closes the underlying SQLite database connection pool and returns any close error.
// Calling Close on a nil Store or a Store with a nil database handle is a no-op and returns nil.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) migrate() error {
	const ddl = `
CREATE TABLE IF NOT EXISTS token_events (
	conversation_id TEXT NOT NULL,
	step_index INTEGER NOT NULL,
	event_hash TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	model TEXT NOT NULL,
	input_tokens INTEGER NOT NULL,
	cache_read_tokens INTEGER NOT NULL,
	output_tokens INTEGER NOT NULL,
	total_tokens INTEGER NOT NULL,
	PRIMARY KEY (conversation_id, step_index)
);
CREATE INDEX IF NOT EXISTS idx_token_events_created_at ON token_events(created_at);

CREATE TABLE IF NOT EXISTS file_offsets (
	path TEXT PRIMARY KEY,
	offset INTEGER NOT NULL,
	inode INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS watcher_meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS command_usage (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	recorded_at INTEGER NOT NULL,
	conversation_id TEXT NOT NULL,
	hook_event TEXT NOT NULL,
	command TEXT NOT NULL,
	args TEXT NOT NULL,
	model_name TEXT NOT NULL,
	invocation_num INTEGER NOT NULL,
	short_circuited INTEGER NOT NULL,
	duration_ms INTEGER NOT NULL,
	error TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_command_usage_recorded_at ON command_usage(recorded_at);
`
	if _, err := s.db.Exec(ddl); err != nil {
		return err
	}

	rows, err := s.db.Query(`PRAGMA table_info(token_events)`)
	if err != nil {
		return fmt.Errorf("inspect token_events columns: %w", err)
	}
	hasEventHash := false
	for rows.Next() {
		var (
			cid       int
			name      string
			colType   string
			notNull   int
			dfltValue sql.NullString
			pk        int
		)
		if scanErr := rows.Scan(&cid, &name, &colType, &notNull, &dfltValue, &pk); scanErr != nil {
			_ = rows.Close()
			return fmt.Errorf("scan token_events column info: %w", scanErr)
		}
		if name == "event_hash" {
			hasEventHash = true
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate token_events column info: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close token_events column info: %w", err)
	}

	if !hasEventHash {
		if _, err := s.db.Exec(`
ALTER TABLE token_events ADD COLUMN event_hash TEXT NOT NULL DEFAULT '';
UPDATE token_events SET event_hash = conversation_id || ':' || step_index WHERE event_hash = '';
`); err != nil {
			return fmt.Errorf("backfill event_hash column: %w", err)
		}
	}

	if _, err := s.db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_token_events_event_hash ON token_events(event_hash)`); err != nil {
		return fmt.Errorf("create event_hash unique index: %w", err)
	}
	return nil
}

// InsertTokenEvents inserts events into the token_events table within a transaction
// using INSERT OR IGNORE for idempotency on both (conversation_id, step_index) and event_hash.
// It returns the count of newly inserted rows, or 0 and nil if events is empty.
func (s *Store) InsertTokenEvents(ctx context.Context, events []schema.TokenEvent) (int64, error) {
	if len(events) == 0 {
		return 0, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
INSERT OR IGNORE INTO token_events (
	conversation_id, step_index, event_hash, created_at, model,
	input_tokens, cache_read_tokens, output_tokens, total_tokens
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return 0, fmt.Errorf("prepare insert token_events: %w", err)
	}
	defer stmt.Close()

	var inserted int64
	for _, ev := range events {
		eventHash := ev.EventHash
		if eventHash == "" {
			sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d|%s|%d|%d|%d",
				ev.ConversationID,
				ev.StepIndex,
				ev.CreatedAt.UTC().UnixNano(),
				ev.Model,
				ev.InputTokens,
				ev.CacheReadTokens,
				ev.OutputTokens,
			)))
			eventHash = hex.EncodeToString(sum[:])
		}
		res, err := stmt.ExecContext(
			ctx,
			ev.ConversationID,
			ev.StepIndex,
			eventHash,
			ev.CreatedAt.UTC().UnixNano(),
			ev.Model,
			ev.InputTokens,
			ev.CacheReadTokens,
			ev.OutputTokens,
			ev.TotalTokens,
		)
		if err != nil {
			return 0, fmt.Errorf("insert token_event (%s, %d): %w", ev.ConversationID, ev.StepIndex, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, fmt.Errorf("rows affected: %w", err)
		}
		inserted += n
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit token_events: %w", err)
	}
	return inserted, nil
}

// GetFileOffset retrieves the persisted byte offset and inode for path from file_offsets.
// If no record exists for path, it returns (0, 0, false, nil).
func (s *Store) GetFileOffset(ctx context.Context, path string) (offset int64, inode uint64, found bool, err error) {
	var rawInode int64
	err = s.db.QueryRowContext(ctx, `SELECT offset, inode FROM file_offsets WHERE path = ?`, path).
		Scan(&offset, &rawInode)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, false, nil
	}
	if err != nil {
		return 0, 0, false, fmt.Errorf("query file_offsets: %w", err)
	}
	return offset, uint64(rawInode), true, nil
}

// SetFileOffset upserts the byte offset, inode, and current UTC update timestamp for path in file_offsets.
func (s *Store) SetFileOffset(ctx context.Context, path string, offset int64, inode uint64) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO file_offsets (path, offset, inode, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(path) DO UPDATE SET
	offset = excluded.offset,
	inode = excluded.inode,
	updated_at = excluded.updated_at`,
		path, offset, int64(inode), time.Now().UTC().UnixNano(),
	)
	if err != nil {
		return fmt.Errorf("upsert file_offsets: %w", err)
	}
	return nil
}

// SetMeta upserts a key-value entry in the watcher_meta table.
func (s *Store) SetMeta(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO watcher_meta (key, value)
VALUES (?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value,
	)
	if err != nil {
		return fmt.Errorf("upsert watcher_meta: %w", err)
	}
	return nil
}

// GetMeta retrieves the value associated with key from watcher_meta.
// It returns ("", false, nil) if key does not exist.
func (s *Store) GetMeta(ctx context.Context, key string) (string, bool, error) {
	var val string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM watcher_meta WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("query watcher_meta: %w", err)
	}
	return val, true, nil
}

// QueryTokenEvents returns token events whose created_at falls within [start, end] (zero times are unbounded)
// and whose model matches the optional case-insensitive modelFilter (substring match, or GLOB if modelFilter
// contains '*' or '?'). Results are ordered by created_at ascending, then step_index ascending.
func (s *Store) QueryTokenEventsFiltered(ctx context.Context, start, end time.Time, modelFilter, conversationID string) ([]schema.TokenEvent, error) {
	var where []string
	var args []any

	if !start.IsZero() {
		where = append(where, "created_at >= ?")
		args = append(args, start.UTC().UnixNano())
	}
	if !end.IsZero() {
		where = append(where, "created_at <= ?")
		args = append(args, end.UTC().UnixNano())
	}
	if modelFilter != "" {
		if strings.ContainsAny(modelFilter, "*?") {
			where = append(where, "LOWER(model) GLOB LOWER(?)")
		} else {
			where = append(where, "INSTR(LOWER(model), LOWER(?)) > 0")
		}
		args = append(args, modelFilter)
	}
	if conversationID != "" {
		if strings.ContainsAny(conversationID, "*?") {
			where = append(where, "LOWER(conversation_id) GLOB LOWER(?)")
			args = append(args, conversationID)
		} else {
			where = append(where, "LOWER(SUBSTR(conversation_id, 1, LENGTH(?))) = LOWER(?)")
			args = append(args, conversationID, conversationID)
		}
	}

	query := `
SELECT conversation_id, step_index, event_hash, created_at, model,
       input_tokens, cache_read_tokens, output_tokens, total_tokens
FROM token_events`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY created_at ASC, step_index ASC"

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query token_events: %w", err)
	}
	defer rows.Close()

	var events []schema.TokenEvent
	for rows.Next() {
		var ev schema.TokenEvent
		var createdNS int64
		if err := rows.Scan(
			&ev.ConversationID,
			&ev.StepIndex,
			&ev.EventHash,
			&createdNS,
			&ev.Model,
			&ev.InputTokens,
			&ev.CacheReadTokens,
			&ev.OutputTokens,
			&ev.TotalTokens,
		); err != nil {
			return nil, fmt.Errorf("scan token_event: %w", err)
		}
		ev.CreatedAt = time.Unix(0, createdNS).UTC()
		events = append(events, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate token_events: %w", err)
	}
	return events, nil
}

// Stats returns aggregate row counts for token_events and file_offsets,
// along with the UTC timestamp of the latest token event (nil if empty).
func (s *Store) Stats(ctx context.Context) (tokenCount, trackedFiles int64, lastTokenAt *time.Time, err error) {
	var lastTokenNS sql.NullInt64
	if err = s.db.QueryRowContext(ctx, `SELECT COUNT(*), MAX(created_at) FROM token_events`).
		Scan(&tokenCount, &lastTokenNS); err != nil {
		return 0, 0, nil, fmt.Errorf("stats token_events: %w", err)
	}
	if lastTokenNS.Valid {
		t := time.Unix(0, lastTokenNS.Int64).UTC()
		lastTokenAt = &t
	}

	if err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM file_offsets`).
		Scan(&trackedFiles); err != nil {
		return 0, 0, nil, fmt.Errorf("stats file_offsets: %w", err)
	}

	return tokenCount, trackedFiles, lastTokenAt, nil
}

// InsertCommandUsage persists a single CommandUsageEvent record into the command_usage table.
func (s *Store) InsertCommandUsage(ctx context.Context, ev schema.CommandUsageEvent) error {
	shortCircuited := 0
	if ev.ShortCircuited {
		shortCircuited = 1
	}

	_, err := s.db.ExecContext(ctx, `
INSERT INTO command_usage (
	recorded_at, conversation_id, hook_event, command, args,
	model_name, invocation_num, short_circuited, duration_ms, error
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.RecordedAt.UTC().UnixNano(),
		ev.ConversationID,
		ev.HookEvent,
		ev.Command,
		ev.Args,
		ev.ModelName,
		ev.InvocationNum,
		shortCircuited,
		ev.DurationMS,
		ev.Error,
	)
	if err != nil {
		return fmt.Errorf("insert command_usage: %w", err)
	}
	return nil
}

// QueryCommandUsage returns all persisted command usage events ordered by recorded_at ascending, then id ascending.
func (s *Store) QueryCommandUsage(ctx context.Context) ([]schema.CommandUsageEvent, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT recorded_at, conversation_id, hook_event, command, args,
       model_name, invocation_num, short_circuited, duration_ms, error
FROM command_usage
ORDER BY recorded_at ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("query command_usage: %w", err)
	}
	defer rows.Close()

	var events []schema.CommandUsageEvent
	for rows.Next() {
		var ev schema.CommandUsageEvent
		var recordedNS int64
		var shortCircuitedInt int
		if err := rows.Scan(
			&recordedNS,
			&ev.ConversationID,
			&ev.HookEvent,
			&ev.Command,
			&ev.Args,
			&ev.ModelName,
			&ev.InvocationNum,
			&shortCircuitedInt,
			&ev.DurationMS,
			&ev.Error,
		); err != nil {
			return nil, fmt.Errorf("scan command_usage: %w", err)
		}
		ev.RecordedAt = time.Unix(0, recordedNS).UTC()
		ev.ShortCircuited = shortCircuitedInt != 0
		events = append(events, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate command_usage: %w", err)
	}
	return events, nil
}

// CommandUsageCount returns the total number of rows in command_usage.
// If the table does not exist in an older read-only database, it returns (0, nil).
func (s *Store) CommandUsageCount(ctx context.Context) (int64, error) {
	var count int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM command_usage`).Scan(&count)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "no such table") {
			return 0, nil
		}
		return 0, fmt.Errorf("count command_usage: %w", err)
	}
	return count, nil
}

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

// PruneTokenEventsBefore deletes stored token events with CreatedAt strictly before cutoff
// and returns the number of deleted rows.
func (s *Store) PruneTokenEventsBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	if s.readOnly {
		return 0, errors.New("store is read-only")
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM token_events WHERE created_at < ?`, cutoff.UTC().UnixNano())
	if err != nil {
		return 0, fmt.Errorf("prune token_events: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("prune token_events rows affected: %w", err)
	}
	return n, nil
}
