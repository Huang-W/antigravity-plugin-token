// Package config loads runtime configuration for antigravity-plugin-token from environment variables and default paths.
package config

import "time"

const (
	defaultRescanInterval = 1 * time.Minute
	defaultRetention      = 365 * 24 * time.Hour
)

// Config holds runtime configuration for the watcher daemon and CLI commands.
type Config struct {
	// DataDir is the directory for watcher state files (database, lock, and socket).
	// Configured via PLUGIN_DATA (default: ~/.gemini/antigravity-cli/plugin_data/agy-token).
	DataDir string

	// DBPath is the filesystem path to the SQLite database file.
	// Configured via AGY_TOKEN_DB_PATH (default: <DataDir>/watcher.db).
	DBPath string

	// LockPath is the filesystem path to the leader election lock file,
	// derived as <DataDir>/watcher.lock.
	LockPath string

	// SocketPath is the filesystem path to the local IPC Unix socket,
	// derived as <DataDir>/watcher.sock.
	SocketPath string

	// BrainDir is the Antigravity CLI brain directory scanned for transcript.jsonl files.
	// Configured via AGY_TOKEN_BRAIN_DIR (default: ~/.gemini/antigravity-cli/brain).
	BrainDir string

	// RescanInterval is how often the watcher rescans BrainDir for new or updated transcripts.
	// Configured via AGY_TOKEN_RESCAN_INTERVAL as a positive Go duration (default: 1m).
	RescanInterval time.Duration

	// Retention is the maximum age of token_events retained by timestamp.
	// Configured via AGY_TOKEN_RETENTION (default: 365d; "0", "none", or "off" disables pruning).
	Retention time.Duration
}
