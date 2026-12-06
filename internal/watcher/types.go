// Package watcher implements singleton leader election, transcript tailing, and status IPC for the background watcher daemon.
package watcher

import (
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/Huang-W/antigravity-plugin-token/internal/store"
)

// Singleton represents an exclusive advisory flock held on a lock file by the active leader process.
type Singleton struct {
	file *os.File
	path string
}

// Tailer incrementally tails conversation transcript.jsonl files under a brain directory
// and persists parsed MODEL PLANNER_RESPONSE token events into a Store.
type Tailer struct {
	brainDir  string
	store     *store.Store
	logger    *slog.Logger
	retention time.Duration
	mu        sync.Mutex
}
