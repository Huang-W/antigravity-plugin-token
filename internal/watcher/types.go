// Package watcher implements short-lived sync locking and incremental transcript tailing.
package watcher

import (
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/Huang-W/antigravity-plugin-token/internal/store"
)

const defaultPruneInterval = 24 * time.Hour

// Watcher meta keys recording sync and pruning state for status reporting.
const (
	MetaLastScanAt  = "last_scan_at"
	MetaLastPruneAt = "last_prune_at"
)

// Singleton represents an exclusive advisory flock held on a lock file during a sync run.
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
