package main

import (
	"github.com/Huang-W/antigravity-plugin-token/internal/query"
	"github.com/Huang-W/antigravity-plugin-token/internal/schema"
)

type parsedQuery struct {
	opts   query.Options
	format string
	dbPath string
	help   bool
}

// statusReport represents the JSON payload printed by the status subcommand.
type statusReport struct {
	// LeaderActive reports whether a singleton watcher daemon currently holds the leader lock.
	LeaderActive bool `json:"leader_active"`
	// Source identifies where the status metrics were obtained ("socket", "sqlite", or "none").
	Source string `json:"source"`
	// WatcherStatus embeds the underlying watcher runtime and database statistics.
	*schema.WatcherStatus
	// Note provides an optional human-readable explanation when status data is unavailable.
	Note string `json:"note,omitempty"`
	// LogPath is the path to the daemon log file.
	LogPath string `json:"log_path,omitempty"`
}
