package store

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Huang-W/antigravity-plugin-token/internal/schema"
)

func float64Ptr(v float64) *float64 { return &v }
func int64Ptr(v int64) *int64       { return &v }

func TestOpenMigrationAndWAL(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "nested", "watcher.db")

	st, err := Open(dbPath, false)
	if err != nil {
		t.Fatalf("Open(rw) failed: %v", err)
	}
	defer st.Close()

	// Verify WAL mode is active.
	var journalMode string
	if err := st.db.QueryRow(`PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		t.Fatalf("PRAGMA journal_mode failed: %v", err)
	}
	if journalMode != "wal" {
		t.Fatalf("journal_mode = %q, want %q", journalMode, "wal")
	}

	// Verify tables exist.
	for _, table := range []string{"token_events", "file_offsets", "watcher_meta", "command_usage"} {
		var name string
		err := st.db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name)
		if err != nil {
			t.Fatalf("expected table %q to exist: %v", table, err)
		}
	}

	// Re-opening should be idempotent.
	st2, err := Open(dbPath, false)
	if err != nil {
		t.Fatalf("second Open(rw) failed: %v", err)
	}
	_ = st2.Close()
}

func TestInsertAndQueryTokenEventsDedup(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "watcher.db")

	st, err := Open(dbPath, false)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer st.Close()

	t1 := time.Date(2026, 12, 1, 10, 0, 0, 123000000, time.UTC)
	t2 := time.Date(2026, 12, 1, 10, 5, 0, 0, time.UTC)
	t3 := time.Date(2026, 12, 1, 10, 10, 0, 0, time.UTC)

	events := []schema.TokenEvent{
		{
			ConversationID:  "conv-1",
			StepIndex:       3,
			CreatedAt:       t2,
			Model:           "Claude-Sonnet-4-5",
			InputTokens:     100,
			CacheReadTokens: 20,
			OutputTokens:    50,
			TotalTokens:     170,
		},
		{
			ConversationID:  "conv-1",
			StepIndex:       1,
			CreatedAt:       t1,
			Model:           "Gemini-2.5-Pro",
			InputTokens:     200,
			CacheReadTokens: 0,
			OutputTokens:    80,
			TotalTokens:     280,
		},
	}

	inserted, err := st.InsertTokenEvents(ctx, events)
	if err != nil {
		t.Fatalf("InsertTokenEvents failed: %v", err)
	}
	if inserted != 2 {
		t.Fatalf("inserted = %d, want 2", inserted)
	}

	// Re-insert overlapping event plus one new event; only the new one should be counted.
	inserted, err = st.InsertTokenEvents(ctx, []schema.TokenEvent{
		events[0],
		{
			ConversationID:  "conv-2",
			StepIndex:       1,
			CreatedAt:       t3,
			Model:           "claude-opus-4",
			InputTokens:     300,
			CacheReadTokens: 50,
			OutputTokens:    100,
			TotalTokens:     450,
		},
	})
	if err != nil {
		t.Fatalf("second InsertTokenEvents failed: %v", err)
	}
	if inserted != 1 {
		t.Fatalf("second inserted = %d, want 1", inserted)
	}

	// Unbounded query should return sorted by created_at ASC, step_index ASC.
	all, err := st.QueryTokenEvents(ctx, time.Time{}, time.Time{}, "")
	if err != nil {
		t.Fatalf("QueryTokenEvents(all) failed: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("len(all) = %d, want 3", len(all))
	}
	if all[0].StepIndex != 1 || all[0].ConversationID != "conv-1" || !all[0].CreatedAt.Equal(t1) {
		t.Fatalf("unexpected first event: %+v", all[0])
	}
	if all[2].ConversationID != "conv-2" {
		t.Fatalf("unexpected last event: %+v", all[2])
	}

	// Substring case-insensitive model filter.
	claudeOnly, err := st.QueryTokenEvents(ctx, time.Time{}, time.Time{}, "claude")
	if err != nil {
		t.Fatalf("QueryTokenEvents(claude) failed: %v", err)
	}
	if len(claudeOnly) != 2 {
		t.Fatalf("len(claudeOnly) = %d, want 2", len(claudeOnly))
	}

	// Glob case-insensitive model filter.
	opusGlob, err := st.QueryTokenEvents(ctx, time.Time{}, time.Time{}, "*OPUS*")
	if err != nil {
		t.Fatalf("QueryTokenEvents(glob) failed: %v", err)
	}
	if len(opusGlob) != 1 || opusGlob[0].Model != "claude-opus-4" {
		t.Fatalf("unexpected glob result: %+v", opusGlob)
	}

	// Time range filter.
	windowed, err := st.QueryTokenEvents(ctx, t2, t2, "")
	if err != nil {
		t.Fatalf("QueryTokenEvents(windowed) failed: %v", err)
	}
	if len(windowed) != 1 || windowed[0].StepIndex != 3 {
		t.Fatalf("unexpected windowed result: %+v", windowed)
	}
}

func TestFileOffsetsAndMeta(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "watcher.db")

	st, err := Open(dbPath, false)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer st.Close()

	_, _, found, err := st.GetFileOffset(ctx, "/tmp/missing.jsonl")
	if err != nil {
		t.Fatalf("GetFileOffset(missing) failed: %v", err)
	}
	if found {
		t.Fatalf("expected found=false for missing path")
	}

	if err := st.SetFileOffset(ctx, "/tmp/a.jsonl", 512, 99999); err != nil {
		t.Fatalf("SetFileOffset failed: %v", err)
	}
	if err := st.SetFileOffset(ctx, "/tmp/a.jsonl", 1024, 100001); err != nil {
		t.Fatalf("SetFileOffset(upsert) failed: %v", err)
	}

	off, inode, found, err := st.GetFileOffset(ctx, "/tmp/a.jsonl")
	if err != nil {
		t.Fatalf("GetFileOffset failed: %v", err)
	}
	if !found || off != 1024 || inode != 100001 {
		t.Fatalf("got (off=%d, inode=%d, found=%v), want (1024, 100001, true)", off, inode, found)
	}

	_, found, err = st.GetMeta(ctx, "missing_key")
	if err != nil {
		t.Fatalf("GetMeta(missing) failed: %v", err)
	}
	if found {
		t.Fatalf("expected found=false for missing meta key")
	}

	if err := st.SetMeta(ctx, "leader_pid", "1234"); err != nil {
		t.Fatalf("SetMeta failed: %v", err)
	}
	if err := st.SetMeta(ctx, "leader_pid", "5678"); err != nil {
		t.Fatalf("SetMeta(upsert) failed: %v", err)
	}
	val, found, err := st.GetMeta(ctx, "leader_pid")
	if err != nil {
		t.Fatalf("GetMeta failed: %v", err)
	}
	if !found || val != "5678" {
		t.Fatalf("got (%q, %v), want (%q, true)", val, found, "5678")
	}
}

func TestConcurrentWALReadOnlyQueriesAndStats(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "watcher.db")

	rw, err := Open(dbPath, false)
	if err != nil {
		t.Fatalf("Open(rw) failed: %v", err)
	}
	defer rw.Close()

	// Empty DB stats.
	tokCnt, filesCnt, lastTok, err := rw.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats(empty) failed: %v", err)
	}
	if tokCnt != 0 || filesCnt != 0 || lastTok != nil {
		t.Fatalf("unexpected empty stats: tok=%d files=%d lastTok=%v",
			tokCnt, filesCnt, lastTok)
	}

	ro, err := Open(dbPath, true)
	if err != nil {
		t.Fatalf("Open(ro) failed: %v", err)
	}
	defer ro.Close()

	// Verify read-only mode rejects writes.
	if err := ro.SetMeta(ctx, "should_fail", "1"); err == nil {
		t.Fatalf("expected write on read-only store to fail")
	}

	baseTime := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			_, err := rw.InsertTokenEvents(ctx, []schema.TokenEvent{{
				ConversationID: "conv-concurrent",
				StepIndex:      i,
				CreatedAt:      baseTime.Add(time.Duration(i) * time.Second),
				Model:          "claude-sonnet",
				InputTokens:    10,
				OutputTokens:   5,
				TotalTokens:    15,
			}})
			if err != nil {
				t.Errorf("concurrent insert %d failed: %v", i, err)
				return
			}
		}
	}()

	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				if _, err := ro.QueryTokenEvents(ctx, time.Time{}, time.Time{}, ""); err != nil {
					t.Errorf("concurrent read-only query failed: %v", err)
					return
				}
				if _, _, _, err := ro.Stats(ctx); err != nil {
					t.Errorf("concurrent read-only stats failed: %v", err)
					return
				}
			}
		}()
	}

	wg.Wait()

	if err := rw.SetFileOffset(ctx, "/tmp/t.jsonl", 42, 7); err != nil {
		t.Fatalf("SetFileOffset failed: %v", err)
	}

	tokCnt, filesCnt, lastTok, err = ro.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats(populated) failed: %v", err)
	}
	if tokCnt != 20 || filesCnt != 1 {
		t.Fatalf("counts = (%d, %d), want (20, 1)", tokCnt, filesCnt)
	}
	expectedLastTok := baseTime.Add(19 * time.Second)
	if lastTok == nil || !lastTok.Equal(expectedLastTok) {
		t.Fatalf("lastTok = %v, want %v", lastTok, expectedLastTok)
	}
}

func TestStoreForkEventHashDeduplication(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "watcher.db")

	st, err := Open(dbPath, false)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer st.Close()

	ts := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	sharedHash := "deadbeef0123456789abcdef0123456789abcdef0123456789abcdef01234567"

	inserted, err := st.InsertTokenEvents(ctx, []schema.TokenEvent{{
		ConversationID:  "parent-conv",
		StepIndex:       0,
		EventHash:       sharedHash,
		CreatedAt:       ts,
		Model:           "claude-sonnet",
		InputTokens:     100,
		CacheReadTokens: 25,
		OutputTokens:    50,
		TotalTokens:     175,
	}})
	if err != nil {
		t.Fatalf("first InsertTokenEvents failed: %v", err)
	}
	if inserted != 1 {
		t.Fatalf("first inserted = %d, want 1", inserted)
	}

	// Forked conversation copies the exact same step with a different conversation_id and identical event_hash.
	inserted, err = st.InsertTokenEvents(ctx, []schema.TokenEvent{{
		ConversationID:  "forked-conv",
		StepIndex:       0,
		EventHash:       sharedHash,
		CreatedAt:       ts,
		Model:           "claude-sonnet",
		InputTokens:     100,
		CacheReadTokens: 25,
		OutputTokens:    50,
		TotalTokens:     175,
	}})
	if err != nil {
		t.Fatalf("second InsertTokenEvents failed: %v", err)
	}
	if inserted != 0 {
		t.Fatalf("second inserted = %d, want 0", inserted)
	}

	got, err := st.QueryTokenEvents(ctx, time.Time{}, time.Time{}, "")
	if err != nil {
		t.Fatalf("QueryTokenEvents failed: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len(QueryTokenEvents) = %d, want 1", len(got))
	}
	if got[0].ConversationID != "parent-conv" || got[0].EventHash != sharedHash {
		t.Fatalf("unexpected persisted event: %+v", got[0])
	}
}

func TestStoreCommandUsage(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "watcher.db")

	st, err := Open(dbPath, false)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer st.Close()

	cnt, err := st.CommandUsageCount(ctx)
	if err != nil {
		t.Fatalf("CommandUsageCount(empty) failed: %v", err)
	}
	if cnt != 0 {
		t.Fatalf("CommandUsageCount(empty) = %d, want 0", cnt)
	}

	t1 := time.Date(2026, 12, 3, 14, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 3, 14, 5, 0, 0, time.UTC)

	// Insert second timestamp first to verify QueryCommandUsage orders by recorded_at ASC, id ASC.
	ev2 := schema.CommandUsageEvent{
		RecordedAt:     t2,
		ConversationID: "conv-2",
		HookEvent:      "PostInvocation",
		Command:        "/tokens",
		Args:           "--window 7d --per-model",
		ModelName:      "claude-sonnet-4-5",
		InvocationNum:  3,
		ShortCircuited: false,
		DurationMS:     42,
		Error:          "fallback warning",
	}
	ev1 := schema.CommandUsageEvent{
		RecordedAt:     t1,
		ConversationID: "conv-1",
		HookEvent:      "PreInvocation",
		Command:        "/tokens",
		Args:           "",
		ModelName:      "gemini-2.5-pro",
		InvocationNum:  1,
		ShortCircuited: true,
		DurationMS:     15,
		Error:          "",
	}

	if err := st.InsertCommandUsage(ctx, ev2); err != nil {
		t.Fatalf("InsertCommandUsage(ev2) failed: %v", err)
	}
	if err := st.InsertCommandUsage(ctx, ev1); err != nil {
		t.Fatalf("InsertCommandUsage(ev1) failed: %v", err)
	}

	cnt, err = st.CommandUsageCount(ctx)
	if err != nil {
		t.Fatalf("CommandUsageCount failed: %v", err)
	}
	if cnt != 2 {
		t.Fatalf("CommandUsageCount = %d, want 2", cnt)
	}

	got, err := st.QueryCommandUsage(ctx)
	if err != nil {
		t.Fatalf("QueryCommandUsage failed: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len(QueryCommandUsage) = %d, want 2", len(got))
	}

	if !got[0].RecordedAt.Equal(t1) || got[0].ConversationID != "conv-1" || got[0].HookEvent != "PreInvocation" ||
		got[0].Command != "/tokens" || got[0].Args != "" || got[0].ModelName != "gemini-2.5-pro" ||
		got[0].InvocationNum != 1 || !got[0].ShortCircuited || got[0].DurationMS != 15 || got[0].Error != "" {
		t.Fatalf("unexpected got[0]: %+v", got[0])
	}
	if !got[1].RecordedAt.Equal(t2) || got[1].ConversationID != "conv-2" || got[1].HookEvent != "PostInvocation" ||
		got[1].Command != "/tokens" || got[1].Args != "--window 7d --per-model" || got[1].ModelName != "claude-sonnet-4-5" ||
		got[1].InvocationNum != 3 || got[1].ShortCircuited || got[1].DurationMS != 42 || got[1].Error != "fallback warning" {
		t.Fatalf("unexpected got[1]: %+v", got[1])
	}

	// Verify CommandUsageCount returns (0, nil) gracefully when command_usage table is missing in an older read-only DB.
	legacyDBPath := filepath.Join(t.TempDir(), "legacy.db")
	legacyRW, err := Open(legacyDBPath, false)
	if err != nil {
		t.Fatalf("Open(legacyRW) failed: %v", err)
	}
	if _, err := legacyRW.db.Exec(`DROP TABLE command_usage`); err != nil {
		_ = legacyRW.Close()
		t.Fatalf("DROP TABLE command_usage failed: %v", err)
	}
	if err := legacyRW.Close(); err != nil {
		t.Fatalf("Close(legacyRW) failed: %v", err)
	}

	legacyRO, err := Open(legacyDBPath, true)
	if err != nil {
		t.Fatalf("Open(legacyRO) failed: %v", err)
	}
	defer legacyRO.Close()

	legacyCnt, err := legacyRO.CommandUsageCount(ctx)
	if err != nil {
		t.Fatalf("CommandUsageCount(legacyRO) failed: %v", err)
	}
	if legacyCnt != 0 {
		t.Fatalf("CommandUsageCount(legacyRO) = %d, want 0", legacyCnt)
	}
}

func TestQueryTokenEventsFilteredConversation(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "w.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ts := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if _, err := st.InsertTokenEvents(ctx, []schema.TokenEvent{
		{ConversationID: "8c08ab87-aaaa", StepIndex: 0, CreatedAt: ts, Model: "claude", TotalTokens: 10},
		{ConversationID: "8c08ab87-aaaa", StepIndex: 1, CreatedAt: ts.Add(time.Minute), Model: "gemini", TotalTokens: 20},
		{ConversationID: "ffff0000-bbbb", StepIndex: 0, CreatedAt: ts.Add(2 * time.Minute), Model: "claude", TotalTokens: 30},
	}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		conv, model string
		want        int
	}{
		{"8c08ab87-aaaa", "", 2},
		{"8C08", "", 2},
		{"*bbbb", "", 1},
		{"8c08", "claude", 1},
		{"nomatch", "", 0},
		{"", "", 3},
	}
	for _, tc := range cases {
		got, err := st.QueryTokenEventsFiltered(ctx, time.Time{}, time.Time{}, tc.model, tc.conv)
		if err != nil {
			t.Fatalf("%+v: %v", tc, err)
		}
		if len(got) != tc.want {
			t.Errorf("conv=%q model=%q got %d want %d", tc.conv, tc.model, len(got), tc.want)
		}
	}
}

func TestDistinctModels(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "w.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	if _, err := st.InsertTokenEvents(ctx, []schema.TokenEvent{
		{ConversationID: "c", StepIndex: 0, CreatedAt: t0, Model: "small", TotalTokens: 1},
		{ConversationID: "c", StepIndex: 1, CreatedAt: t0, Model: "big", TotalTokens: 100},
		{ConversationID: "c", StepIndex: 2, CreatedAt: t0, Model: "", TotalTokens: 500},
	}); err != nil {
		t.Fatal(err)
	}
	models, err := st.DistinctModels(ctx, 0)
	if err != nil || len(models) != 2 || models[0] != "big" {
		t.Fatalf("models=%v err=%v", models, err)
	}
	if m, _ := st.DistinctModels(ctx, 1); len(m) != 1 {
		t.Fatalf("limit: %v", m)
	}
}

func TestPruneTokenEventsBefore(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "w.db")
	st, err := Open(dbPath, false)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cutoff := time.Date(2025, 12, 6, 0, 0, 0, 0, time.UTC)
	if _, err := st.InsertTokenEvents(ctx, []schema.TokenEvent{
		{ConversationID: "c1", StepIndex: 0, CreatedAt: cutoff.Add(-24 * time.Hour), Model: "m", TotalTokens: 10},
		{ConversationID: "c1", StepIndex: 1, CreatedAt: cutoff.Add(-time.Nanosecond), Model: "m", TotalTokens: 20},
		{ConversationID: "c1", StepIndex: 2, CreatedAt: cutoff, Model: "m", TotalTokens: 30},
		{ConversationID: "c1", StepIndex: 3, CreatedAt: cutoff.Add(24 * time.Hour), Model: "m", TotalTokens: 40},
	}); err != nil {
		t.Fatal(err)
	}

	deleted, err := st.PruneTokenEventsBefore(ctx, cutoff)
	if err != nil {
		t.Fatalf("PruneTokenEventsBefore: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("deleted = %d, want 2", deleted)
	}

	remaining, err := st.QueryTokenEvents(ctx, time.Time{}, time.Time{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 2 || remaining[0].StepIndex != 2 || remaining[1].StepIndex != 3 {
		t.Fatalf("remaining = %+v, want step_index 2 and 3", remaining)
	}

	ro, err := Open(dbPath, true)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if _, err := ro.PruneTokenEventsBefore(ctx, cutoff); err == nil {
		t.Fatal("expected error calling PruneTokenEventsBefore on read-only store")
	}
}
