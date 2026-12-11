package watcher

import (
	"context"
	"time"
)

// ScanAll walks brainDir and incrementally tails every discovered transcript.jsonl file,
// returning the total number of newly inserted token events. If brainDir does not exist, it
// returns (0, nil). A successful scan records last_scan_at in watcher_meta and performs
// retention pruning at most once per defaultPruneInterval (24h).
func (t *Tailer) ScanAll(ctx context.Context) (int64, error) {
	n, err := t.scanAll(ctx)
	if err == nil {
		t.mu.Lock()
		retention := t.retention
		t.mu.Unlock()
		now := time.Now().UTC()
		if retention > 0 && t.shouldPrune(ctx, now) {
			cutoff := now.Add(-retention)
			pruned, pErr := t.store.PruneTokenEventsBefore(ctx, cutoff)
			if pErr != nil {
				t.logger.Warn("failed to prune expired token events", "err", pErr)
			} else {
				if pruned > 0 {
					t.logger.Info("pruned expired token events", "count", pruned, "cutoff", cutoff.Format(time.RFC3339))
				}
				_ = t.store.SetMeta(ctx, MetaLastPruneAt, now.Format(time.RFC3339Nano))
			}
		}
		_ = t.store.SetMeta(ctx, MetaLastScanAt, now.Format(time.RFC3339Nano))
	}
	return n, err
}

func (t *Tailer) shouldPrune(ctx context.Context, now time.Time) bool {
	raw, ok, err := t.store.GetMeta(ctx, MetaLastPruneAt)
	if err != nil || !ok {
		return true
	}
	lastPrune, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return true
	}
	return now.Sub(lastPrune) >= defaultPruneInterval
}
