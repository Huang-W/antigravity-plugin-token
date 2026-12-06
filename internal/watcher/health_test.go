package watcher

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Huang-W/antigravity-plugin-token/internal/schema"
	"github.com/Huang-W/antigravity-plugin-token/internal/store"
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

func TestTailerRetentionSkipsAndPrunesExpiredEvents(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "w.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Now().UTC()
	oldTS := now.Add(-400 * 24 * time.Hour)
	recentTS := now.Add(-2 * time.Hour)

	// Pre-populate an expired event that should be pruned on ScanAll.
	if _, err := st.InsertTokenEvents(ctx, []schema.TokenEvent{
		{ConversationID: "pre", StepIndex: 0, CreatedAt: oldTS, Model: "gemini", TotalTokens: 99},
	}); err != nil {
		t.Fatal(err)
	}

	// Write a transcript containing one expired event and one recent event.
	logDir := filepath.Join(tmp, "brain", "conv-ret", ".system_generated", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := func(step int, ts time.Time, total int64) string {
		return mustMarshalTranscriptLine(t, schema.TranscriptLine{
			StepIndex:   step,
			Source:      "MODEL",
			Type:        "PLANNER_RESPONSE",
			Status:      "DONE",
			CreatedAt:   ts.Format(time.RFC3339Nano),
			Model:       "gemini",
			InputTokens: total,
		}) + "\n"
	}
	if err := os.WriteFile(filepath.Join(logDir, "transcript.jsonl"), []byte(
		line(0, oldTS, 11)+line(1, recentTS, 22),
	), 0o600); err != nil {
		t.Fatal(err)
	}

	tailer := NewTailer(filepath.Join(tmp, "brain"), st, nil)
	tailer.SetRetention(365 * 24 * time.Hour)
	inserted, err := tailer.ScanAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if inserted != 1 {
		t.Fatalf("inserted = %d, want 1 (only recent event)", inserted)
	}

	events, err := st.QueryTokenEvents(ctx, time.Time{}, time.Time{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].ConversationID != "conv-ret" || events[0].StepIndex != 1 {
		t.Fatalf("events = %+v, want only recent event (conv-ret step 1)", events)
	}
}
