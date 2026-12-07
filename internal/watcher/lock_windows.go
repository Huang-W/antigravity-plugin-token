//go:build windows

package watcher

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

var (
	modKernel32      = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx   = modKernel32.NewProc("LockFileEx")
	procUnlockFileEx = modKernel32.NewProc("UnlockFileEx")
)

const (
	lockfileFailImmediately = 0x00000001
	lockfileExclusiveLock   = 0x00000002
	errLockViolation        = syscall.Errno(33) // ERROR_LOCK_VIOLATION
	// Lock a 1-byte sentinel far beyond EOF so Windows mandatory byte-range
	// locks do not block os.ReadFile/ReadLockPID from reading the PID at offset 0.
	lockOffsetHigh = 0x7FFFFFFF
)

func tryLockFile(ctx context.Context, f *os.File) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	ol := syscall.Overlapped{OffsetHigh: lockOffsetHigh}
	r1, _, err := procLockFileEx.Call(
		f.Fd(),
		uintptr(lockfileExclusiveLock|lockfileFailImmediately),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&ol)),
	)
	if r1 != 0 {
		return true, nil
	}
	if errors.Is(err, errLockViolation) {
		return false, nil
	}
	return false, fmt.Errorf("non-blocking LockFileEx: %w", err)
}

func lockFileBlocking(ctx context.Context, f *os.File) error {
	ticker := time.NewTicker(50 * time.Millisecond)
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

func unlockFile(f *os.File) error {
	ol := syscall.Overlapped{OffsetHigh: lockOffsetHigh}
	r1, _, err := procUnlockFileEx.Call(
		f.Fd(),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&ol)),
	)
	if r1 == 0 {
		return err
	}
	return nil
}

// ProbeLeaderActive reports whether another process currently holds the singleton lock at lockPath.
func ProbeLeaderActive(lockPath string) bool {
	f, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer f.Close()

	locked, err := tryLockFile(context.Background(), f)
	if err != nil {
		return true
	}
	if locked {
		_ = unlockFile(f)
		return false
	}
	return true
}

func fileInode(os.FileInfo) uint64 {
	return 0
}
