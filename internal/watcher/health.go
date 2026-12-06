package watcher

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Watcher meta keys recording daemon health for status reporting.
const (
	MetaLastScanAt = "last_scan_at"
)

// ScanAll walks brainDir and incrementally tails every discovered transcript.jsonl file,
// returning the total number of newly inserted token events. If brainDir does not exist, it
// returns (0, nil). A successful scan records last_scan_at in watcher_meta.
func (t *Tailer) ScanAll(ctx context.Context) (int64, error) {
	n, err := t.scanAll(ctx)
	if err == nil {
		t.mu.Lock()
		retention := t.retention
		t.mu.Unlock()
		if retention > 0 {
			cutoff := time.Now().UTC().Add(-retention)
			pruned, pErr := t.store.PruneTokenEventsBefore(ctx, cutoff)
			if pErr != nil {
				t.logger.Warn("failed to prune expired token events", "err", pErr)
			} else if pruned > 0 {
				t.logger.Info("pruned expired token events", "count", pruned, "cutoff", cutoff.Format(time.RFC3339))
			}
		}
		_ = t.store.SetMeta(ctx, MetaLastScanAt, time.Now().UTC().Format(time.RFC3339Nano))
	}
	return n, err
}

// ReadLockPID parses the leader PID written to lockPath by AcquireLeader.
func ReadLockPID(lockPath string) (int, error) {
	raw, err := os.ReadFile(lockPath)
	if err != nil {
		return 0, fmt.Errorf("read lock file: %w", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		return 0, fmt.Errorf("invalid pid in lock file %s", lockPath)
	}
	return pid, nil
}
