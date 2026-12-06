package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Huang-W/antigravity-plugin-token/internal/schema"
)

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
