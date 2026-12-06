// Package config loads runtime configuration for agy-token-watcher from environment variables and default paths.
package config

import "time"

// Config holds runtime configuration for the watcher daemon and CLI commands.
type Config struct {
	// DataDir is the directory for watcher state files (database, lock, and socket).
	// Configured via PLUGIN_DATA (default: ~/.gemini/antigravity-cli/plugin_data/antigravity-token-watcher).
	DataDir string

	// DBPath is the filesystem path to the SQLite database file.
	// Configured via AGY_WATCHER_DB_PATH (default: <DataDir>/watcher.db).
	DBPath string

	// LockPath is the filesystem path to the leader election lock file,
	// derived as <DataDir>/watcher.lock.
	LockPath string

	// SocketPath is the filesystem path to the local IPC Unix socket,
	// derived as <DataDir>/watcher.sock.
	SocketPath string

	// BrainDir is the Antigravity CLI brain directory scanned for transcript.jsonl files.
	// Configured via AGY_WATCHER_BRAIN_DIR (default: ~/.gemini/antigravity-cli/brain).
	BrainDir string

	// RescanInterval is how often the watcher rescans BrainDir for new or updated transcripts.
	// Configured via AGY_WATCHER_RESCAN_INTERVAL as a positive Go duration (default: 1m).
	RescanInterval time.Duration
}
