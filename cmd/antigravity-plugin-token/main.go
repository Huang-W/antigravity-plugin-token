// Command antigravity-plugin-token runs the singleton Antigravity CLI token watcher daemon and provides query and status subcommands.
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
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Huang-W/antigravity-plugin-token/internal/config"
	"github.com/Huang-W/antigravity-plugin-token/internal/schema"
	"github.com/Huang-W/antigravity-plugin-token/internal/store"
	"github.com/Huang-W/antigravity-plugin-token/internal/watcher"
)

var version = "0.2.0"

func main() {
	if len(os.Args) < 2 {
		printUsage(os.Stderr)
		os.Exit(2)
	}

	subcmd := os.Args[1]
	args := os.Args[2:]

	var err error
	switch subcmd {
	case "daemon":
		err = runDaemon(args)
	case "ensure-daemon":
		err = runEnsureDaemon(args)
	case "query":
		err = runQuery(args)
	case "status":
		err = runStatus(args)
	case "stop":
		err = runStop(args)
	case "restart":
		err = runRestart(args)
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
	fmt.Fprintln(w, "  daemon              Run the singleton background watcher daemon")
	fmt.Fprintln(w, "  ensure-daemon       Start the background watcher daemon if not already running")
	fmt.Fprintln(w, "  query               Query aggregated token usage")
	fmt.Fprintln(w, "  status              Print watcher daemon and database status (human-readable, or --json)")
	fmt.Fprintln(w, "  stop                Stop the running background watcher daemon")
	fmt.Fprintln(w, "  restart             Restart the background watcher daemon")
	fmt.Fprintln(w, "  hook                Handle Antigravity CLI hook events (pre-invocation, post-invocation)")
	fmt.Fprintln(w, "  dump-command-usage  Dump persisted slash-command usage logs as JSONL")
	fmt.Fprintln(w, "  version             Print version information")
}

func runEnsureDaemon(args []string) error {
	fs := flag.NewFlagSet("ensure-daemon", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	return ensureDaemon(config.Load())
}

// ensureDaemon ensures the background watcher daemon is running, spawning a
// detached daemon process if neither the status socket nor the leader lock is active.
func ensureDaemon(cfg config.Config) error {
	checkCtx, checkCancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	_, sockErr := watcher.QueryStatusSocket(checkCtx, cfg.SocketPath)
	checkCancel()
	if sockErr == nil || watcher.ProbeLeaderActive(cfg.LockPath) {
		return nil
	}

	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return fmt.Errorf("create data dir %s: %w", cfg.DataDir, err)
	}

	logPath := filepath.Join(cfg.DataDir, "daemon.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open daemon log %s: %w", logPath, err)
	}

	exe, err := os.Executable()
	if err != nil {
		_ = logFile.Close()
		return fmt.Errorf("resolve executable: %w", err)
	}

	cmd := exec.Command(exe, "daemon")
	detachCmd(cmd)
	cmd.Stdin = nil
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Env = os.Environ()

	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return fmt.Errorf("start daemon: %w", err)
	}
	_ = logFile.Close()

	deadline := time.Now().Add(2 * time.Second)
	for {
		pollCtx, pollCancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		ws, sErr := watcher.QueryStatusSocket(pollCtx, cfg.SocketPath)
		pollCancel()
		if sErr == nil && ws != nil && ws.LastScanAt != nil {
			return nil
		}
		if time.Now().After(deadline) {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func runDaemon(args []string) error {
	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg := config.Load()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()

	sigIntCh := make(chan os.Signal, 1)
	signal.Notify(sigIntCh, syscall.SIGINT)
	defer signal.Stop(sigIntCh)

	standbyTimer := time.AfterFunc(150*time.Millisecond, func() {
		logger.Info("standing by for singleton leader lock", "lock_path", cfg.LockPath)
	})
	leader, err := watcher.AcquireLeader(ctx, cfg.LockPath)
	standbyTimer.Stop()
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return nil
		}
		return fmt.Errorf("acquire singleton leader: %w", err)
	}
	defer func() {
		if relErr := leader.Release(); relErr != nil {
			logger.Warn("failed to release leader lock", "err", relErr)
		}
	}()
	logger.Info("acquired singleton leader lock", "lock_path", cfg.LockPath, "pid", os.Getpid())

	st, err := store.Open(cfg.DBPath, false)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer func() {
		if closeErr := st.Close(); closeErr != nil {
			logger.Warn("failed to close store", "err", closeErr)
		}
	}()

	startedAt := time.Now().UTC()
	if err := st.SetMeta(ctx, "leader_pid", strconv.Itoa(os.Getpid())); err != nil {
		return fmt.Errorf("record leader_pid meta: %w", err)
	}
	if err := st.SetMeta(ctx, "started_at", startedAt.Format(time.RFC3339Nano)); err != nil {
		return fmt.Errorf("record started_at meta: %w", err)
	}
	if err := st.SetMeta(ctx, "version", version); err != nil {
		return fmt.Errorf("record version meta: %w", err)
	}

	workerCtx, cancelWorkers := context.WithCancel(ctx)
	defer cancelWorkers()

	var cfgMu sync.RWMutex
	tailer := watcher.NewTailer(cfg.BrainDir, st, logger)
	tailer.SetRetention(cfg.Retention)

	statusFn := func(sctx context.Context) (schema.WatcherStatus, error) {
		cfgMu.RLock()
		curCfg := cfg
		cfgMu.RUnlock()
		ws, err := collectStoreStatus(sctx, st, curCfg, os.Getpid(), startedAt)
		if err != nil {
			return schema.WatcherStatus{}, err
		}
		ws.Version = version
		return ws, nil
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 2)

	wg.Add(1)
	go func() {
		defer wg.Done()
		watchConfigReload(workerCtx, sigIntCh, func(newCfg config.Config) {
			cfgMu.Lock()
			if newCfg.DataDir != cfg.DataDir || newCfg.DBPath != cfg.DBPath ||
				newCfg.LockPath != cfg.LockPath || newCfg.SocketPath != cfg.SocketPath {
				logger.Warn("ignored immutable path change on SIGINT reload; restart daemon to apply",
					"data_dir", newCfg.DataDir,
					"db_path", newCfg.DBPath,
				)
			}
			cfg.BrainDir = newCfg.BrainDir
			cfg.RescanInterval = newCfg.RescanInterval
			cfg.Retention = newCfg.Retention
			cfgMu.Unlock()

			tailer.Reload(newCfg.BrainDir, newCfg.Retention, newCfg.RescanInterval)
			logger.Info("reloaded configuration on SIGINT",
				"brain_dir", newCfg.BrainDir,
				"rescan_interval", newCfg.RescanInterval,
				"retention", newCfg.Retention,
			)
		})
	}()

	runWorker := func(name string, fn func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if wErr := fn(); wErr != nil {
				errCh <- fmt.Errorf("%s: %w", name, wErr)
				cancelWorkers()
			}
		}()
	}

	runWorker("status-socket", func() error {
		return watcher.ServeStatusSocket(workerCtx, cfg.SocketPath, statusFn)
	})
	runWorker("transcript-tailer", func() error {
		return tailer.Run(workerCtx, cfg.RescanInterval)
	})

	<-workerCtx.Done()
	logger.Info("shutting down watcher daemon")
	cancelWorkers()
	wg.Wait()
	close(errCh)

	var firstErr error
	for wErr := range errCh {
		if firstErr == nil {
			firstErr = wErr
		}
	}
	return firstErr
}

func watchConfigReload(ctx context.Context, sigCh <-chan os.Signal, onReload func(config.Config)) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-sigCh:
			onReload(config.Load())
		}
	}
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

func printStatusJSON(rep statusReport) error {
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal status json: %w", err)
	}
	fmt.Println(string(b))
	return nil
}
