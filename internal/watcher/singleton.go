package watcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/huang-w/antigravity-token-watcher/internal/schema"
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

	fd := int(f.Fd())
	err = flockRetryEINTR(fd, syscall.LOCK_EX|syscall.LOCK_NB, ctx)
	if err != nil {
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			_ = f.Close()
			return nil, fmt.Errorf("non-blocking flock: %w", err)
		}

		if err := ctx.Err(); err != nil {
			_ = f.Close()
			return nil, err
		}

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
				_ = f.Close()
				return nil, fmt.Errorf("blocking flock: %w", ferr)
			}
		case <-ctx.Done():
			closed.Store(true)
			_ = f.Close()
			return nil, ctx.Err()
		}
	}

	if err := f.Truncate(0); err != nil {
		_ = syscall.Flock(fd, syscall.LOCK_UN)
		_ = f.Close()
		return nil, fmt.Errorf("truncate lock file: %w", err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		_ = syscall.Flock(fd, syscall.LOCK_UN)
		_ = f.Close()
		return nil, fmt.Errorf("seek lock file: %w", err)
	}
	if _, err := fmt.Fprintf(f, "%d\n", os.Getpid()); err != nil {
		_ = syscall.Flock(fd, syscall.LOCK_UN)
		_ = f.Close()
		return nil, fmt.Errorf("write pid to lock file: %w", err)
	}
	_ = f.Sync()

	return &Singleton{
		file: f,
		path: lockPath,
	}, nil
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

// Release unlocks the advisory flock and closes the underlying lock file.
// Calling Release on a nil Singleton or an already-released Singleton is a no-op and returns nil.
func (s *Singleton) Release() error {
	if s == nil || s.file == nil {
		return nil
	}
	f := s.file
	s.file = nil

	unlockErr := syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	closeErr := f.Close()
	return errors.Join(unlockErr, closeErr)
}

// ServeStatusSocket serves JSON-encoded WatcherStatus responses on GET /status over a Unix domain
// socket at sockPath using statusFn. It shuts down cleanly and removes sockPath when ctx is cancelled.
func ServeStatusSocket(ctx context.Context, sockPath string, statusFn func(context.Context) (schema.WatcherStatus, error)) error {
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o755); err != nil {
		return fmt.Errorf("create socket parent dir: %w", err)
	}
	if err := os.Remove(sockPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove stale socket: %w", err)
	}

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return fmt.Errorf("listen unix socket: %w", err)
	}
	if err := os.Chmod(sockPath, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(sockPath)
		return fmt.Errorf("chmod unix socket: %w", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		status, err := statusFn(r.Context())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(status)
	})

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 2 * time.Second,
	}

	serveErrCh := make(chan error, 1)
	go func() {
		err := srv.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		serveErrCh <- err
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		<-serveErrCh
		_ = os.Remove(sockPath)
		return nil
	case err := <-serveErrCh:
		_ = os.Remove(sockPath)
		return err
	}
}

// QueryStatusSocket queries GET http://unix/status over the Unix domain socket at sockPath
// and returns the decoded WatcherStatus response.
func QueryStatusSocket(ctx context.Context, sockPath string) (*schema.WatcherStatus, error) {
	dialer := &net.Dialer{Timeout: 1 * time.Second}
	transport := &http.Transport{
		DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(dctx, "unix", sockPath)
		},
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Timeout:   1 * time.Second,
		Transport: transport,
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/status", nil)
	if err != nil {
		return nil, fmt.Errorf("build status request: %w", err)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("query status socket: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	var status schema.WatcherStatus
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		return nil, fmt.Errorf("decode status response: %w", err)
	}
	return &status, nil
}
