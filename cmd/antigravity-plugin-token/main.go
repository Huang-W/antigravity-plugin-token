// Command antigravity-plugin-token incrementally syncs Antigravity CLI token transcripts and provides query, hook, and status subcommands.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Huang-W/antigravity-plugin-token/internal/config"
	"github.com/Huang-W/antigravity-plugin-token/internal/schema"
	"github.com/Huang-W/antigravity-plugin-token/internal/store"
	"github.com/Huang-W/antigravity-plugin-token/internal/watcher"
)

var version = "0.3.0"

func main() {
	if len(os.Args) < 2 {
		printUsage(os.Stderr)
		os.Exit(2)
	}

	subcmd := os.Args[1]
	args := os.Args[2:]

	var err error
	switch subcmd {
	case "sync":
		err = runSync(args)
	case "query":
		err = runQuery(args)
	case "status":
		err = runStatus(args)
	case "hook":
		err = runHook(args)
	case "dump-command-usage":
		err = runDumpCommandUsage(args)
	case "version", "--version", "-v":
		fmt.Printf("antigravity-plugin-token %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		return
	case "help", "-h", "--help":
		printUsage(os.Stdout)
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n\n", subcmd)
		printUsage(os.Stderr)
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage: antigravity-plugin-token <command> [flags]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Commands:")
	fmt.Fprintln(w, "  sync                Incrementally sync transcripts to SQLite (--background, --conversation <id>)")
	fmt.Fprintln(w, "  query               Query aggregated token usage")
	fmt.Fprintln(w, "  status              Print token store and sync status (human-readable, or --json)")
	fmt.Fprintln(w, "  hook                Handle Antigravity CLI hook events (pre-invocation, post-invocation)")
	fmt.Fprintln(w, "  dump-command-usage  Dump persisted slash-command usage logs as JSONL")
	fmt.Fprintln(w, "  version             Print version information")
}

func runSync(args []string) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	bgFlag := fs.Bool("background", false, "spawn a detached one-shot sync process and return immediately")
	convFlag := fs.String("conversation", "", "sync only a specific conversation ID")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg := config.Load()
	convID := strings.TrimSpace(*convFlag)
	if *bgFlag {
		return startBackgroundSync(cfg, convID)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_, err := syncOnce(ctx, cfg, convID, true)
	return err
}

func startBackgroundSync(cfg config.Config, conversationID string) error {
	if watcher.ProbeLeaderActive(cfg.LockPath) {
		return nil
	}

	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return fmt.Errorf("create data dir %s: %w", cfg.DataDir, err)
	}

	logPath := filepath.Join(cfg.DataDir, "sync.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open sync log %s: %w", logPath, err)
	}

	exe, err := os.Executable()
	if err != nil {
		_ = logFile.Close()
		return fmt.Errorf("resolve executable: %w", err)
	}

	cmdArgs := []string{"sync"}
	if conversationID != "" {
		cmdArgs = append(cmdArgs, "--conversation", conversationID)
	}
	cmd := exec.Command(exe, cmdArgs...)
	detachCmd(cmd)
	cmd.Stdin = nil
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Env = os.Environ()

	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return fmt.Errorf("start background sync: %w", err)
	}
	_ = logFile.Close()
	return nil
}

// syncOnce acquires watcher.lock (blocking or non-blocking), opens SQLite read-write,
// and runs either single-conversation sync or ScanAll. Returns (false, nil) when
// blocking=false and another process already holds watcher.lock.
func syncOnce(ctx context.Context, cfg config.Config, conversationID string, blocking bool) (bool, error) {
	var (
		leader *watcher.Singleton
		err    error
	)
	if blocking {
		leader, err = watcher.AcquireLeader(ctx, cfg.LockPath)
		if err != nil {
			return false, fmt.Errorf("acquire sync lock: %w", err)
		}
	} else {
		var acquired bool
		leader, acquired, err = watcher.TryAcquireLeader(ctx, cfg.LockPath)
		if err != nil {
			return false, fmt.Errorf("try acquire sync lock: %w", err)
		}
		if !acquired {
			return false, nil
		}
	}
	defer func() { _ = leader.Release() }()

	st, err := store.Open(cfg.DBPath, false)
	if err != nil {
		return false, fmt.Errorf("open store: %w", err)
	}
	defer func() { _ = st.Close() }()

	_ = st.SetMeta(ctx, "version", version)

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelWarn,
	}))
	tailer := watcher.NewTailer(cfg.BrainDir, st, logger)
	tailer.SetRetention(cfg.Retention)

	if strings.TrimSpace(conversationID) != "" {
		if _, err := tailer.SyncConversation(ctx, conversationID); err != nil {
			return true, fmt.Errorf("sync conversation %s: %w", conversationID, err)
		}
		return true, nil
	}
	if _, err := tailer.ScanAll(ctx); err != nil {
		return true, fmt.Errorf("scan transcripts: %w", err)
	}
	return true, nil
}

func runQuery(args []string) error {
	rendered, format, err := executeQuery(config.Load(), args, "")
	if err != nil {
		return err
	}
	if format == "json" {
		fmt.Println(rendered)
	} else {
		fmt.Print(rendered)
	}
	return nil
}

func runHook(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("hook subcommand requires an event name (pre-invocation or post-invocation)")
	}
	switch args[0] {
	case "pre-invocation":
		return runHookPreInvocation(args[1:])
	case "post-invocation":
		return runHookPostInvocation(args[1:])
	default:
		return fmt.Errorf("unknown hook event %q (want pre-invocation or post-invocation)", args[0])
	}
}

func runHookPreInvocation(args []string) error {
	return runHookCommand("hook pre-invocation", args, handlePreInvocation)
}

func runHookPostInvocation(args []string) error {
	return runHookCommand("hook post-invocation", args, handlePostInvocation)
}

func runHookCommand(name string, args []string, handler func(config.Config, schema.HookInput) schema.HookOutput) error {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}

	raw, err := io.ReadAll(os.Stdin)
	if err != nil {
		return fmt.Errorf("read hook stdin: %w", err)
	}

	var in schema.HookInput
	if strings.TrimSpace(string(raw)) != "" {
		if err := json.Unmarshal(raw, &in); err != nil {
			return fmt.Errorf("decode hook input: %w", err)
		}
	}

	out := handler(config.Load(), in)
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		return fmt.Errorf("encode hook output: %w", err)
	}
	return nil
}

func runDumpCommandUsage(args []string) error {
	fs := flag.NewFlagSet("dump-command-usage", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dbFlag := fs.String("db", "", "optional override path to watcher SQLite database")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg := config.Load()
	dbPath := cfg.DBPath
	if strings.TrimSpace(*dbFlag) != "" {
		dbPath = strings.TrimSpace(*dbFlag)
	}

	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("stat database %s: %w", dbPath, err)
	}

	st, err := store.Open(dbPath, true)
	if err != nil {
		return fmt.Errorf("open read-only store: %w", err)
	}
	defer func() { _ = st.Close() }()

	events, err := st.QueryCommandUsage(context.Background())
	if err != nil {
		return fmt.Errorf("query command usage: %w", err)
	}

	enc := json.NewEncoder(os.Stdout)
	for _, ev := range events {
		if err := enc.Encode(ev); err != nil {
			return fmt.Errorf("encode command usage event: %w", err)
		}
	}
	return nil
}

// parseTokensSlashCommand checks whether input begins with the /tokens or
// /agy-token:tokens slash command (case-insensitive) followed
// by end-of-string or whitespace, and splits any trailing shell-style arguments.
func parseTokensSlashCommand(input string) (cmd string, args []string, ok bool) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return "", nil, false
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "/plan") {
		rest := trimmed[len("/plan"):]
		if rest != "" {
			if r, _ := utf8.DecodeRuneInString(rest); unicode.IsSpace(r) {
				trimmed = strings.TrimSpace(rest)
				lower = strings.ToLower(trimmed)
			}
		}
	}

	for _, candidate := range []string{"/agy-token:tokens", "/tokens"} {
		if strings.HasPrefix(lower, candidate) {
			tail := trimmed[len(candidate):]
			if tail == "" {
				return candidate, nil, true
			}
			r, _ := utf8.DecodeRuneInString(tail)
			if unicode.IsSpace(r) {
				return candidate, splitShellArgs(tail), true
			}
		}
	}
	return "", nil, false
}

func splitShellArgs(s string) []string {
	var args []string
	var cur strings.Builder
	inToken := false
	inSingle := false
	inDouble := false
	escaped := false

	for _, r := range s {
		if escaped {
			cur.WriteRune(r)
			escaped = false
			inToken = true
			continue
		}
		if inSingle {
			if r == '\'' {
				inSingle = false
			} else {
				cur.WriteRune(r)
			}
			inToken = true
			continue
		}
		if inDouble {
			if r == '"' {
				inDouble = false
			} else if r == '\\' {
				escaped = true
			} else {
				cur.WriteRune(r)
			}
			inToken = true
			continue
		}

		switch {
		case r == '\\':
			escaped = true
			inToken = true
		case r == '\'':
			inSingle = true
			inToken = true
		case r == '"':
			inDouble = true
			inToken = true
		case unicode.IsSpace(r):
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteRune(r)
			inToken = true
		}
	}
	if escaped {
		cur.WriteByte('\\')
		inToken = true
	}
	if inToken {
		args = append(args, cur.String())
	}
	return args
}

func handlePreInvocation(cfg config.Config, in schema.HookInput) schema.HookOutput {
	if in.InvocationNum != 0 {
		return schema.HookOutput{}
	}
	cmd, args, ok := parseTokensSlashCommand(in.LastUserInput)
	if !ok {
		return schema.HookOutput{}
	}

	start := time.Now()
	var (
		rendered string
		format   string
		err      error
		outMsg   string
		errStr   string
	)
	switch {
	case len(args) > 0 && isHelpArg(args[0]):
		outMsg = tokensHelpText()
	case len(args) > 0 && strings.EqualFold(args[0], "status"):
		rendered, format, err = executeStatus(cfg, args[1:])
	default:
		rendered, format, err = executeQuery(cfg, args, in.ConversationID)
	}

	if outMsg == "" {
		if err != nil {
			errStr = err.Error()
		} else {
			_ = format
			outMsg = strings.TrimRight(rendered, "\n")
		}
	}

	recordCommandUsage(cfg.DBPath, schema.CommandUsageEvent{
		RecordedAt:     time.Now().UTC(),
		ConversationID: in.ConversationID,
		HookEvent:      "PreInvocation",
		Command:        cmd,
		Args:           strings.Join(args, " "),
		ModelName:      in.ModelName,
		InvocationNum:  in.InvocationNum,
		ShortCircuited: true,
		DurationMS:     time.Since(start).Milliseconds(),
		Error:          errStr,
	})

	if errStr != "" {
		outMsg = fmt.Sprintf("error: %s", errStr)
	}

	return schema.HookOutput{
		InjectSteps: []schema.HookInjectStep{
			{UserMessage: outMsg},
		},
		TerminationBehavior: "terminate",
	}
}

func handlePostInvocation(cfg config.Config, in schema.HookInput) schema.HookOutput {
	if cmd, args, ok := parseTokensSlashCommand(in.LastUserInput); ok {
		recordCommandUsage(cfg.DBPath, schema.CommandUsageEvent{
			RecordedAt:     time.Now().UTC(),
			ConversationID: in.ConversationID,
			HookEvent:      "PostInvocation",
			Command:        cmd,
			Args:           strings.Join(args, " "),
			ModelName:      in.ModelName,
			InvocationNum:  in.InvocationNum,
			ShortCircuited: false,
		})
	}
	if strings.TrimSpace(in.ConversationID) != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, _ = syncOnce(ctx, cfg, in.ConversationID, false)
		cancel()
	}
	return schema.HookOutput{}
}

func recordCommandUsage(dbPath string, ev schema.CommandUsageEvent) {
	if strings.TrimSpace(dbPath) == "" {
		return
	}
	st, err := store.Open(dbPath, false)
	if err != nil {
		return
	}
	defer func() { _ = st.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = st.InsertCommandUsage(ctx, ev)
}

func runStatus(args []string) error {
	rendered, format, err := executeStatus(config.Load(), args)
	if err != nil {
		return err
	}
	if format == "json" {
		fmt.Println(rendered)
	} else {
		fmt.Print(rendered)
	}
	return nil
}
