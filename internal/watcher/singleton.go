package watcher

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// AcquireLeader acquires an exclusive advisory flock on lockPath and writes the current process PID.
// If another leader holds the lock, AcquireLeader blocks until the lock is released or ctx is cancelled,
// returning the Singleton handle or an error.
func AcquireLeader(ctx context.Context, lockPath string) (*Singleton, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return nil, fmt.Errorf("create lock parent dir: %w", err)
	}

	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}

	locked, err := tryLockFile(ctx, f)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !locked {
		if err := lockFileBlocking(ctx, f); err != nil {
			_ = f.Close()
			return nil, err
		}
	}

	if err := writeLockPID(f); err != nil {
		_ = unlockFile(f)
		_ = f.Close()
		return nil, err
	}

	return &Singleton{
		file: f,
		path: lockPath,
	}, nil
}

// TryAcquireLeader attempts to acquire an exclusive advisory flock on lockPath without blocking.
// If another process currently holds the lock, it returns (nil, false, nil).
func TryAcquireLeader(ctx context.Context, lockPath string) (*Singleton, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return nil, false, fmt.Errorf("create lock parent dir: %w", err)
	}

	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, fmt.Errorf("open lock file: %w", err)
	}

	locked, err := tryLockFile(ctx, f)
	if err != nil {
		_ = f.Close()
		return nil, false, err
	}
	if !locked {
		_ = f.Close()
		return nil, false, nil
	}

	if err := writeLockPID(f); err != nil {
		_ = unlockFile(f)
		_ = f.Close()
		return nil, false, err
	}

	return &Singleton{
		file: f,
		path: lockPath,
	}, true, nil
}

func writeLockPID(f *os.File) error {
	if err := f.Truncate(0); err != nil {
		return fmt.Errorf("truncate lock file: %w", err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		return fmt.Errorf("seek lock file: %w", err)
	}
	if _, err := fmt.Fprintf(f, "%d\n", os.Getpid()); err != nil {
		return fmt.Errorf("write pid to lock file: %w", err)
	}
	_ = f.Sync()
	return nil
}

func lockFileBlocking(ctx context.Context, f *os.File) error {
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()

	for {
		locked, err := tryLockFile(ctx, f)
		if err != nil {
			return err
		}
		if locked {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// Release unlocks the advisory flock and closes the underlying lock file.
// Calling Release on a nil Singleton or an already-released Singleton is a no-op and returns nil.
func (s *Singleton) Release() error {
	if s == nil || s.file == nil {
		return nil
	}
	f := s.file
	s.file = nil

	unlockErr := unlockFile(f)
	closeErr := f.Close()
	return errors.Join(unlockErr, closeErr)
}
