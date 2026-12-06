//go:build unix

package watcher

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"syscall"
)

func tryLockFile(ctx context.Context, f *os.File) (bool, error) {
	err := flockRetryEINTR(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB, ctx)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
		return false, nil
	}
	return false, fmt.Errorf("non-blocking flock: %w", err)
}

func lockFileBlocking(ctx context.Context, f *os.File) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fd := int(f.Fd())
	var closed atomic.Bool
	errCh := make(chan error, 1)
	go func() {
		for {
			if closed.Load() || ctx.Err() != nil {
				errCh <- ctx.Err()
				return
			}
			ferr := syscall.Flock(fd, syscall.LOCK_EX)
			if errors.Is(ferr, syscall.EINTR) {
				continue
			}
			errCh <- ferr
			return
		}
	}()

	select {
	case ferr := <-errCh:
		if ferr != nil {
			return fmt.Errorf("blocking flock: %w", ferr)
		}
		return nil
	case <-ctx.Done():
		closed.Store(true)
		_ = f.Close()
		return ctx.Err()
	}
}

func unlockFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}

func flockRetryEINTR(fd int, how int, ctx context.Context) error {
	for {
		err := syscall.Flock(fd, how)
		if errors.Is(err, syscall.EINTR) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}
		return err
	}
}

// ProbeLeaderActive reports whether another process currently holds the singleton lock at lockPath.
func ProbeLeaderActive(lockPath string) bool {
	f, err := os.OpenFile(lockPath, os.O_RDONLY, 0)
	if err != nil {
		return false
	}
	defer f.Close()

	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil {
		return errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN)
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false
}

func fileInode(info os.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Ino)
	}
	return 0
}
