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

func TestTryAcquireLeader(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "run", "watcher.lock")

	s1, acquired, err := TryAcquireLeader(context.Background(), lockPath)
	if err != nil {
		t.Fatalf("first TryAcquireLeader failed: %v", err)
	}
	if !acquired || s1 == nil {
		t.Fatalf("expected acquired=true, got acquired=%v s1=%v", acquired, s1)
	}

	// Second non-blocking attempt while held should return (nil, false, nil) immediately.
	s2, acquired2, err := TryAcquireLeader(context.Background(), lockPath)
	if err != nil {
		t.Fatalf("second TryAcquireLeader failed: %v", err)
	}
	if acquired2 || s2 != nil {
		if s2 != nil {
			_ = s2.Release()
		}
		t.Fatalf("expected acquired=false while locked, got acquired=%v", acquired2)
	}

	if err := s1.Release(); err != nil {
		t.Fatalf("s1.Release failed: %v", err)
	}

	// After release, TryAcquireLeader should succeed again.
	s3, acquired3, err := TryAcquireLeader(context.Background(), lockPath)
	if err != nil || !acquired3 || s3 == nil {
		t.Fatalf("TryAcquireLeader after release = (%v, %v, %v), want acquired=true", s3, acquired3, err)
	}
	_ = s3.Release()
}
