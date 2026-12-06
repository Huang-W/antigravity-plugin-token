package watcher

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/huang-w/antigravity-token-watcher/internal/store"
)

func TestHealthMetaAndReadLockPID(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "w.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Successful scan records last_scan_at.
	tailer := NewTailer(filepath.Join(tmp, "brain"), st, nil)
	if _, err := tailer.ScanAll(ctx); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := st.GetMeta(ctx, MetaLastScanAt); !ok || v == "" {
		t.Fatalf("last_scan_at not recorded")
	}

	lock := filepath.Join(tmp, "watcher.lock")
	if _, err := ReadLockPID(lock); err == nil {
		t.Fatal("expected error for missing lock")
	}
	if err := os.WriteFile(lock, []byte("4242\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if pid, err := ReadLockPID(lock); err != nil || pid != 4242 {
		t.Fatalf("pid=%d err=%v", pid, err)
	}
}
