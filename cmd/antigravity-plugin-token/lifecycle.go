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
	"strings"
	"time"

	"github.com/Huang-W/antigravity-plugin-token/internal/config"
	"github.com/Huang-W/antigravity-plugin-token/internal/schema"
	"github.com/Huang-W/antigravity-plugin-token/internal/store"
	"github.com/Huang-W/antigravity-plugin-token/internal/watcher"
)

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
	logPath := filepath.Join(cfg.DataDir, "sync.log")
	syncInProgress := watcher.ProbeLeaderActive(cfg.LockPath)

	if _, err := os.Stat(cfg.DBPath); errors.Is(err, os.ErrNotExist) {
		return statusReport{
			SyncInProgress: syncInProgress,
			Source:         "none",
			WatcherStatus: &schema.WatcherStatus{
				Version:  version,
				DBPath:   cfg.DBPath,
				BrainDir: cfg.BrainDir,
			},
			Note:    "token database has not been initialized yet (run `antigravity-plugin-token sync`)",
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

	ws, err := collectStoreStatus(ctx, st, cfg)
	if err != nil {
		return statusReport{}, err
	}
	return statusReport{
		SyncInProgress: syncInProgress,
		Source:         "sqlite",
		WatcherStatus:  &ws,
		LogPath:        logPath,
	}, nil
}

func collectStoreStatus(ctx context.Context, st *store.Store, cfg config.Config) (schema.WatcherStatus, error) {
	tokenCount, trackedFiles, lastTokenAt, err := st.Stats(ctx)
	if err != nil {
		return schema.WatcherStatus{}, err
	}
	cmdUsageCount, err := st.CommandUsageCount(ctx)
	if err != nil {
		return schema.WatcherStatus{}, err
	}
	ws := schema.WatcherStatus{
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
	if rep.SyncInProgress {
		health = "SYNCING"
	} else if rep.Source == "none" {
		health = "NOT INITIALIZED"
	}

	state := "idle"
	if rep.SyncInProgress {
		state = "in progress"
	}
	if ws.Version != "" {
		state = fmt.Sprintf("%s (v%s)", state, ws.Version)
	}

	fmt.Fprintf(&b, "Antigravity Token Tracker — %s\n", health)
	fmt.Fprintf(&b, "Sync:     %s [source: %s]\n", state, rep.Source)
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
