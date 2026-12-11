package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Huang-W/antigravity-plugin-token/internal/config"
	"github.com/Huang-W/antigravity-plugin-token/internal/schema"
	"github.com/Huang-W/antigravity-plugin-token/internal/store"
	"github.com/Huang-W/antigravity-plugin-token/internal/watcher"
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
			input:    "/agy-token:tokens --window 7d --per-model",
			wantCmd:  "/agy-token:tokens",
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
		{
			name:    "plan_mode_bare_tokens",
			input:   "/plan /tokens",
			wantCmd: "/tokens",
			wantOK:  true,
		},
		{
			name:     "plan_mode_namespaced_with_flags",
			input:    "/plan /agy-token:tokens 72h --format table",
			wantCmd:  "/agy-token:tokens",
			wantArgs: []string{"72h", "--format", "table"},
			wantOK:   true,
		},
		{
			name:     "plan_mode_uppercase_extra_spaces",
			input:    "  /PLAN   /TOKENS --format json  ",
			wantCmd:  "/tokens",
			wantArgs: []string{"--format", "json"},
			wantOK:   true,
		},
		{
			name:   "plan_mode_plain_prompt",
			input:  "/plan please run /tokens",
			wantOK: false,
		},
		{
			name:   "plan_prefix_without_boundary",
			input:  "/planner /tokens",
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
			LastUserInput:  "/agy-token:tokens --window 7d",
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
		if ev.Command != "/agy-token:tokens" {
			t.Fatalf("Command = %q, want %q", ev.Command, "/agy-token:tokens")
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

func TestHandlePreInvocationPlanModeShortCircuit(t *testing.T) {
	cfg, _ := openTempHookStore(t)
	out := handlePreInvocation(cfg, schema.HookInput{
		ConversationID: "conv-plan",
		LastUserInput:  "/plan /tokens 24h",
		HookEventName:  "PreInvocation",
		InvocationNum:  0,
	})
	if out.TerminationBehavior != "terminate" {
		t.Fatalf("TerminationBehavior = %q, want %q", out.TerminationBehavior, "terminate")
	}
	if len(out.InjectSteps) == 0 || strings.TrimSpace(out.InjectSteps[0].UserMessage) == "" {
		t.Fatalf("expected non-empty InjectSteps, got %+v", out.InjectSteps)
	}
}

func TestHookSyncsTranscriptsDaemonless(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.Config{
		DataDir:  tmp,
		DBPath:   filepath.Join(tmp, "watcher.db"),
		LockPath: filepath.Join(tmp, "watcher.lock"),
		BrainDir: filepath.Join(tmp, "brain"),
	}

	writeLine := func(convID string, step int, model string, tokens int64) {
		p := filepath.Join(cfg.BrainDir, convID, ".system_generated", "logs", "transcript.jsonl")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(schema.TranscriptLine{
			StepIndex:   step,
			Source:      "MODEL",
			Type:        "PLANNER_RESPONSE",
			Status:      "DONE",
			CreatedAt:   time.Now().UTC().Format(time.RFC3339Nano),
			Model:       model,
			InputTokens: tokens,
		})
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write(append(b, '\n'))
		_ = f.Close()
	}

	writeLine("conv-active", 0, "gemini-2.5-pro", 100)
	writeLine("conv-other", 0, "claude-sonnet", 200)

	// 1. PostInvocation while lock is held must skip without blocking.
	held, err := watcher.AcquireLeader(context.Background(), cfg.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	handlePostInvocation(cfg, schema.HookInput{
		ConversationID: "conv-active",
		LastUserInput:  "hi",
		HookEventName:  "PostInvocation",
	})
	_ = held.Release()
	if _, err := os.Stat(cfg.DBPath); !os.IsNotExist(err) {
		t.Fatalf("expected DB not to be created while lock was held")
	}

	// 2. PostInvocation when unlocked syncs only conv-active.
	handlePostInvocation(cfg, schema.HookInput{
		ConversationID: "conv-active",
		LastUserInput:  "hi",
		HookEventName:  "PostInvocation",
	})
	st, err := store.Open(cfg.DBPath, true)
	if err != nil {
		t.Fatal(err)
	}
	events, err := st.QueryTokenEvents(context.Background(), time.Time{}, time.Time{}, "")
	_ = st.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].ConversationID != "conv-active" {
		t.Fatalf("expected only conv-active synced on PostInvocation, got %+v", events)
	}

	// 3. PreInvocation (/tokens) syncs all remaining transcripts (including conv-other) before rendering.
	out := handlePreInvocation(cfg, schema.HookInput{
		ConversationID: "conv-active",
		LastUserInput:  "/tokens 24h --format json",
		HookEventName:  "PreInvocation",
		InvocationNum:  0,
	})
	if out.TerminationBehavior != "terminate" || len(out.InjectSteps) != 1 {
		t.Fatalf("unexpected PreInvocation output: %+v", out)
	}
	msg := out.InjectSteps[0].UserMessage
	if !strings.Contains(msg, "gemini-2.5-pro") || !strings.Contains(msg, "claude-sonnet") {
		t.Fatalf("expected PreInvocation to sync conv-other too, got:\n%s", msg)
	}
}
