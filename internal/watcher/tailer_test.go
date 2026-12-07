package watcher

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Huang-W/antigravity-plugin-token/internal/schema"
	"github.com/Huang-W/antigravity-plugin-token/internal/store"
)

func mustMarshalTranscriptLine(t *testing.T, line schema.TranscriptLine) string {
	t.Helper()
	b, err := json.Marshal(line)
	if err != nil {
		t.Fatalf("json.Marshal(TranscriptLine) failed: %v", err)
	}
	return string(b)
}

func TestConversationIDFromPath(t *testing.T) {
	cases := []struct {
		path   string
		wantID string
		wantOK bool
	}{
		{
			path:   "/home/user/.gemini/antigravity-cli/brain/3203f7fb-8889-4331-af10-d1e8dc5caf1e/.system_generated/logs/transcript.jsonl",
			wantID: "3203f7fb-8889-4331-af10-d1e8dc5caf1e",
			wantOK: true,
		},
		{
			path:   "/tmp/brain/conv-42/.system_generated/logs/transcript.jsonl",
			wantID: "conv-42",
			wantOK: true,
		},
		{
			path:   "/home/user/.gemini/antigravity-cli/brain/.system_generated/logs/transcript.jsonl",
			wantID: "",
			wantOK: false,
		},
		{
			path:   "/tmp/brain/conv-42/logs/transcript.jsonl",
			wantID: "",
			wantOK: false,
		},
		{
			path:   "/tmp/brain/conv-42/.system_generated/logs/other.jsonl",
			wantID: "",
			wantOK: false,
		},
	}

	for _, tc := range cases {
		gotID, gotOK := ConversationIDFromPath(tc.path)
		if gotOK != tc.wantOK || gotID != tc.wantID {
			t.Errorf("ConversationIDFromPath(%q) = (%q, %v), want (%q, %v)",
				tc.path, gotID, gotOK, tc.wantID, tc.wantOK)
		}
	}
}

func TestParseTranscriptLine(t *testing.T) {
	validLine := []byte(mustMarshalTranscriptLine(t, schema.TranscriptLine{
		StepIndex:       4,
		Source:          "MODEL",
		Type:            "PLANNER_RESPONSE",
		Status:          "DONE",
		CreatedAt:       "2026-12-03T07:27:09.5Z",
		Model:           "Claude-Sonnet-4-5",
		InputTokens:     1200,
		CacheReadTokens: 300,
		OutputTokens:    150,
	}))
	ev, ok, err := ParseTranscriptLine("conv-1", validLine)
	if err != nil {
		t.Fatalf("ParseTranscriptLine(valid) failed: %v", err)
	}
	if !ok || ev == nil {
		t.Fatalf("expected ok=true and non-nil event")
	}
	if ev.ConversationID != "conv-1" || ev.StepIndex != 4 || ev.Model != "Claude-Sonnet-4-5" {
		t.Fatalf("unexpected event identity: %+v", ev)
	}
	if ev.TotalTokens != 1650 {
		t.Fatalf("TotalTokens = %d, want 1650", ev.TotalTokens)
	}
	wantTime := time.Date(2026, 12, 3, 7, 27, 9, 500000000, time.UTC)
	if !ev.CreatedAt.Equal(wantTime) {
		t.Fatalf("CreatedAt = %v, want %v", ev.CreatedAt, wantTime)
	}

	ignored := [][]byte{
		[]byte(`   `),
		[]byte(mustMarshalTranscriptLine(t, schema.TranscriptLine{
			StepIndex: 1,
			Source:    "USER",
			Type:      "SYSTEM_MESSAGE",
			Status:    "DONE",
			CreatedAt: "2026-12-03T07:27:09Z",
		})),
		[]byte(mustMarshalTranscriptLine(t, schema.TranscriptLine{
			StepIndex: 2,
			Source:    "MODEL",
			Type:      "GENERIC",
			Status:    "DONE",
			CreatedAt: "2026-12-03T07:27:09Z",
			Model:     "claude",
		})),
		[]byte(mustMarshalTranscriptLine(t, schema.TranscriptLine{
			StepIndex: 3,
			Source:    "MODEL",
			Type:      "PLANNER_RESPONSE",
			Status:    "RUNNING",
			CreatedAt: "2026-12-03T07:27:09Z",
			Model:     "claude",
		})),
	}
	for i, line := range ignored {
		ev, ok, err := ParseTranscriptLine("conv-1", line)
		if err != nil {
			t.Fatalf("ignored case %d returned unexpected error: %v", i, err)
		}
		if ok || ev != nil {
			t.Fatalf("ignored case %d expected (nil, false), got (%+v, %v)", i, ev, ok)
		}
	}

	if _, _, err := ParseTranscriptLine("conv-1", []byte(`{invalid`)); err == nil {
		t.Fatalf("expected error for invalid JSON")
	}
}

func TestTailerIncrementalPartialRestartAndTruncation(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "watcher.db")
	brainDir := filepath.Join(tmp, "brain")

	st, err := store.Open(dbPath, false)
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	tailer := NewTailer(brainDir, st, nil)

	// Missing brainDir should be handled gracefully.
	n, err := tailer.ScanAll(ctx)
	if err != nil || n != 0 {
		t.Fatalf("ScanAll(missing) = (%d, %v), want (0, nil)", n, err)
	}

	transcriptPath := filepath.Join(brainDir, "conv-a", ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(transcriptPath), 0o755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}

	line1 := mustMarshalTranscriptLine(t, schema.TranscriptLine{
		StepIndex:       1,
		Source:          "MODEL",
		Type:            "PLANNER_RESPONSE",
		Status:          "DONE",
		CreatedAt:       "2026-12-03T01:00:00Z",
		Model:           "claude",
		InputTokens:     10,
		CacheReadTokens: 5,
		OutputTokens:    2,
	}) + "\n"
	ignoredLine := mustMarshalTranscriptLine(t, schema.TranscriptLine{
		StepIndex: 2,
		Source:    "SYSTEM",
		Type:      "SYSTEM_MESSAGE",
		Status:    "DONE",
		CreatedAt: "2026-12-03T01:01:00Z",
	}) + "\n"
	partialLine := mustMarshalTranscriptLine(t, schema.TranscriptLine{
		StepIndex:       3,
		Source:          "MODEL",
		Type:            "PLANNER_RESPONSE",
		Status:          "DONE",
		CreatedAt:       "2026-12-03T01:02:00Z",
		Model:           "claude",
		InputTokens:     20,
		CacheReadTokens: 0,
		OutputTokens:    4,
	}) // no trailing \n

	if err := os.WriteFile(transcriptPath, []byte(line1+ignoredLine+partialLine), 0o644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	n, err = tailer.ScanAll(ctx)
	if err != nil {
		t.Fatalf("ScanAll failed: %v", err)
	}
	if n != 1 {
		t.Fatalf("ScanAll inserted = %d, want 1", n)
	}

	// Offset must stop right before the partial line.
	off, _, found, err := st.GetFileOffset(ctx, transcriptPath)
	if err != nil || !found {
		t.Fatalf("GetFileOffset failed: found=%v err=%v", found, err)
	}
	wantOff := int64(len(line1) + len(ignoredLine))
	if off != wantOff {
		t.Fatalf("saved offset = %d, want %d", off, wantOff)
	}

	// Complete the partial line by appending '\n', then simulate process restart with new Tailer.
	f, err := os.OpenFile(transcriptPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("OpenFile append failed: %v", err)
	}
	if _, err := f.WriteString("\n"); err != nil {
		_ = f.Close()
		t.Fatalf("WriteString newline failed: %v", err)
	}
	_ = f.Close()

	restartedTailer := NewTailer(brainDir, st, nil)
	n, err = restartedTailer.ScanAll(ctx)
	if err != nil {
		t.Fatalf("restarted ScanAll failed: %v", err)
	}
	if n != 1 {
		t.Fatalf("restarted ScanAll inserted = %d, want 1", n)
	}

	events, err := st.QueryTokenEvents(ctx, time.Time{}, time.Time{}, "")
	if err != nil {
		t.Fatalf("QueryTokenEvents failed: %v", err)
	}
	if len(events) != 2 || events[0].StepIndex != 1 || events[1].StepIndex != 3 {
		t.Fatalf("unexpected events after partial completion: %+v", events)
	}

	// Simulate file truncation (smaller size than saved offset) with a new step_index.
	truncatedContent := mustMarshalTranscriptLine(t, schema.TranscriptLine{
		StepIndex:       10,
		Source:          "MODEL",
		Type:            "PLANNER_RESPONSE",
		Status:          "DONE",
		CreatedAt:       "2026-12-03T01:05:00Z",
		Model:           "gemini",
		InputTokens:     50,
		CacheReadTokens: 0,
		OutputTokens:    10,
	}) + "\n"
	if err := os.WriteFile(transcriptPath, []byte(truncatedContent), 0o644); err != nil {
		t.Fatalf("WriteFile(truncate) failed: %v", err)
	}

	n, err = restartedTailer.ScanAll(ctx)
	if err != nil {
		t.Fatalf("ScanAll(after truncation) failed: %v", err)
	}
	if n != 1 {
		t.Fatalf("ScanAll(after truncation) inserted = %d, want 1", n)
	}

	events, err = st.QueryTokenEvents(ctx, time.Time{}, time.Time{}, "")
	if err != nil {
		t.Fatalf("QueryTokenEvents failed: %v", err)
	}
	if len(events) != 3 || events[2].StepIndex != 10 {
		t.Fatalf("unexpected events after truncation: %+v", events)
	}
}

func TestTailerRunLiveFsnotifyPickup(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "watcher.db")
	brainDir := filepath.Join(tmp, "brain")
	if err := os.MkdirAll(brainDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(brainDir) failed: %v", err)
	}

	st, err := store.Open(dbPath, false)
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	tailer := NewTailer(brainDir, st, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	runErrCh := make(chan error, 1)
	go func() {
		// Use a long rescan interval so pickup must happen via fsnotify.
		runErrCh <- tailer.Run(ctx, 1*time.Hour)
	}()

	// Give fsnotify a moment to attach watches to brainDir.
	time.Sleep(100 * time.Millisecond)

	// Dynamically create a brand-new conversation directory and write transcript.jsonl.
	newTranscript := filepath.Join(brainDir, "conv-live", ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(newTranscript), 0o755); err != nil {
		t.Fatalf("MkdirAll(conv-live) failed: %v", err)
	}
	line := mustMarshalTranscriptLine(t, schema.TranscriptLine{
		StepIndex:       1,
		Source:          "MODEL",
		Type:            "PLANNER_RESPONSE",
		Status:          "DONE",
		CreatedAt:       "2026-12-03T02:00:00Z",
		Model:           "claude-sonnet",
		InputTokens:     100,
		CacheReadTokens: 50,
		OutputTokens:    25,
	}) + "\n"
	if err := os.WriteFile(newTranscript, []byte(line), 0o644); err != nil {
		t.Fatalf("WriteFile(live) failed: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		events, err := st.QueryTokenEvents(context.Background(), time.Time{}, time.Time{}, "")
		if err == nil && len(events) == 1 && events[0].ConversationID == "conv-live" && events[0].TotalTokens == 175 {
			cancel()
			select {
			case err := <-runErrCh:
				if err != nil {
					t.Fatalf("Tailer.Run returned error: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("Tailer.Run did not exit on cancel")
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}

	t.Fatal("timed out waiting for live fsnotify pickup of new conversation transcript")
}

func TestTailerForkDeduplication(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "watcher.db")
	brainDir := filepath.Join(tmp, "brain")

	st, err := store.Open(dbPath, false)
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	parentTranscript := filepath.Join(brainDir, "parent-conv", ".system_generated", "logs", "transcript.jsonl")
	forkedTranscript := filepath.Join(brainDir, "forked-conv", ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(parentTranscript), 0o755); err != nil {
		t.Fatalf("MkdirAll(parent) failed: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(forkedTranscript), 0o755); err != nil {
		t.Fatalf("MkdirAll(forked) failed: %v", err)
	}

	parentLine1 := mustMarshalTranscriptLine(t, schema.TranscriptLine{
		StepIndex:       0,
		Source:          "MODEL",
		Type:            "PLANNER_RESPONSE",
		Status:          "DONE",
		CreatedAt:       "2026-12-03T10:00:00Z",
		Model:           "claude-sonnet",
		InputTokens:     100,
		CacheReadTokens: 20,
		OutputTokens:    30,
	}) + "\n"
	parentLine2 := mustMarshalTranscriptLine(t, schema.TranscriptLine{
		StepIndex:       1,
		Source:          "MODEL",
		Type:            "PLANNER_RESPONSE",
		Status:          "DONE",
		CreatedAt:       "2026-12-03T10:01:00Z",
		Model:           "claude-sonnet",
		InputTokens:     200,
		CacheReadTokens: 40,
		OutputTokens:    60,
	}) + "\n"
	postForkLine := mustMarshalTranscriptLine(t, schema.TranscriptLine{
		StepIndex:       2,
		Source:          "MODEL",
		Type:            "PLANNER_RESPONSE",
		Status:          "DONE",
		CreatedAt:       "2026-12-03T10:02:00Z",
		Model:           "claude-sonnet",
		InputTokens:     300,
		CacheReadTokens: 50,
		OutputTokens:    75,
	}) + "\n"

	if err := os.WriteFile(parentTranscript, []byte(parentLine1+parentLine2), 0o644); err != nil {
		t.Fatalf("WriteFile(parent) failed: %v", err)
	}
	if err := os.WriteFile(forkedTranscript, []byte(parentLine1+parentLine2+postForkLine), 0o644); err != nil {
		t.Fatalf("WriteFile(forked) failed: %v", err)
	}

	tailer := NewTailer(brainDir, st, nil)
	inserted, err := tailer.ScanAll(ctx)
	if err != nil {
		t.Fatalf("ScanAll failed: %v", err)
	}
	if inserted != 3 {
		t.Fatalf("ScanAll inserted = %d, want 3", inserted)
	}

	events, err := st.QueryTokenEvents(ctx, time.Time{}, time.Time{}, "")
	if err != nil {
		t.Fatalf("QueryTokenEvents failed: %v", err)
	}
	if len(events) != 3 {
		t.Fatalf("len(events) = %d, want 3", len(events))
	}

	var totalTokens int64
	for _, ev := range events {
		totalTokens += ev.TotalTokens
	}
	// parentLine1 (150) + parentLine2 (300) + postForkLine (425) = 875.
	wantTotalTokens := int64((100 + 20 + 30) + (200 + 40 + 60) + (300 + 50 + 75))
	if totalTokens != wantTotalTokens {
		t.Fatalf("totalTokens = %d, want %d", totalTokens, wantTotalTokens)
	}
}

func TestTailerReload(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "watcher.db")
	brain1 := filepath.Join(tmp, "brain1")
	brain2 := filepath.Join(tmp, "brain2")
	if err := os.MkdirAll(brain1, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(brain2, 0o755); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(dbPath, false)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	tailer := NewTailer(brain1, st, nil)
	runErrCh := make(chan error, 1)
	go func() {
		runErrCh <- tailer.Run(ctx, 1*time.Hour)
	}()

	// Write a transcript in brain2 and reload the tailer to point at brain2 with a short rescan interval.
	transcript2 := filepath.Join(brain2, "conv-reloaded", ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript2), 0o755); err != nil {
		t.Fatal(err)
	}
	line := mustMarshalTranscriptLine(t, schema.TranscriptLine{
		StepIndex:   0,
		Source:      "MODEL",
		Type:        "PLANNER_RESPONSE",
		Status:      "DONE",
		CreatedAt:   time.Now().UTC().Format(time.RFC3339Nano),
		Model:       "claude-sonnet",
		InputTokens: 42,
	}) + "\n"
	if err := os.WriteFile(transcript2, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}

	tailer.Reload(brain2, 24*time.Hour, 50*time.Millisecond)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		events, err := st.QueryTokenEvents(context.Background(), time.Time{}, time.Time{}, "")
		if err == nil && len(events) == 1 && events[0].ConversationID == "conv-reloaded" {
			cancel()
			if err := <-runErrCh; err != nil {
				t.Fatalf("Tailer.Run error: %v", err)
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("timed out waiting for Tailer.Reload to pick up transcript in new brainDir")
}
