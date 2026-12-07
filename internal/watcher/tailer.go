package watcher

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Huang-W/antigravity-plugin-token/internal/schema"
	"github.com/Huang-W/antigravity-plugin-token/internal/store"
	"github.com/fsnotify/fsnotify"
)

// NewTailer constructs a Tailer that watches brainDir and persists parsed token events to st.
// If logger is nil, log output is discarded.
func NewTailer(brainDir string, st *store.Store, logger *slog.Logger) *Tailer {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Tailer{
		brainDir: filepath.Clean(brainDir),
		store:    st,
		logger:   logger,
		reloadCh: make(chan time.Duration, 1),
	}
}

// Reload updates runtime-configurable tailer settings and notifies Run to
// reset its rescan ticker and rescan immediately.
func (t *Tailer) Reload(brainDir string, retention, rescanInterval time.Duration) {
	t.mu.Lock()
	if strings.TrimSpace(brainDir) != "" {
		t.brainDir = filepath.Clean(brainDir)
	}
	if retention < 0 {
		retention = 0
	}
	t.retention = retention
	t.mu.Unlock()

	if rescanInterval <= 0 {
		rescanInterval = defaultRescanInterval
	}
	if t.reloadCh != nil {
		select {
		case <-t.reloadCh:
		default:
		}
		t.reloadCh <- rescanInterval
	}
}

func (t *Tailer) getBrainDir() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.brainDir
}

// SetRetention configures the maximum age of token events retained by timestamp.
// A non-positive duration disables timestamp-based pruning.
func (t *Tailer) SetRetention(d time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if d < 0 {
		d = 0
	}
	t.retention = d
}

// ConversationIDFromPath extracts the conversation ID from a transcript path matching
// .../brain/<conversation_id>/.system_generated/logs/transcript.jsonl
// (or <dir>/<conversation_id>/.system_generated/logs/transcript.jsonl), returning ("", false) if unmatched.
func ConversationIDFromPath(path string) (string, bool) {
	cleaned := filepath.ToSlash(filepath.Clean(path))
	parts := strings.Split(cleaned, "/")
	if len(parts) < 4 {
		return "", false
	}
	n := len(parts)
	if parts[n-3] != ".system_generated" || parts[n-2] != "logs" || parts[n-1] != "transcript.jsonl" {
		return "", false
	}
	convID := parts[n-4]
	if convID == "" || convID == "." || convID == ".." || convID == "brain" {
		return "", false
	}
	return convID, true
}

func (t *Tailer) conversationIDForPath(path string) (string, bool) {
	return conversationIDForPathInRoot(t.getBrainDir(), path)
}

func conversationIDForPathInRoot(brainDir, path string) (string, bool) {
	rel, err := filepath.Rel(brainDir, filepath.Clean(path))
	if err != nil {
		return "", false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) != 4 {
		return "", false
	}
	convID := parts[0]
	if convID == "" || convID == "." || convID == ".." {
		return "", false
	}
	if parts[1] != ".system_generated" || parts[2] != "logs" || parts[3] != "transcript.jsonl" {
		return "", false
	}
	return convID, true
}

// ParseTranscriptLine parses a single JSONL line from a transcript file for conversationID.
// Only lines with Source == "MODEL", Type == "PLANNER_RESPONSE", and Status == "DONE" yield
// a TokenEvent and ok=true; blank or non-matching lines return (nil, false, nil).
// It also computes EventHash as the SHA-256 hex digest of the trimmed raw JSONL line
// for fork deduplication.
func ParseTranscriptLine(conversationID string, line []byte) (*schema.TokenEvent, bool, error) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return nil, false, nil
	}

	var tl schema.TranscriptLine
	if err := json.Unmarshal(trimmed, &tl); err != nil {
		return nil, false, fmt.Errorf("unmarshal transcript line: %w", err)
	}

	if tl.Source != "MODEL" || tl.Type != "PLANNER_RESPONSE" || tl.Status != "DONE" {
		return nil, false, nil
	}

	createdAt, err := time.Parse(time.RFC3339Nano, tl.CreatedAt)
	if err != nil {
		return nil, false, fmt.Errorf("parse created_at %q: %w", tl.CreatedAt, err)
	}

	sum := sha256.Sum256(trimmed)
	total := tl.InputTokens + tl.CacheReadTokens + tl.OutputTokens
	return &schema.TokenEvent{
		ConversationID:  conversationID,
		StepIndex:       tl.StepIndex,
		EventHash:       hex.EncodeToString(sum[:]),
		CreatedAt:       createdAt.UTC(),
		Model:           tl.Model,
		InputTokens:     tl.InputTokens,
		CacheReadTokens: tl.CacheReadTokens,
		OutputTokens:    tl.OutputTokens,
		TotalTokens:     total,
	}, true, nil
}

// ScanAll walks brainDir and incrementally tails every discovered transcript.jsonl file,
// returning the total number of newly inserted token events. If brainDir does not exist, it returns (0, nil).
func (t *Tailer) scanAll(ctx context.Context) (int64, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.scanDirLocked(ctx, t.brainDir)
}

func (t *Tailer) scanDirLocked(ctx context.Context, root string) (int64, error) {
	if _, err := os.Stat(root); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("stat %s: %w", root, err)
	}

	brainDir := t.brainDir
	var totalInserted int64
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			if errors.Is(walkErr, fs.ErrNotExist) {
				return nil
			}
			t.logger.Warn("walk error while scanning transcripts", "path", path, "err", walkErr)
			return nil
		}
		if d.IsDir() {
			return nil
		}
		convID, ok := conversationIDForPathInRoot(brainDir, path)
		if !ok {
			return nil
		}
		inserted, err := t.tailFileLocked(ctx, path, convID)
		if err != nil {
			t.logger.Warn("failed to tail transcript", "path", path, "conversation_id", convID, "err", err)
			return nil
		}
		totalInserted += inserted
		return nil
	})
	if err != nil {
		return totalInserted, err
	}
	return totalInserted, nil
}

func (t *Tailer) tailFile(ctx context.Context, path, conversationID string) (int64, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.tailFileLocked(ctx, path, conversationID)
}

func (t *Tailer) tailFileLocked(ctx context.Context, path, conversationID string) (int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("stat transcript: %w", err)
	}

	inode := fileInode(info)

	savedOffset, savedInode, found, err := t.store.GetFileOffset(ctx, path)
	if err != nil {
		return 0, fmt.Errorf("get file offset: %w", err)
	}

	offset := savedOffset
	if !found || savedInode != inode || info.Size() < savedOffset {
		offset = 0
	}

	if info.Size() == offset {
		if found && savedInode != inode {
			if err := t.store.SetFileOffset(ctx, path, offset, inode); err != nil {
				return 0, err
			}
		}
		return 0, nil
	}

	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("open transcript: %w", err)
	}
	defer f.Close()

	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return 0, fmt.Errorf("seek transcript: %w", err)
	}

	reader := bufio.NewReader(f)
	newOffset := offset
	var events []schema.TokenEvent
	var cutoff time.Time
	if t.retention > 0 {
		cutoff = time.Now().UTC().Add(-t.retention)
	}

	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			newOffset += int64(len(line))
			ev, ok, parseErr := ParseTranscriptLine(conversationID, line)
			if parseErr != nil {
				t.logger.Warn("skipping malformed transcript line",
					"path", path,
					"conversation_id", conversationID,
					"err", parseErr,
				)
			} else if ok {
				if cutoff.IsZero() || !ev.CreatedAt.Before(cutoff) {
					events = append(events, *ev)
				}
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				return 0, fmt.Errorf("read transcript: %w", readErr)
			}
			continue
		}

		// Trailing partial line without '\n': do not advance newOffset past it.
		if readErr == io.EOF || len(line) == 0 {
			break
		}
		return 0, fmt.Errorf("read transcript: %w", readErr)
	}

	var inserted int64
	if len(events) > 0 {
		inserted, err = t.store.InsertTokenEvents(ctx, events)
		if err != nil {
			return 0, fmt.Errorf("insert token events: %w", err)
		}
	}

	if !found || newOffset != savedOffset || savedInode != inode {
		if err := t.store.SetFileOffset(ctx, path, newOffset, inode); err != nil {
			return inserted, fmt.Errorf("set file offset: %w", err)
		}
	}

	return inserted, nil
}

// Run performs an initial ScanAll, watches brainDir recursively via fsnotify, and runs
// periodic safety rescans every rescanInterval (defaulting to 1m if <= 0) until ctx is cancelled.
func (t *Tailer) Run(ctx context.Context, rescanInterval time.Duration) error {
	if rescanInterval <= 0 {
		rescanInterval = defaultRescanInterval
	}

	if _, err := t.ScanAll(ctx); err != nil && ctx.Err() == nil {
		t.logger.Warn("initial transcript scan failed", "err", err)
	}
	if err := ctx.Err(); err != nil {
		return nil
	}

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("create fsnotify watcher: %w", err)
	}
	defer watcher.Close()

	addWatches := func(root string) {
		if _, err := os.Stat(root); err != nil {
			return
		}
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || !d.IsDir() {
				return nil
			}
			if err := watcher.Add(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.logger.Debug("fsnotify add dir failed", "dir", path, "err", err)
			}
			return nil
		})
	}

	ensureParentWatch := func(root string) {
		addWatches(root)
		if _, err := os.Stat(root); errors.Is(err, fs.ErrNotExist) {
			// Watch parent dir if it exists so creation of brainDir itself is observed immediately.
			parent := filepath.Dir(root)
			if _, pErr := os.Stat(parent); pErr == nil {
				_ = watcher.Add(parent)
			}
		}
	}

	ensureParentWatch(t.getBrainDir())

	ticker := time.NewTicker(rescanInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case newInterval := <-t.reloadCh:
			if newInterval <= 0 {
				newInterval = defaultRescanInterval
			}
			ticker.Reset(newInterval)
			ensureParentWatch(t.getBrainDir())
			if _, err := t.ScanAll(ctx); err != nil && ctx.Err() == nil {
				t.logger.Warn("transcript rescan after reload failed", "err", err)
			}
		case event, ok := <-watcher.Events:
			if !ok {
				return nil
			}
			curBrainDir := t.getBrainDir()
			if event.Has(fsnotify.Create) {
				cleanedName := filepath.Clean(event.Name)
				if cleanedName == curBrainDir || strings.HasPrefix(cleanedName, curBrainDir+string(filepath.Separator)) {
					if info, err := os.Stat(cleanedName); err == nil && info.IsDir() {
						addWatches(cleanedName)
						t.mu.Lock()
						_, _ = t.scanDirLocked(ctx, cleanedName)
						t.mu.Unlock()
						continue
					}
				}
			}
			if event.Has(fsnotify.Write) || event.Has(fsnotify.Create) {
				if convID, ok := conversationIDForPathInRoot(curBrainDir, event.Name); ok {
					if _, err := t.tailFile(ctx, event.Name, convID); err != nil && ctx.Err() == nil {
						t.logger.Warn("failed to tail modified transcript", "path", event.Name, "err", err)
					}
				}
			}
		case wErr, ok := <-watcher.Errors:
			if !ok {
				return nil
			}
			t.logger.Warn("fsnotify watcher error", "err", wErr)
		case <-ticker.C:
			ensureParentWatch(t.getBrainDir())
			if _, err := t.ScanAll(ctx); err != nil && ctx.Err() == nil {
				t.logger.Warn("periodic transcript rescan failed", "err", err)
			}
		}
	}
}
