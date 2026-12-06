package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Huang-W/antigravity-plugin-token/internal/config"
	"github.com/Huang-W/antigravity-plugin-token/internal/schema"
	"github.com/Huang-W/antigravity-plugin-token/internal/store"
	"github.com/Huang-W/antigravity-plugin-token/internal/watcher"
)

func runStop(args []string) error {
	fs := flag.NewFlagSet("stop", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	stopped, pid, err := stopDaemon(config.Load())
	if err != nil {
		return err
	}
	if !stopped {
		fmt.Println("watcher daemon is not running")
		return nil
	}
	fmt.Printf("stopped watcher daemon (pid %d)\n", pid)
	return nil
}

func runRestart(args []string) error {
	fs := flag.NewFlagSet("restart", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg := config.Load()
	stopped, oldPID, err := stopDaemon(cfg)
	if err != nil {
		return err
	}
	if err := ensureDaemon(cfg); err != nil {
		return fmt.Errorf("start daemon: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	newPID := 0
	if ws, sErr := watcher.QueryStatusSocket(ctx, cfg.SocketPath); sErr == nil {
		newPID = ws.LeaderPID
	}
	if stopped {
		fmt.Printf("restarted watcher daemon (old pid %d -> new pid %d)\n", oldPID, newPID)
	} else {
		fmt.Printf("started watcher daemon (pid %d)\n", newPID)
	}
	return nil
}

func stopDaemon(cfg config.Config) (bool, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	ws, sErr := watcher.QueryStatusSocket(ctx, cfg.SocketPath)
	cancel()

	pid := 0
	if sErr == nil && ws != nil && ws.LeaderPID > 0 {
		pid = ws.LeaderPID
	} else if probeLeaderActive(cfg.LockPath) {
		p, err := watcher.ReadLockPID(cfg.LockPath)
		if err != nil {
			return false, 0, fmt.Errorf("leader active but failed to read pid: %w", err)
		}
		pid = p
	}
	if pid <= 0 {
		return false, 0, nil
	}

	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return false, pid, fmt.Errorf("send SIGTERM to pid %d: %w", pid, err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !probeLeaderActive(cfg.LockPath) {
			if _, statErr := os.Stat(cfg.SocketPath); errors.Is(statErr, os.ErrNotExist) {
				return true, pid, nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !probeLeaderActive(cfg.LockPath) {
		return true, pid, nil
	}
	return false, pid, fmt.Errorf("timed out waiting for watcher daemon (pid %d) to stop", pid)
}

func executeStatus(cfg config.Config, args []string) (string, string, error) {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	jsonFlag := fs.Bool("json", false, "print status as JSON")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return "Usage: status [--json]", "text", nil
		}
		return "", "", fmt.Errorf("%v (usage: status [--json])", err)
	}
	if fs.NArg() > 0 {
		return "", "", fmt.Errorf("unexpected argument %q (usage: status [--json])", fs.Arg(0))
	}

	rep, err := buildStatusReport(cfg)
	if err != nil {
		return "", "", err
	}
	if *jsonFlag {
		b, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return "", "", fmt.Errorf("marshal status json: %w", err)
		}
		return string(b), "json", nil
	}
	return formatStatusText(rep), "text", nil
}

func buildStatusReport(cfg config.Config) (statusReport, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	logPath := filepath.Join(cfg.DataDir, "daemon.log")

	if ws, err := watcher.QueryStatusSocket(ctx, cfg.SocketPath); err == nil {
		return statusReport{
			LeaderActive:  true,
			Source:        "socket",
			WatcherStatus: ws,
			LogPath:       logPath,
		}, nil
	}

	leaderActive := probeLeaderActive(cfg.LockPath)
	if _, err := os.Stat(cfg.DBPath); errors.Is(err, os.ErrNotExist) {
		return statusReport{
			LeaderActive: leaderActive,
			Source:       "none",
			WatcherStatus: &schema.WatcherStatus{
				DBPath:   cfg.DBPath,
				BrainDir: cfg.BrainDir,
			},
			Note:    "watcher database has not been initialized yet",
			LogPath: logPath,
		}, nil
	} else if err != nil {
		return statusReport{}, fmt.Errorf("stat database %s: %w", cfg.DBPath, err)
	}

	st, err := store.Open(cfg.DBPath, true)
	if err != nil {
		return statusReport{}, fmt.Errorf("open read-only store: %w", err)
	}
	defer func() { _ = st.Close() }()

	ws, err := collectStoreStatus(ctx, st, cfg, 0, time.Time{})
	if err != nil {
		return statusReport{}, err
	}
	if leaderActive {
		if rawPID, found, mErr := st.GetMeta(ctx, "leader_pid"); mErr == nil && found {
			if pid, pErr := strconv.Atoi(rawPID); pErr == nil {
				ws.LeaderPID = pid
			}
		}
	}
	if rawStart, found, mErr := st.GetMeta(ctx, "started_at"); mErr == nil && found {
		if ts, tErr := time.Parse(time.RFC3339Nano, rawStart); tErr == nil {
			ws.StartedAt = ts.UTC()
		}
	}
	return statusReport{
		LeaderActive:  leaderActive,
		Source:        "sqlite",
		WatcherStatus: &ws,
		LogPath:       logPath,
	}, nil
}

func collectStoreStatus(ctx context.Context, st *store.Store, cfg config.Config, pid int, startedAt time.Time) (schema.WatcherStatus, error) {
	tokenCount, trackedFiles, lastTokenAt, err := st.Stats(ctx)
	if err != nil {
		return schema.WatcherStatus{}, err
	}
	cmdUsageCount, err := st.CommandUsageCount(ctx)
	if err != nil {
		return schema.WatcherStatus{}, err
	}
	ws := schema.WatcherStatus{
		LeaderPID:         pid,
		StartedAt:         startedAt,
		DBPath:            cfg.DBPath,
		BrainDir:          cfg.BrainDir,
		TokenEventCount:   tokenCount,
		CommandUsageCount: cmdUsageCount,
		TrackedFiles:      trackedFiles,
		LastTokenEventAt:  lastTokenAt,
	}
	if v, ok, _ := st.GetMeta(ctx, "version"); ok {
		ws.Version = v
	}
	if raw, ok, _ := st.GetMeta(ctx, watcher.MetaLastScanAt); ok {
		if ts, tErr := time.Parse(time.RFC3339Nano, raw); tErr == nil {
			t := ts.UTC()
			ws.LastScanAt = &t
		}
	}
	if models, mErr := st.DistinctModels(ctx, 8); mErr == nil {
		ws.KnownModels = models
	}
	return ws, nil
}

func formatStatusText(rep statusReport) string {
	var b strings.Builder
	ws := rep.WatcherStatus
	if ws == nil {
		ws = &schema.WatcherStatus{}
	}

	health := "OK"
	var warnings []string
	if !rep.LeaderActive {
		health = "WARNING"
		warnings = append(warnings, "daemon is not running (start with `antigravity-plugin-token ensure-daemon`)")
	}
	if ws.Version != "" && ws.Version != version {
		health = "WARNING"
		warnings = append(warnings, fmt.Sprintf("daemon version %s != CLI %s (run `antigravity-plugin-token restart`)", ws.Version, version))
	}

	state := "stopped"
	if rep.LeaderActive {
		up := ""
		if !ws.StartedAt.IsZero() {
			up = fmt.Sprintf(", uptime %s", time.Since(ws.StartedAt).Round(time.Second))
		}
		ver := ""
		if ws.Version != "" {
			ver = ", v" + ws.Version
		}
		state = fmt.Sprintf("running (pid %d%s%s)", ws.LeaderPID, up, ver)
	}

	fmt.Fprintf(&b, "Antigravity Token Watcher — %s\n", health)
	fmt.Fprintf(&b, "Daemon:   %s [source: %s]\n", state, rep.Source)
	fmt.Fprintf(&b, "Events:   %d token events (%s) across %d files\n", ws.TokenEventCount, formatTimeAge(ws.LastTokenEventAt), ws.TrackedFiles)
	fmt.Fprintf(&b, "Scan:     %s\n", formatTimeAge(ws.LastScanAt))
	fmt.Fprintf(&b, "Commands: %d /tokens invocations logged\n", ws.CommandUsageCount)
	fmt.Fprintf(&b, "DB:       %s\n", ws.DBPath)
	fmt.Fprintf(&b, "Brain:    %s\n", ws.BrainDir)
	if rep.LogPath != "" {
		fmt.Fprintf(&b, "Log:      %s\n", rep.LogPath)
	}
	if len(ws.KnownModels) > 0 {
		fmt.Fprintf(&b, "\nModels:   %s\n", strings.Join(ws.KnownModels, ", "))
	}
	if rep.Note != "" {
		fmt.Fprintf(&b, "\nNote:     %s\n", rep.Note)
	}
	for _, w := range warnings {
		fmt.Fprintf(&b, "Warning:  %s\n", w)
	}
	return b.String()
}

func formatTimeAge(t *time.Time) string {
	if t == nil || t.IsZero() {
		return "never"
	}
	d := time.Since(*t).Round(time.Second)
	if d < 0 {
		d = 0
	}
	return fmt.Sprintf("%s ago (%s)", d, t.Local().Format("2006-01-02 15:04 MST"))
}
