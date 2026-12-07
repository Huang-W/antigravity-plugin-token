package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Huang-W/antigravity-plugin-token/internal/config"
	"github.com/Huang-W/antigravity-plugin-token/internal/schema"
)

func TestPreInvocationStatusAndHelp(t *testing.T) {
	cfg, st := openTempHookStore(t)
	ctx := context.Background()

	for _, cmd := range []string{"/tokens help", "/tokens --help", "/tokens -h"} {
		out := handlePreInvocation(cfg, schema.HookInput{
			ConversationID: "conv-help",
			LastUserInput:  cmd,
			HookEventName:  "PreInvocation",
			InvocationNum:  0,
		})
		if out.TerminationBehavior != "terminate" || len(out.InjectSteps) != 1 {
			t.Fatalf("%s unexpected termination/steps: %+v", cmd, out)
		}
		msg := out.InjectSteps[0].UserMessage
		if !strings.Contains(msg, "Shorthands (combinable in any order):") || !strings.Contains(msg, "--session") {
			t.Errorf("%s missing help content:\n%s", cmd, msg)
		}
	}

	events, err := st.QueryCommandUsage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 {
		t.Fatalf("expected 3 command_usage rows, got %d", len(events))
	}
	for _, ev := range events {
		if ev.Error != "" {
			t.Errorf("help command %q %q recorded non-empty Error %q", ev.Command, ev.Args, ev.Error)
		}
	}

	// /tokens status (human-readable)
	statusOut := handlePreInvocation(cfg, schema.HookInput{
		ConversationID: "conv-status",
		LastUserInput:  "/tokens status",
		HookEventName:  "PreInvocation",
	})
	if len(statusOut.InjectSteps) != 1 || !strings.Contains(statusOut.InjectSteps[0].UserMessage, "Antigravity Token Watcher") || !strings.Contains(statusOut.InjectSteps[0].UserMessage, "Daemon:") {
		t.Errorf("unexpected /tokens status output: %+v", statusOut)
	}

	// /tokens status --json
	jsonOut := handlePreInvocation(cfg, schema.HookInput{
		ConversationID: "conv-status-json",
		LastUserInput:  "/tokens status --json",
		HookEventName:  "PreInvocation",
	})
	if len(jsonOut.InjectSteps) != 1 {
		t.Fatalf("expected 1 InjectStep, got %+v", jsonOut)
	}
	var rep statusReport
	if err := json.Unmarshal([]byte(jsonOut.InjectSteps[0].UserMessage), &rep); err != nil {
		t.Fatalf("invalid status json: %v\n%s", err, jsonOut.InjectSteps[0].UserMessage)
	}
}

func TestPreInvocationShorthandsErrorsSessionAndTZ(t *testing.T) {
	cfg, st := openTempHookStore(t)
	ctx := context.Background()
	now := time.Now().UTC()

	if _, err := st.InsertTokenEvents(ctx, []schema.TokenEvent{
		{ConversationID: "sess-1111", StepIndex: 0, CreatedAt: now.Add(-20 * time.Minute), Model: "claude-sonnet", InputTokens: 100, OutputTokens: 50, TotalTokens: 150},
		{ConversationID: "sess-2222", StepIndex: 0, CreatedAt: now.Add(-10 * time.Minute), Model: "gemini-pro", InputTokens: 500, OutputTokens: 100, TotalTokens: 600},
	}); err != nil {
		t.Fatal(err)
	}

	// Shorthands in mixed order
	for _, cmd := range []string{"/tokens 24h", "/tokens table", "/tokens 7d --no-color", "/tokens today", "/tokens 24h table"} {
		out := handlePreInvocation(cfg, schema.HookInput{
			ConversationID: "sess-1111",
			LastUserInput:  cmd,
			HookEventName:  "PreInvocation",
		})
		if len(out.InjectSteps) != 1 || out.InjectSteps[0].UserMessage == "" || strings.HasPrefix(out.InjectSteps[0].UserMessage, "error:") {
			t.Errorf("%q failed unexpectedly: %+v", cmd, out)
		}
	}

	// --session filters to HookInput.ConversationID
	sessOut := handlePreInvocation(cfg, schema.HookInput{
		ConversationID: "sess-1111",
		LastUserInput:  "/tokens --session --format table",
		HookEventName:  "PreInvocation",
	})
	if len(sessOut.InjectSteps) != 1 || !strings.Contains(sessOut.InjectSteps[0].UserMessage, "Session: sess-111") || !strings.Contains(sessOut.InjectSteps[0].UserMessage, "sum=150") {
		t.Errorf("expected session-filtered total 150, got: %+v", sessOut)
	}

	// CLI --session without active conversation returns clear error
	if _, _, err := executeQuery(cfg, []string{"--session"}, ""); err == nil || !strings.Contains(err.Error(), "--conversation") {
		t.Errorf("expected --session CLI error, got %v", err)
	}

	// Unknown positional arg, invalid window preset, and unknown/removed flags populate InjectSteps[0].UserMessage with /tokens help hint
	for _, bad := range []string{"/tokens bogus", "/tokens 5m", "/tokens --nope", "/tokens --usage-bucket foo"} {
		out := handlePreInvocation(cfg, schema.HookInput{
			ConversationID: "sess-1111",
			LastUserInput:  bad,
			HookEventName:  "PreInvocation",
		})
		if out.TerminationBehavior != "terminate" || len(out.InjectSteps) != 1 || !strings.Contains(out.InjectSteps[0].UserMessage, "error:") || !strings.Contains(out.InjectSteps[0].UserMessage, "/tokens help") {
			t.Errorf("%q should return error with /tokens help hint, got: %+v", bad, out)
		}
	}

	// --tz utc, --tz America/Los_Angeles, and invalid --tz
	if out, _, err := executeQuery(cfg, []string{"--tz", "utc"}, ""); err != nil || !strings.Contains(out, "TZ: UTC") {
		t.Errorf("--tz utc failed: err=%v out=%s", err, out)
	}
	if out, _, err := executeQuery(cfg, []string{"--tz", "America/Los_Angeles"}, ""); err != nil || (!strings.Contains(out, "TZ: PST") && !strings.Contains(out, "TZ: PDT")) {
		t.Errorf("--tz America/Los_Angeles failed: err=%v out=%s", err, out)
	}
	if _, _, err := executeQuery(cfg, []string{"--tz", "Mars/Olympus"}, ""); err == nil {
		t.Errorf("expected error for invalid --tz")
	}

	// --width overrides rendered chart width; negative --width returns an error
	wideOut, _, err := executeQuery(cfg, []string{"--width", "120", "--no-color"}, "")
	if err != nil {
		t.Fatalf("--width 120 failed: %v", err)
	}
	foundWideBar := false
	for _, line := range strings.Split(wideOut, "\n") {
		if strings.Contains(line, "▓▓▓") && len([]rune(line)) == 120 {
			foundWideBar = true
			break
		}
	}
	if !foundWideBar {
		t.Errorf("expected --width 120 stacked bar of width 120:\n%s", wideOut)
	}
	if _, _, err := executeQuery(cfg, []string{"--width", "-1"}, ""); err == nil {
		t.Errorf("expected error for negative --width")
	}

	// query --help ends with a trailing newline for clean CLI output
	helpOut, _, err := executeQuery(cfg, []string{"--help"}, "")
	if err != nil {
		t.Fatalf("--help failed: %v", err)
	}
	if !strings.HasSuffix(helpOut, "\n") {
		t.Errorf("expected query --help output to end with newline, got suffix %q", helpOut[max(0, len(helpOut)-20):])
	}
}

func TestCustomWindowSpecs(t *testing.T) {
	cfg, st := openTempHookStore(t)
	ctx := context.Background()
	now := time.Now().UTC()

	if _, err := st.InsertTokenEvents(ctx, []schema.TokenEvent{
		{ConversationID: "conv-w", StepIndex: 0, CreatedAt: now.Add(-2 * time.Hour), Model: "claude-sonnet", InputTokens: 100, OutputTokens: 50, TotalTokens: 150},
	}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		args       []string
		wantWindow string
	}{
		{[]string{"6h", "table"}, "Window: 6h"},
		{[]string{"3d", "table"}, "Window: 3d"},
		{[]string{"2w", "table"}, "Window: 2w"},
		{[]string{"3mo", "table"}, "Window: 3mo"},
		{[]string{"--window", "12h", "--format", "table"}, "Window: 12h"},
		{[]string{"--window", "2mo", "--format", "table"}, "Window: 2mo"},
		{[]string{"today", "table"}, "Window: today"},
		{[]string{"all", "table"}, "Window: all"},
	} {
		out, _, err := executeQuery(cfg, tc.args, "")
		if err != nil {
			t.Errorf("executeQuery(%v) unexpected error: %v", tc.args, err)
			continue
		}
		if !strings.Contains(out, tc.wantWindow) {
			t.Errorf("executeQuery(%v) missing %q in:\n%s", tc.args, tc.wantWindow, out)
		}
	}

	for _, bad := range [][]string{
		{"0d"},
		{"-2h"},
		{"5m"},
		{"0mo"},
		{"--window", "0w"},
		{"--window", "3x"},
	} {
		if _, _, err := executeQuery(cfg, bad, ""); err == nil {
			t.Errorf("executeQuery(%v) expected error, got nil", bad)
		}
	}
}

func TestWatchConfigReloadOnSIGINT(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	t.Setenv("AGY_TOKEN_RESCAN_INTERVAL", "2m")
	t.Setenv("AGY_TOKEN_RETENTION", "30d")

	sigCh := make(chan os.Signal, 1)
	reloaded := make(chan config.Config, 1)

	done := make(chan struct{})
	go func() {
		defer close(done)
		watchConfigReload(ctx, sigCh, func(cfg config.Config) {
			reloaded <- cfg
		})
	}()

	// Mutate environment and deliver SIGINT; listener must reload without exiting.
	t.Setenv("AGY_TOKEN_RESCAN_INTERVAL", "5m")
	t.Setenv("AGY_TOKEN_RETENTION", "90d")
	sigCh <- syscall.SIGINT

	select {
	case got := <-reloaded:
		if got.RescanInterval != 5*time.Minute {
			t.Errorf("RescanInterval = %v, want 5m", got.RescanInterval)
		}
		if got.Retention != 90*24*time.Hour {
			t.Errorf("Retention = %v, want 90d", got.Retention)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SIGINT config reload")
	}

	if ctx.Err() != nil {
		t.Fatalf("context cancelled unexpectedly on SIGINT: %v", ctx.Err())
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("watchConfigReload did not exit after context cancellation")
	}
}
