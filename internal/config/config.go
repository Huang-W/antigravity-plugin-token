package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	defaultRescanInterval = 1 * time.Minute
	defaultRetention      = 365 * 24 * time.Hour
)

// Load builds a Config from environment variables and default paths.
//
// It resolves the user's home directory via os.UserHomeDir (falling back to "."
// on error), expands leading "~" or "~/" prefixes on path settings, and derives
// LockPath and SocketPath under DataDir. Duration settings are parsed with
// time.ParseDuration and fall back to defaults when unset, invalid, or <= 0:
//
//   - PLUGIN_DATA: DataDir (default ~/.gemini/antigravity-cli/plugin_data/agy-token)
//   - AGY_WATCHER_DB_PATH: DBPath (default <DataDir>/watcher.db)
//   - AGY_WATCHER_BRAIN_DIR: BrainDir (default ~/.gemini/antigravity-cli/brain)
//   - AGY_WATCHER_RESCAN_INTERVAL: RescanInterval (default 1m)
//   - AGY_WATCHER_RETENTION: Retention (default 365d; 0/none/off disables)
func Load() Config {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		homeDir = "."
	}

	dataDir := envOrDefault("PLUGIN_DATA", filepath.Join(homeDir, ".gemini", "antigravity-cli", "plugin_data", "agy-token"))
	dataDir = expandHome(dataDir, homeDir)

	dbPath := strings.TrimSpace(os.Getenv("AGY_WATCHER_DB_PATH"))
	if dbPath == "" {
		dbPath = filepath.Join(dataDir, "watcher.db")
	} else {
		dbPath = expandHome(dbPath, homeDir)
	}

	brainDir := envOrDefault("AGY_WATCHER_BRAIN_DIR", filepath.Join(homeDir, ".gemini", "antigravity-cli", "brain"))
	brainDir = expandHome(brainDir, homeDir)

	return Config{
		DataDir:        dataDir,
		DBPath:         dbPath,
		LockPath:       filepath.Join(dataDir, "watcher.lock"),
		SocketPath:     filepath.Join(dataDir, "watcher.sock"),
		BrainDir:       brainDir,
		RescanInterval: parseDurationEnv("AGY_WATCHER_RESCAN_INTERVAL", defaultRescanInterval),
		Retention:      parseRetentionEnv("AGY_WATCHER_RETENTION", defaultRetention),
	}
}

func envOrDefault(key, fallback string) string {
	if val := strings.TrimSpace(os.Getenv(key)); val != "" {
		return val
	}
	return fallback
}

func parseDurationEnv(key string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return fallback
	}
	return d
}

func parseRetentionEnv(key string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	low := strings.ToLower(raw)
	switch low {
	case "0", "none", "off", "unlimited":
		return 0
	}
	if strings.HasSuffix(low, "y") {
		n, err := strconv.Atoi(strings.TrimSuffix(low, "y"))
		if err != nil || n <= 0 {
			return fallback
		}
		return time.Duration(n) * 365 * 24 * time.Hour
	}
	if strings.HasSuffix(low, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(low, "d"))
		if err != nil || n <= 0 {
			return fallback
		}
		return time.Duration(n) * 24 * time.Hour
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return fallback
	}
	return d
}

func expandHome(path, homeDir string) string {
	if path == "~" {
		return homeDir
	}
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(homeDir, path[2:])
	}
	return path
}
