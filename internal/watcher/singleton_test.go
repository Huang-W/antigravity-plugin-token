package watcher

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Huang-W/antigravity-plugin-token/internal/schema"
)

func TestAcquireLeaderHandoffAndCancel(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "run", "watcher.lock")

	leader1, err := AcquireLeader(context.Background(), lockPath)
	if err != nil {
		t.Fatalf("first AcquireLeader failed: %v", err)
	}
	defer leader1.Release()

	rawPID, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatalf("read lockfile failed: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(rawPID)))
	if err != nil || pid != os.Getpid() {
		t.Fatalf("lockfile PID = %q, want %d (err=%v)", string(rawPID), os.Getpid(), err)
	}
	if gotPID, err := ReadLockPID(lockPath); err != nil || gotPID != os.Getpid() {
		t.Fatalf("ReadLockPID(%q) = (%d, %v), want (%d, nil)", lockPath, gotPID, err, os.Getpid())
	}

	// Standby with short timeout should cancel cleanly while leader1 holds lock.
	cancelCtx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	if _, err := AcquireLeader(cancelCtx, lockPath); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("standby cancelled err = %v, want context.DeadlineExceeded", err)
	}

	// Standby waiting indefinitely should block until leader1 releases, then take over.
	type result struct {
		s   *Singleton
		err error
	}
	acquiredCh := make(chan result, 1)
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer waitCancel()
	go func() {
		s, err := AcquireLeader(waitCtx, lockPath)
		acquiredCh <- result{s: s, err: err}
	}()

	// Ensure standby is actually blocked while leader1 holds lock.
	select {
	case res := <-acquiredCh:
		if res.s != nil {
			_ = res.s.Release()
		}
		t.Fatalf("second AcquireLeader returned prematurely while lock held: %v", res.err)
	case <-time.After(100 * time.Millisecond):
	}

	if err := leader1.Release(); err != nil {
		t.Fatalf("leader1.Release failed: %v", err)
	}
	// Double release should be a no-op.
	if err := leader1.Release(); err != nil {
		t.Fatalf("second leader1.Release failed: %v", err)
	}

	select {
	case res := <-acquiredCh:
		if res.err != nil {
			t.Fatalf("standby AcquireLeader failed after release: %v", res.err)
		}
		defer res.s.Release()
	case <-time.After(2 * time.Second):
		t.Fatal("standby AcquireLeader did not acquire lock after leader1.Release")
	}
}

func TestServeAndQueryStatusSocket(t *testing.T) {
	// Keep the Unix socket path short to stay well below macOS's 104-byte sun_path limit.
	sockDir, err := os.MkdirTemp("", "agy-*")
	if err != nil {
		t.Fatalf("create temp socket dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "w.sock")

	// Create a stale file at sockPath to verify ServeStatusSocket cleans it up.
	if err := os.WriteFile(sockPath, []byte("stale"), 0o600); err != nil {
		t.Fatalf("write stale socket failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	startedAt := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	lastTok := startedAt.Add(30 * time.Second)
	want := schema.WatcherStatus{
		LeaderPID:        4242,
		StartedAt:        startedAt,
		DBPath:           "/tmp/watcher.db",
		BrainDir:         "/tmp/brain",
		TokenEventCount:  12,
		TrackedFiles:     2,
		LastTokenEventAt: &lastTok,
	}

	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- ServeStatusSocket(ctx, sockPath, func(context.Context) (schema.WatcherStatus, error) {
			return want, nil
		})
	}()

	// Poll briefly until socket is ready.
	var got *schema.WatcherStatus
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case serr := <-serveErrCh:
			t.Fatalf("ServeStatusSocket exited early: %v", serr)
		default:
		}
		got, err = QueryStatusSocket(context.Background(), sockPath)
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("QueryStatusSocket failed: %v", err)
	}

	if got.LeaderPID != want.LeaderPID ||
		got.TokenEventCount != want.TokenEventCount ||
		got.TrackedFiles != want.TrackedFiles ||
		got.DBPath != want.DBPath ||
		got.BrainDir != want.BrainDir {
		t.Fatalf("got status = %+v, want %+v", got, want)
	}
	if got.LastTokenEventAt == nil || !got.LastTokenEventAt.Equal(lastTok) {
		t.Fatalf("LastTokenEventAt = %v, want %v", got.LastTokenEventAt, lastTok)
	}

	// Cancel context and verify clean shutdown and socket removal.
	cancel()
	select {
	case err := <-serveErrCh:
		if err != nil {
			t.Fatalf("ServeStatusSocket returned error on shutdown: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ServeStatusSocket did not stop on cancel")
	}

	if _, err := os.Stat(sockPath); !os.IsNotExist(err) {
		t.Fatalf("expected socket %s to be removed on shutdown, stat err=%v", sockPath, err)
	}
}
