package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Huang-W/antigravity-plugin-token/internal/config"
	"github.com/Huang-W/antigravity-plugin-token/internal/query"
	"github.com/Huang-W/antigravity-plugin-token/internal/store"
	"github.com/Huang-W/antigravity-plugin-token/internal/watcher"
)

var valueQueryFlags = map[string]bool{
	"window": true, "metric": true, "model": true,
	"format": true, "db": true,
	"tz": true, "conversation": true, "width": true,
}

func isHelpArg(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "help", "-h", "--help", "?":
		return true
	default:
		return false
	}
}

func splitFlagsAndPositionals(args []string) (flagArgs, posArgs []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			posArgs = append(posArgs, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			flagArgs = append(flagArgs, a)
			name := strings.TrimLeft(a, "-")
			if !strings.Contains(name, "=") && valueQueryFlags[name] && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
			continue
		}
		posArgs = append(posArgs, a)
	}
	return flagArgs, posArgs
}

func parseQueryArgs(args []string, sessionConvID string) (parsedQuery, error) {
	flagArgs, posArgs := splitFlagsAndPositionals(args)

	fs := flag.NewFlagSet("query", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	windowFlag := fs.String("window", "14d", "lookback window: today, all, or <N>h, <N>d, <N>w, <N>mo (e.g. 24h, 7d, 2w, 3mo)")
	metricFlag := fs.String("metric", "total", "token metric: total, input, output, or cache_read")
	modelFlag := fs.String("model", "", "filter events by model substring or glob")
	formatFlag := fs.String("format", "chart", "output format: chart, table, json, or csv")
	dbFlag := fs.String("db", "", "optional override path to watcher SQLite database")
	tzFlag := fs.String("tz", "local", "timezone for timestamps and daily buckets: local, utc, or IANA name")
	sessionFlag := fs.Bool("session", false, "filter to the current conversation (slash command)")
	convFlag := fs.String("conversation", "", "filter by conversation ID or prefix")
	noColorFlag := fs.Bool("no-color", os.Getenv("NO_COLOR") != "", "disable ANSI colors in chart output")
	widthFlag := fs.Int("width", 0, "override output width in columns (0 = auto-detect terminal width)")

	if err := fs.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return parsedQuery{help: true}, nil
		}
		return parsedQuery{}, fmt.Errorf("%v (run /tokens help for usage)", err)
	}

	explicit := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { explicit[f.Name] = true })

	loc, err := parseTimezone(*tzFlag)
	if err != nil {
		return parsedQuery{}, err
	}

	winStr := *windowFlag
	fmtStr := *formatFlag
	winSetByPos := false
	fmtSetByPos := false

	for _, tok := range posArgs {
		low := strings.ToLower(strings.TrimSpace(tok))
		switch low {
		case "help", "?":
			return parsedQuery{help: true}, nil
		case "chart", "table", "json", "csv":
			if explicit["format"] || fmtSetByPos {
				return parsedQuery{}, fmt.Errorf("conflicting format argument %q (run /tokens help for usage)", tok)
			}
			fmtStr = low
			fmtSetByPos = true
		default:
			if isWindowSpec(low) {
				if explicit["window"] || winSetByPos {
					return parsedQuery{}, fmt.Errorf("conflicting window argument %q (run /tokens help for usage)", tok)
				}
				winStr = low
				winSetByPos = true
				continue
			}
			return parsedQuery{}, fmt.Errorf("unknown argument %q (valid windows: today, all, or <N>h, <N>d, <N>w, <N>mo; run /tokens help for usage)", tok)
		}
	}

	now := time.Now().In(loc)
	windowDur, windowLabel, err := parseWindowSpec(winStr, now, loc)
	if err != nil {
		return parsedQuery{}, err
	}

	format := strings.ToLower(strings.TrimSpace(fmtStr))
	switch format {
	case "chart", "table", "json", "csv":
	default:
		return parsedQuery{}, fmt.Errorf("invalid --format %q (want chart, table, json, or csv)", fmtStr)
	}

	convID := strings.TrimSpace(*convFlag)
	if *sessionFlag {
		if convID != "" {
			return parsedQuery{}, fmt.Errorf("cannot combine --session and --conversation")
		}
		if strings.TrimSpace(sessionConvID) == "" {
			return parsedQuery{}, fmt.Errorf("--session requires an active conversation context (use --conversation <id> on the CLI)")
		}
		convID = strings.TrimSpace(sessionConvID)
	}

	if *widthFlag < 0 {
		return parsedQuery{}, fmt.Errorf("invalid --width %d (must be >= 0)", *widthFlag)
	}

	return parsedQuery{
		opts: query.Options{
			Agg:            "sum",
			Window:         windowDur,
			Metric:         *metricFlag,
			ModelFilter:    *modelFlag,
			Now:            now,
			Location:       loc,
			ConversationID: convID,
			WindowLabel:    windowLabel,
			NoColor:        *noColorFlag,
			Width:          *widthFlag,
		},
		format: format,
		dbPath: strings.TrimSpace(*dbFlag),
	}, nil
}

func isWindowSpec(raw string) bool {
	_, _, err := parseWindowSpec(raw, time.Now().UTC(), time.UTC)
	return err == nil
}

func parseWindowSpec(raw string, now time.Time, loc *time.Location) (time.Duration, string, error) {
	low := strings.ToLower(strings.TrimSpace(raw))
	if low == "all" {
		return 0, "", nil
	}
	if low == "today" {
		y, m, d := now.Date()
		midnight := time.Date(y, m, d, 0, 0, 0, 0, loc)
		dur := now.Sub(midnight)
		if dur <= 0 {
			dur = time.Second
		}
		return dur, "today", nil
	}

	type unitSpec struct {
		suffix string
		unit   time.Duration
	}
	for _, u := range []unitSpec{
		{suffix: "mo"},
		{suffix: "w", unit: 7 * 24 * time.Hour},
		{suffix: "d", unit: 24 * time.Hour},
		{suffix: "h", unit: time.Hour},
	} {
		if !strings.HasSuffix(low, u.suffix) {
			continue
		}
		numStr := strings.TrimSuffix(low, u.suffix)
		n, err := strconv.Atoi(numStr)
		if err != nil || n <= 0 {
			break
		}
		label := fmt.Sprintf("%d%s", n, u.suffix)
		if u.suffix == "mo" {
			// Guard against time.Duration overflow (~290 years).
			if n > 1200 {
				return 0, "", fmt.Errorf("window %q is too large", raw)
			}
			dur := now.Sub(now.AddDate(0, -n, 0))
			if dur <= 0 {
				return 0, "", fmt.Errorf("window %q is too large", raw)
			}
			return dur, label, nil
		}
		if int64(n) > math.MaxInt64/int64(u.unit) {
			return 0, "", fmt.Errorf("window %q overflows duration", raw)
		}
		return time.Duration(n) * u.unit, label, nil
	}

	return 0, "", fmt.Errorf("invalid --window %q (use today, all, or <N>h, <N>d, <N>w, <N>mo, e.g. 24h, 7d, 2w, 3mo)", raw)
}

func parseTimezone(raw string) (*time.Location, error) {
	v := strings.TrimSpace(raw)
	if v == "" || strings.EqualFold(v, "local") {
		return time.Local, nil
	}
	if strings.EqualFold(v, "utc") {
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(v)
	if err != nil {
		return nil, fmt.Errorf("invalid --tz %q (use local, utc, or an IANA timezone like America/Los_Angeles)", raw)
	}
	return loc, nil
}

func executeQuery(cfg config.Config, args []string, sessionConvID string) (string, string, error) {
	pq, err := parseQueryArgs(args, sessionConvID)
	if err != nil {
		return "", "", err
	}
	if pq.help {
		return tokensHelpText() + "\n", "text", nil
	}

	dbPath := cfg.DBPath
	if pq.dbPath != "" {
		dbPath = pq.dbPath
	}

	var notice string
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		if dbPath == cfg.DBPath {
			if err := ensureDaemon(cfg); err != nil {
				return "", "", fmt.Errorf("ensure watcher daemon: %w", err)
			}
		}
		if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
			return "", "", fmt.Errorf("watcher database not found at %s: the watcher daemon has not initialized yet (start it with `antigravity-plugin-token daemon`)", dbPath)
		} else if err != nil {
			return "", "", fmt.Errorf("stat database %s: %w", dbPath, err)
		}
	} else if err != nil {
		return "", "", fmt.Errorf("stat database %s: %w", dbPath, err)
	} else if cfg.LockPath != "" && dbPath == cfg.DBPath && !watcher.ProbeLeaderActive(cfg.LockPath) {
		go func() { _ = ensureDaemon(cfg) }()
		notice = "watcher daemon was not running (restarted in background); recent events may still be catching up. Run /tokens status to verify."
	}

	st, err := store.Open(dbPath, true)
	if err != nil {
		return "", "", fmt.Errorf("open read-only store: %w", err)
	}
	defer func() { _ = st.Close() }()

	res, err := query.Run(context.Background(), st, pq.opts)
	if err != nil {
		return "", "", err
	}
	if notice != "" {
		res.Notice = notice
	}

	switch pq.format {
	case "chart":
		return query.FormatChart(res), pq.format, nil
	case "table":
		return query.FormatTable(res), pq.format, nil
	case "json":
		out, err := query.FormatJSON(res)
		if err != nil {
			return "", "", fmt.Errorf("format json: %w", err)
		}
		return out, pq.format, nil
	case "csv":
		return query.FormatCSV(res), pq.format, nil
	default:
		return "", "", fmt.Errorf("invalid --format %q", pq.format)
	}
}

func tokensHelpMarkdown() string {
	return "```text\n" + tokensHelpText() + "\n```"
}

func tokensHelpText() string {
	return strings.TrimSpace(`
/tokens — Antigravity token usage analytics (0 LLM tokens)

Usage:
  /tokens [shorthands...] [flags...]
  /tokens status [--json]
  /tokens help

Shorthands (combinable in any order):
  <N>h | <N>d | <N>w | <N>mo | today | all   Window (default 14d, auto-bucketed; e.g. 6h, 3d, 2w, 3mo)
  chart | table | json | csv                 Output format (default chart; chart graph caps at 14d, tables show full window)

Flags:
  --window <spec>            Window: today, all, or <N>h, <N>d, <N>w, <N>mo (default "14d")
  --metric <name>            Token metric: total, input, output, cache_read (default "total")
  --model <pattern>          Filter by model substring or glob (e.g. "*claude*")
  --session                  Filter to the current conversation
  --conversation <id>        Filter by conversation ID or prefix
  --tz <tz>                  Timezone: local, utc, or IANA name (default "local")
  --no-color                 Disable ANSI colors in chart output
  --width <cols>             Override output width in columns (0 = auto-detect)
  --format <fmt>             Output format: chart, table, json, csv (default "chart")

Examples:
  /tokens
  /tokens 24h table
  /tokens today
  /tokens --session table
  /tokens --tz America/Los_Angeles 7d
  /tokens status
`)
}
