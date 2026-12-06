package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/huang-w/antigravity-token-watcher/internal/schema"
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
