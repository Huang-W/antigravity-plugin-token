package query_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Huang-W/antigravity-plugin-token/internal/query"
	"github.com/Huang-W/antigravity-plugin-token/internal/schema"
)

func TestTokenModelGraphAndStackedBar(t *testing.T) {
	base := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	res := &query.Result{
		Window: "2d", Bucket: "1d", Agg: "sum", Metric: "total",
		Buckets: []query.BucketRow{
			{Start: base, End: base.Add(day), Tokens: ptrFloat(1000), TokenEvents: 2},
			{Start: base.Add(day), End: base.Add(2 * day), Tokens: ptrFloat(500), TokenEvents: 1},
		},
		ModelSeries: []query.ModelSeries{
			{Model: "claude-sonnet", TotalTokens: 900, Values: []*float64{ptrFloat(600), ptrFloat(300)}},
			{Model: "gemini-pro", TotalTokens: 600, Values: []*float64{ptrFloat(400), ptrFloat(200)}},
		},
		TokenSplit: query.TokenSplit{
			InputTokens:     300,
			CacheReadTokens: 1000,
			OutputTokens:    200,
			TotalTokens:     1500,
			Steps:           3,
		},
		TokenSummary: query.Summary{ObservedBuckets: 2, TotalBuckets: 2, Sum: ptrFloat(1500), Avg: ptrFloat(750), Max: ptrFloat(1000), Min: ptrFloat(500)},
	}

	// Color output includes base ANSI escape sequences, stacked bar chart by type, and horizontal stacked bar.
	colored := query.FormatChart(res)
	for _, want := range []string{
		"\033[38;5;33m",  // Blue
		"\033[38;5;36m",  // Green/Teal
		"\033[38;5;214m", // Yellow/Orange
		"Tokens by Type (sum)",
		"Token Breakdown by Type",
		"Cache Read 66.7%",
		"Input 20.0%",
		"Output 13.3%",
		"cache hit 77%",
	} {
		if !strings.Contains(colored, want) {
			t.Errorf("colored chart missing %q:\n%s", want, colored)
		}
	}
	if strings.Contains(colored, "Split:") {
		t.Errorf("chart should not repeat Split line when stacked bar is shown:\n%s", colored)
	}
	for _, forbidden := range []string{"Quota", "Usage Remaining"} {
		if strings.Contains(colored, forbidden) {
			t.Errorf("chart must not contain quota text %q:\n%s", forbidden, colored)
		}
	}

	// NoColor output switches both bar charts and legends to the 256-color grayscale palette.
	res.NoColor = true
	gray := query.FormatChart(res)
	for _, want := range []string{
		"\033[38;5;240m", // Dark gray (Cache Read)
		"\033[38;5;247m", // Mid gray (Input)
		"\033[38;5;253m", // Light gray (Output)
		"\033[38;5;240m█\033[0m Cache Read",
		"\033[38;5;247m█\033[0m Input",
		"\033[38;5;253m█\033[0m Output",
		"Tokens by Type (sum)",
		"Token Breakdown by Type",
	} {
		if !strings.Contains(gray, want) {
			t.Errorf("grayscale chart missing %q:\n%s", want, gray)
		}
	}
	for _, forbidden := range []string{"\033[38;5;33m", "\033[38;5;36m", "\033[38;5;214m"} {
		if strings.Contains(gray, forbidden) {
			t.Errorf("grayscale chart must not contain color escape %q:\n%s", forbidden, gray)
		}
	}
}

func TestRenderStackedBarLargestRemainder(t *testing.T) {
	segments := []query.Segment{
		{Label: "Cache Read", Value: 990, Glyph: "█", Color: "\033[32m"},
		{Label: "Input", Value: 9, Glyph: "▓", Color: "\033[34m"},
		{Label: "Output", Value: 1, Glyph: "▒", Color: "\033[33m"},
	}
	out := query.RenderStackedBar(segments, 50, false)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 lines (bar + gap + legend), got %d:\n%s", len(lines), out)
	}
	if got := len([]rune(lines[0])); got != 50 {
		t.Errorf("bar rune width = %d, want 50 (%q)", got, lines[0])
	}
	if lines[1] != "" {
		t.Errorf("expected blank gap line between bar and legend, got %q", lines[1])
	}
	// Tiny non-zero Output slice (0.1%) must still get at least 1 character.
	if !strings.Contains(lines[0], "▒") || !strings.Contains(lines[0], "▓") {
		t.Errorf("expected tiny non-zero slices to remain visible: %q", lines[0])
	}
	if !strings.Contains(lines[2], "Cache Read 99.0%") || !strings.Contains(lines[2], "Output 0.1%") {
		t.Errorf("unexpected legend: %q", lines[2])
	}
}

func TestChart14DayClampAndUncappedTable(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	// Insert events 25 days ago and 2 days ago, across 5 models (should cap plotted series to 3 + other).
	if _, err := st.InsertTokenEvents(ctx, []schema.TokenEvent{
		{ConversationID: "c", StepIndex: 0, CreatedAt: now.Add(-25 * 24 * time.Hour), Model: "model-old", TotalTokens: 1000},
		{ConversationID: "c", StepIndex: 1, CreatedAt: now.Add(-2 * 24 * time.Hour), Model: "model-1", TotalTokens: 5000},
		{ConversationID: "c", StepIndex: 2, CreatedAt: now.Add(-2 * 24 * time.Hour), Model: "model-2", TotalTokens: 4000},
		{ConversationID: "c", StepIndex: 3, CreatedAt: now.Add(-2 * 24 * time.Hour), Model: "model-3", TotalTokens: 3000},
		{ConversationID: "c", StepIndex: 4, CreatedAt: now.Add(-2 * 24 * time.Hour), Model: "model-4", TotalTokens: 2000},
	}); err != nil {
		t.Fatal(err)
	}

	res, err := query.Run(ctx, st, query.Options{
		Agg:      "sum",
		Window:   30 * 24 * time.Hour,
		Bucket:   24 * time.Hour,
		Metric:   "total",
		Now:      now,
		Location: time.UTC,
		NoColor:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ModelSeries) != 4 || res.ModelSeries[3].Model != "other" {
		t.Fatalf("expected 4 ModelSeries (top 3 + other), got %+v", res.ModelSeries)
	}

	chartOut := query.FormatChart(res)
	if !strings.Contains(chartOut, "Tokens by Type (sum, last 14d)") {
		t.Errorf("expected clamped 14d title in chart:\n%s", chartOut)
	}
	// By Model table in chart still includes full 30d data (model-old from 25 days ago).
	if !strings.Contains(chartOut, "model-old") {
		t.Errorf("expected By Model table to retain full 30d data:\n%s", chartOut)
	}

	tableOut := query.FormatTable(res)
	if !strings.Contains(tableOut, "2026-11-10") {
		t.Errorf("expected FormatTable to include 25-day-old bucket 2026-11-10:\n%s", tableOut)
	}
}

func TestRunLocalTimezoneBucketsAndDST(t *testing.T) {
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Skipf("tzdata unavailable: %v", err)
	}
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2026, 3, 9, 12, 0, 0, 0, la)

	if _, err := st.InsertTokenEvents(ctx, []schema.TokenEvent{
		{ConversationID: "c", StepIndex: 0, CreatedAt: time.Date(2026, 3, 8, 23, 30, 0, 0, la), Model: "m", TotalTokens: 100},
		{ConversationID: "c", StepIndex: 1, CreatedAt: time.Date(2026, 3, 9, 1, 0, 0, 0, la), Model: "m", TotalTokens: 7},
	}); err != nil {
		t.Fatal(err)
	}
	res, err := query.Run(ctx, st, query.Options{
		Agg: "sum", Window: 4 * 24 * time.Hour, Bucket: 24 * time.Hour, Metric: "total", Now: now, Location: la,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Timezone != "PDT" {
		t.Errorf("Timezone = %q, want PDT", res.Timezone)
	}
	var mar8 *query.BucketRow
	for i := range res.Buckets {
		b := &res.Buckets[i]
		if b.Start.Hour() != 0 || b.Start.Minute() != 0 {
			t.Errorf("bucket %d starts at %v, want local midnight", i, b.Start)
		}
		if b.Start.Day() == 8 && b.Start.Month() == time.March {
			mar8 = b
		}
	}
	if mar8 == nil {
		t.Fatalf("no Mar 8 bucket in %+v", res.Buckets)
	}
	if got := mar8.End.Sub(mar8.Start); got != 23*time.Hour {
		t.Errorf("spring-forward day length = %v, want 23h", got)
	}
	if mar8.Tokens == nil || *mar8.Tokens != 100 {
		t.Errorf("Mar 8 tokens = %v, want 100 (23:30 PST belongs to Mar 8)", mar8.Tokens)
	}
	out := query.FormatChart(res)
	if !strings.Contains(out, "TZ: PDT") {
		t.Errorf("header missing TZ label:\n%s", out)
	}
}

func TestRunConversationFilterAndTokenSplit(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	if _, err := st.InsertTokenEvents(ctx, []schema.TokenEvent{
		{ConversationID: "aaaa-1111", StepIndex: 0, CreatedAt: now.Add(-30 * time.Minute), Model: "m1", InputTokens: 100, CacheReadTokens: 300, OutputTokens: 100, TotalTokens: 500},
		{ConversationID: "bbbb-2222", StepIndex: 0, CreatedAt: now.Add(-20 * time.Minute), Model: "m1", InputTokens: 1, CacheReadTokens: 1, OutputTokens: 1, TotalTokens: 3},
	}); err != nil {
		t.Fatal(err)
	}
	res, err := query.Run(ctx, st, query.Options{
		Agg: "sum", Window: time.Hour, Bucket: time.Hour, Metric: "total", Now: now, ConversationID: "aaaa",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.TokenSplit.Steps != 1 || res.TokenSplit.TotalTokens != 500 || res.TokenSplit.CacheReadTokens != 300 {
		t.Errorf("TokenSplit = %+v", res.TokenSplit)
	}
	out := query.FormatChart(res)
	for _, want := range []string{"Session: aaaa", "cache hit 75%", "Bucket: 1h |"} {
		if !strings.Contains(out, want) {
			t.Errorf("chart missing %q:\n%s", want, out)
		}
	}
}

func TestAggAllAndPerModelTableCSV(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	if _, err := st.InsertTokenEvents(ctx, []schema.TokenEvent{
		{ConversationID: "c", StepIndex: 0, CreatedAt: now.Add(-50 * time.Minute), Model: "model-alpha", TotalTokens: 100},
		{ConversationID: "c", StepIndex: 1, CreatedAt: now.Add(-40 * time.Minute), Model: "model-alpha", TotalTokens: 300},
		{ConversationID: "c", StepIndex: 2, CreatedAt: now.Add(-30 * time.Minute), Model: "model-beta", TotalTokens: 200},
	}); err != nil {
		t.Fatal(err)
	}
	res, err := query.Run(ctx, st, query.Options{Agg: "all", Window: time.Hour, Bucket: time.Hour, Metric: "total", PerModel: true, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Models) != 2 || len(res.ModelSeries) != 2 {
		t.Fatalf("PerModel must populate Models and ModelSeries: %+v / %+v", res.Models, res.ModelSeries)
	}
	var observed *query.BucketRow
	for i := range res.Buckets {
		if res.Buckets[i].Tokens != nil {
			observed = &res.Buckets[i]
		}
	}
	if observed == nil || *observed.TokensSum != 600 || *observed.TokensAvg != 200 || *observed.TokensMax != 300 || *observed.TokensMin != 100 {
		t.Fatalf("agg=all stats wrong: %+v", observed)
	}

	table := query.FormatTable(res)
	for _, want := range []string{"Sum", "Avg", "Max", "Min", "Events", "Models:", "\u25cf model-alpha", "\u25b2 model-beta", "By Model:", "600", "(67%)"} {
		if !strings.Contains(table, want) {
			t.Errorf("table missing %q:\n%s", want, table)
		}
	}
	if strings.Contains(table, "Usage Remaining") {
		t.Errorf("table must not contain Usage Remaining:\n%s", table)
	}

	csv := query.FormatCSV(res)
	lines := strings.Split(strings.TrimSpace(csv), "\n")
	wantHeader := "start,end,tokens,token_events,tokens_sum,tokens_avg,tokens_max,tokens_min,model:model-alpha,model:model-beta"
	if lines[0] != wantHeader {
		t.Errorf("CSV header = %q, want %q", lines[0], wantHeader)
	}
}
