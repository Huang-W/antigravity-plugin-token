package main

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/huang-w/antigravity-token-watcher/internal/config"
	"github.com/huang-w/antigravity-token-watcher/internal/schema"
	"github.com/huang-w/antigravity-token-watcher/internal/store"
)

func TestParseTokensSlashCommand(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		wantCmd  string
		wantArgs []string
		wantOK   bool
	}{
		{
			name:    "bare_tokens",
			input:   "/tokens",
			wantCmd: "/tokens",
			wantOK:  true,
		},
		{
			name:     "namespaced_with_flags",
			input:    "/antigravity-token-watcher:tokens --window 7d --per-model",
			wantCmd:  "/antigravity-token-watcher:tokens",
			wantArgs: []string{"--window", "7d", "--per-model"},
			wantOK:   true,
		},
		{
			name:     "quoted_args",
			input:    `/tokens --model "gemini-4*" --agg 'avg'`,
			wantCmd:  "/tokens",
			wantArgs: []string{"--model", "gemini-4*", "--agg", "avg"},
			wantOK:   true,
		},
		{
			name:     "case_insensitive_with_surrounding_whitespace",
			input:    "  /TOKENS --format json  ",
			wantCmd:  "/tokens",
			wantArgs: []string{"--format", "json"},
			wantOK:   true,
		},
		{
			name:   "prefix_without_boundary",
			input:  "/tokensfoo",
			wantOK: false,
		},
		{
			name:   "plain_prompt",
			input:  "hello",
			wantOK: false,
		},
		{
			name:   "mid_sentence_slash_command",
			input:  "please run /tokens",
			wantOK: false,
		},
		{
			name:   "empty_string",
			input:  "",
			wantOK: false,
		},
		{
			name:   "whitespace_only",
			input:  "   \t\n ",
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd, args, ok := parseTokensSlashCommand(tc.input)
			if ok != tc.wantOK {
				t.Fatalf("parseTokensSlashCommand(%q) ok = %v, want %v", tc.input, ok, tc.wantOK)
			}
			if cmd != tc.wantCmd {
				t.Fatalf("parseTokensSlashCommand(%q) cmd = %q, want %q", tc.input, cmd, tc.wantCmd)
			}
			if !reflect.DeepEqual(args, tc.wantArgs) {
				t.Fatalf("parseTokensSlashCommand(%q) args = %#v, want %#v", tc.input, args, tc.wantArgs)
			}
		})
	}
}

func openTempHookStore(t *testing.T) (config.Config, *store.Store) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "watcher.db")
	st, err := store.Open(dbPath, false)
	if err != nil {
		t.Fatalf("open temp store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return config.Config{DBPath: dbPath}, st
}

func TestHandlePreInvocation(t *testing.T) {
	t.Run("non_matching_prompt", func(t *testing.T) {
		cfg, st := openTempHookStore(t)
		out := handlePreInvocation(cfg, schema.HookInput{
			ConversationID: "conv-1",
			LastUserInput:  "hello",
			HookEventName:  "PreInvocation",
			InvocationNum:  0,
		})
		if out.TerminationBehavior != "" || len(out.InjectSteps) != 0 {
			t.Fatalf("expected empty HookOutput for non-matching prompt, got %+v", out)
		}
		events, err := st.QueryCommandUsage(context.Background())
		if err != nil {
			t.Fatalf("query command usage: %v", err)
		}
		if len(events) != 0 {
			t.Fatalf("expected 0 command_usage rows, got %d", len(events))
		}
	})

	t.Run("nonzero_invocation_num", func(t *testing.T) {
		cfg, st := openTempHookStore(t)
		out := handlePreInvocation(cfg, schema.HookInput{
			ConversationID: "conv-1",
			LastUserInput:  "/tokens",
			HookEventName:  "PreInvocation",
			InvocationNum:  1,
		})
		if out.TerminationBehavior != "" || len(out.InjectSteps) != 0 {
			t.Fatalf("expected empty HookOutput when InvocationNum > 0, got %+v", out)
		}
		events, err := st.QueryCommandUsage(context.Background())
		if err != nil {
			t.Fatalf("query command usage: %v", err)
		}
		if len(events) != 0 {
			t.Fatalf("expected 0 command_usage rows, got %d", len(events))
		}
	})

	t.Run("matching_tokens_short_circuits_and_persists", func(t *testing.T) {
		cfg, st := openTempHookStore(t)
		ctx := context.Background()
		now := time.Now().UTC()

		if _, err := st.InsertTokenEvents(ctx, []schema.TokenEvent{
			{
				ConversationID:  "conv-seed",
				StepIndex:       0,
				CreatedAt:       now.Add(-1 * time.Hour),
				Model:           "gemini-2.5-pro",
				InputTokens:     1200,
				CacheReadTokens: 300,
				OutputTokens:    500,
				TotalTokens:     2000,
			},
		}); err != nil {
			t.Fatalf("insert seed token events: %v", err)
		}

		out := handlePreInvocation(cfg, schema.HookInput{
			ConversationID: "conv-2",
			LastUserInput:  "/tokens",
			HookEventName:  "PreInvocation",
			ModelName:      "gemini-2.5-pro",
			InvocationNum:  0,
		})

		if out.TerminationBehavior != "terminate" {
			t.Fatalf("TerminationBehavior = %q, want %q", out.TerminationBehavior, "terminate")
		}
		if len(out.InjectSteps) != 1 {
			t.Fatalf("expected 1 InjectStep, got %+v", out.InjectSteps)
		}
		msg := out.InjectSteps[0].UserMessage
		if msg == "" {
			t.Fatalf("expected non-empty InjectSteps[0].UserMessage")
		}
		if !strings.Contains(msg, "Window: 14d") {
			t.Fatalf("expected default 14d window in chart output, got:\n%s", msg)
		}
		if !strings.Contains(msg, "Tokens by Model (sum)") || !strings.Contains(msg, "Token Breakdown by Type") {
			t.Fatalf("expected token graph & stacked bar panels in UserMessage, got:\n%s", msg)
		}

		events, err := st.QueryCommandUsage(ctx)
		if err != nil {
			t.Fatalf("query command usage: %v", err)
		}
		if len(events) != 1 {
			t.Fatalf("expected 1 command_usage row, got %d", len(events))
		}
		ev := events[0]
		if !ev.ShortCircuited {
			t.Fatalf("ShortCircuited = false, want true")
		}
		if ev.HookEvent != "PreInvocation" {
			t.Fatalf("HookEvent = %q, want %q", ev.HookEvent, "PreInvocation")
		}
		if ev.Command != "/tokens" {
			t.Fatalf("Command = %q, want %q", ev.Command, "/tokens")
		}
		if ev.ConversationID != "conv-2" {
			t.Fatalf("ConversationID = %q, want %q", ev.ConversationID, "conv-2")
		}
		if ev.ModelName != "gemini-2.5-pro" {
			t.Fatalf("ModelName = %q, want %q", ev.ModelName, "gemini-2.5-pro")
		}
		if ev.Error != "" {
			t.Fatalf("Error = %q, want empty string", ev.Error)
		}
	})
}

func TestHandlePostInvocation(t *testing.T) {
	t.Run("matching_prompt_persists", func(t *testing.T) {
		cfg, st := openTempHookStore(t)
		out := handlePostInvocation(cfg, schema.HookInput{
			ConversationID: "conv-3",
			LastUserInput:  "/antigravity-token-watcher:tokens --window 7d",
			HookEventName:  "PostInvocation",
			ModelName:      "gemini-2.5-pro",
			InvocationNum:  0,
		})
		if out.TerminationBehavior != "" || len(out.InjectSteps) != 0 {
			t.Fatalf("expected empty HookOutput, got %+v", out)
		}

		events, err := st.QueryCommandUsage(context.Background())
		if err != nil {
			t.Fatalf("query command usage: %v", err)
		}
		if len(events) != 1 {
			t.Fatalf("expected 1 command_usage row, got %d", len(events))
		}
		ev := events[0]
		if ev.ShortCircuited {
			t.Fatalf("ShortCircuited = true, want false")
		}
		if ev.HookEvent != "PostInvocation" {
			t.Fatalf("HookEvent = %q, want %q", ev.HookEvent, "PostInvocation")
		}
		if ev.Command != "/antigravity-token-watcher:tokens" {
			t.Fatalf("Command = %q, want %q", ev.Command, "/antigravity-token-watcher:tokens")
		}
		if ev.Args != "--window 7d" {
			t.Fatalf("Args = %q, want %q", ev.Args, "--window 7d")
		}
		if ev.ConversationID != "conv-3" {
			t.Fatalf("ConversationID = %q, want %q", ev.ConversationID, "conv-3")
		}
		if ev.ModelName != "gemini-2.5-pro" {
			t.Fatalf("ModelName = %q, want %q", ev.ModelName, "gemini-2.5-pro")
		}
	})

	t.Run("non_matching_prompt_persists_zero", func(t *testing.T) {
		cfg, st := openTempHookStore(t)
		out := handlePostInvocation(cfg, schema.HookInput{
			ConversationID: "conv-4",
			LastUserInput:  "hello world",
			HookEventName:  "PostInvocation",
		})
		if out.TerminationBehavior != "" || len(out.InjectSteps) != 0 {
			t.Fatalf("expected empty HookOutput, got %+v", out)
		}

		events, err := st.QueryCommandUsage(context.Background())
		if err != nil {
			t.Fatalf("query command usage: %v", err)
		}
		if len(events) != 0 {
			t.Fatalf("expected 0 command_usage rows, got %d", len(events))
		}
	})
}
