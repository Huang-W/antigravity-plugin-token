package query_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Huang-W/antigravity-plugin-token/internal/query"
	"github.com/Huang-W/antigravity-plugin-token/internal/schema"
	"github.com/Huang-W/antigravity-plugin-token/internal/store"
)

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := store.Open(dbPath, false)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() {
		_ = st.Close()
	})
	return st
}

func ptrFloat(v float64) *float64 {
	return &v
}

func TestParseDurationExt(t *testing.T) {
	tests := []struct {
		input   string
		want    time.Duration
		wantErr bool
	}{
		{input: "all", want: 0},
		{input: "ALL", want: 0},
		{input: "30m", want: 30 * time.Minute},
		{input: "1h", want: time.Hour},
		{input: "24h", want: 24 * time.Hour},
		{input: "7d", want: 7 * 24 * time.Hour},
		{input: "30d", want: 30 * 24 * time.Hour},
		{input: "2w", want: 14 * 24 * time.Hour},
		{input: "3mo", want: 90 * 24 * time.Hour},
		{input: "1w2d12h", want: (9*24 + 12) * time.Hour},
		{input: "", wantErr: true},
		{input: "0", wantErr: true},
		{input: "-1h", wantErr: true},
		{input: "7x", wantErr: true},
		{input: "abc", wantErr: true},
	}

	for _, tc := range tests {
		got, err := query.ParseDurationExt(tc.input)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParseDurationExt(%q) expected error, got %v", tc.input, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseDurationExt(%q) unexpected error: %v", tc.input, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseDurationExt(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

func TestAutoBucket(t *testing.T) {
	tests := []struct {
		window time.Duration
		want   time.Duration
	}{
		{window: 30 * time.Minute, want: 15 * time.Minute},
		{window: 2 * time.Hour, want: 15 * time.Minute},
		{window: 3 * time.Hour, want: time.Hour},
		{window: 24 * time.Hour, want: time.Hour},
		{window: 48 * time.Hour, want: time.Hour},
		{window: 7 * 24 * time.Hour, want: 24 * time.Hour},
		{window: 14 * 24 * time.Hour, want: 24 * time.Hour},
		{window: 30 * 24 * time.Hour, want: 24 * time.Hour},
		{window: 90 * 24 * time.Hour, want: 24 * time.Hour},
		{window: 91 * 24 * time.Hour, want: 7 * 24 * time.Hour},
	}

	for _, tc := range tests {
		got := query.AutoBucket(tc.window)
		if got != tc.want {
			t.Errorf("AutoBucket(%v) = %v, want %v", tc.window, got, tc.want)
		}
	}
}

func TestRunContiguousBucketsAndExplicitNullGaps(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	// Insert token events only in bucket 0 (08:00-09:00) and bucket 2 (10:00-11:00).
	// Buckets 1 (09:00-10:00) and 3 (11:00-12:00) represent downtime where agy/plugin wasn't running.
	if _, err := st.InsertTokenEvents(ctx, []schema.TokenEvent{
		{
			ConversationID: "conv-1",
			StepIndex:      0,
			CreatedAt:      now.Add(-3*time.Hour - 45*time.Minute), // 08:15
			Model:          "claude-sonnet-4",
			InputTokens:    100,
			OutputTokens:   50,
			TotalTokens:    150,
		},
		{
			ConversationID: "conv-1",
			StepIndex:      1,
			CreatedAt:      now.Add(-3*time.Hour - 15*time.Minute), // 08:45
			Model:          "claude-sonnet-4",
			InputTokens:    200,
			OutputTokens:   50,
			TotalTokens:    250,
		},
		{
			ConversationID: "conv-2",
			StepIndex:      0,
			CreatedAt:      now.Add(-1*time.Hour - 30*time.Minute), // 10:30
			Model:          "claude-sonnet-4",
			InputTokens:    500,
			OutputTokens:   100,
			TotalTokens:    600,
		},
	}); err != nil {
		t.Fatalf("insert token events: %v", err)
	}

	res, err := query.Run(ctx, st, query.Options{
		Agg:    "sum",
		Window: 4 * time.Hour,
		Bucket: time.Hour,
		Metric: "total",
		Now:    now,
	})
	if err != nil {
		t.Fatalf("query.Run: %v", err)
	}

	if len(res.Buckets) != 4 {
		t.Fatalf("len(Buckets) = %d, want 4", len(res.Buckets))
	}

	// Bucket 0: 400 tokens
	if res.Buckets[0].Tokens == nil || *res.Buckets[0].Tokens != 400 {
		t.Errorf("bucket[0].Tokens = %v, want 400", res.Buckets[0].Tokens)
	}
	if res.Buckets[0].TokenEvents != 2 {
		t.Errorf("bucket[0].TokenEvents = %d, want 2", res.Buckets[0].TokenEvents)
	}

	// Bucket 1: nil tokens
	if res.Buckets[1].Tokens != nil {
		t.Errorf("bucket[1].Tokens = %v, want nil", *res.Buckets[1].Tokens)
	}

	// Bucket 2: 600 tokens
	if res.Buckets[2].Tokens == nil || *res.Buckets[2].Tokens != 600 {
		t.Errorf("bucket[2].Tokens = %v, want 600", res.Buckets[2].Tokens)
	}

	// Bucket 3: nil tokens
	if res.Buckets[3].Tokens != nil {
		t.Errorf("bucket[3].Tokens = %v, want nil", *res.Buckets[3].Tokens)
	}

	// Summary stats must be computed across observed (non-null) buckets only.
	if res.TokenSummary.ObservedBuckets != 2 || res.TokenSummary.TotalBuckets != 4 {
		t.Errorf("TokenSummary counts = %d/%d, want 2/4", res.TokenSummary.ObservedBuckets, res.TokenSummary.TotalBuckets)
	}
	if res.TokenSummary.Sum == nil || *res.TokenSummary.Sum != 1000 {
		t.Errorf("TokenSummary.Sum = %v, want 1000", res.TokenSummary.Sum)
	}
	if res.TokenSummary.Avg == nil || *res.TokenSummary.Avg != 500 {
		t.Errorf("TokenSummary.Avg = %v, want 500 (observed-only average)", res.TokenSummary.Avg)
	}
	if res.TokenSummary.Min == nil || *res.TokenSummary.Min != 400 {
		t.Errorf("TokenSummary.Min = %v, want 400 (not 0)", res.TokenSummary.Min)
	}
	if res.TokenSummary.Max == nil || *res.TokenSummary.Max != 600 {
		t.Errorf("TokenSummary.Max = %v, want 600", res.TokenSummary.Max)
	}

	// Verify explicit JSON null serialization.
	jsonOut, err := query.FormatJSON(res)
	if err != nil {
		t.Fatalf("FormatJSON: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil {
		t.Fatalf("unmarshal jsonOut: %v", err)
	}
	rawBuckets, ok := decoded["buckets"].([]any)
	if !ok || len(rawBuckets) != 4 {
		t.Fatalf("decoded buckets = %v", decoded["buckets"])
	}
	b1 := rawBuckets[1].(map[string]any)
	if val, exists := b1["tokens"]; !exists || val != nil {
		t.Errorf("bucket[1] JSON tokens = (%v, exists=%v), want explicit null", val, exists)
	}

	// Verify table output explicitly marks missing intervals with —.
	tableOut := query.FormatTable(res)
	if !strings.Contains(tableOut, "—") {
		t.Errorf("table output missing '—' null marker:\n%s", tableOut)
	}
	if !strings.Contains(tableOut, "2/4 buckets observed") {
		t.Errorf("table output missing observed bucket summary:\n%s", tableOut)
	}
}

func TestRunEmptyWindowSerializesNullSummaries(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	res, err := query.Run(ctx, st, query.Options{
		Agg:    "sum",
		Window: 2 * time.Hour,
		Bucket: time.Hour,
		Metric: "total",
		Now:    now,
	})
	if err != nil {
		t.Fatalf("query.Run: %v", err)
	}
	if res.TokenSummary.ObservedBuckets != 0 || res.TokenSummary.TotalBuckets != 2 {
		t.Fatalf("unexpected counts: %+v", res.TokenSummary)
	}
	if res.TokenSummary.Sum != nil || res.TokenSummary.Avg != nil || res.TokenSummary.Max != nil || res.TokenSummary.Min != nil {
		t.Fatalf("expected nil summary pointers for empty window, got %+v", res.TokenSummary)
	}

	jsonOut, err := query.FormatJSON(res)
	if err != nil {
		t.Fatalf("FormatJSON: %v", err)
	}
	if !strings.Contains(jsonOut, `"sum": null`) || !strings.Contains(jsonOut, `"avg": null`) {
		t.Errorf("expected explicit null summary fields in JSON:\n%s", jsonOut)
	}
	tableOut := query.FormatTable(res)
	if !strings.Contains(tableOut, "Tokens: sum=null avg=null max=null min=null (0/2 buckets observed)") {
		t.Errorf("unexpected empty table footer:\n%s", tableOut)
	}
}

func TestRunAggregationsAndMetrics(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	if _, err := st.InsertTokenEvents(ctx, []schema.TokenEvent{
		{
			ConversationID:  "c1",
			StepIndex:       0,
			CreatedAt:       now.Add(-50 * time.Minute),
			Model:           "model-a",
			InputTokens:     100,
			CacheReadTokens: 50,
			OutputTokens:    20,
			TotalTokens:     170,
		},
		{
			ConversationID:  "c1",
			StepIndex:       1,
			CreatedAt:       now.Add(-30 * time.Minute),
			Model:           "model-a",
			InputTokens:     200,
			CacheReadTokens: 100,
			OutputTokens:    40,
			TotalTokens:     340,
		},
		{
			ConversationID:  "c1",
			StepIndex:       2,
			CreatedAt:       now.Add(-10 * time.Minute),
			Model:           "model-a",
			InputTokens:     300,
			CacheReadTokens: 150,
			OutputTokens:    60,
			TotalTokens:     510,
		},
	}); err != nil {
		t.Fatalf("insert token events: %v", err)
	}

	aggCases := []struct {
		agg        string
		wantTokens float64
	}{
		{agg: "sum", wantTokens: 1020},
		{agg: "all", wantTokens: 1020},
		{agg: "avg", wantTokens: 340},
		{agg: "max", wantTokens: 510},
		{agg: "min", wantTokens: 170},
	}

	for _, tc := range aggCases {
		res, err := query.Run(ctx, st, query.Options{
			Agg:    tc.agg,
			Window: time.Hour,
			Bucket: time.Hour,
			Metric: "total",
			Now:    now,
		})
		if err != nil {
			t.Fatalf("Run(agg=%s): %v", tc.agg, err)
		}
		if len(res.Buckets) != 1 {
			t.Fatalf("Run(agg=%s) len(Buckets) = %d, want 1", tc.agg, len(res.Buckets))
		}
		if res.Buckets[0].Tokens == nil || *res.Buckets[0].Tokens != tc.wantTokens {
			t.Errorf("agg=%s tokens = %v, want %v", tc.agg, res.Buckets[0].Tokens, tc.wantTokens)
		}
	}

	metricCases := []struct {
		metric string
		want   float64
	}{
		{metric: "total", want: 1020},
		{metric: "input", want: 600},
		{metric: "output", want: 120},
		{metric: "cache_read", want: 300},
	}

	for _, tc := range metricCases {
		res, err := query.Run(ctx, st, query.Options{
			Agg:    "sum",
			Window: time.Hour,
			Bucket: time.Hour,
			Metric: tc.metric,
			Now:    now,
		})
		if err != nil {
			t.Fatalf("Run(metric=%s): %v", tc.metric, err)
		}
		if res.Buckets[0].Tokens == nil || *res.Buckets[0].Tokens != tc.want {
			t.Errorf("metric=%s tokens = %v, want %v", tc.metric, res.Buckets[0].Tokens, tc.want)
		}
	}
}

func TestRunByModelAndModelFilter(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	if _, err := st.InsertTokenEvents(ctx, []schema.TokenEvent{
		{
			ConversationID:  "c1",
			StepIndex:       0,
			CreatedAt:       now.Add(-40 * time.Minute),
			Model:           "claude-sonnet-4",
			InputTokens:     200,
			CacheReadTokens: 50,
			OutputTokens:    50,
			TotalTokens:     300,
		},
		{
			ConversationID:  "c1",
			StepIndex:       1,
			CreatedAt:       now.Add(-20 * time.Minute),
			Model:           "claude-sonnet-4",
			InputTokens:     100,
			CacheReadTokens: 50,
			OutputTokens:    50,
			TotalTokens:     200,
		},
		{
			ConversationID:  "c2",
			StepIndex:       0,
			CreatedAt:       now.Add(-15 * time.Minute),
			Model:           "gemini-2.5-pro",
			InputTokens:     700,
			CacheReadTokens: 100,
			OutputTokens:    100,
			TotalTokens:     900,
		},
	}); err != nil {
		t.Fatalf("insert token events: %v", err)
	}

	res, err := query.Run(ctx, st, query.Options{
		Agg:     "sum",
		Window:  time.Hour,
		Bucket:  time.Hour,
		Metric:  "total",
		ByModel: true,
		Now:     now,
	})
	if err != nil {
		t.Fatalf("Run byModel: %v", err)
	}
	if len(res.Models) != 2 {
		t.Fatalf("len(Models) = %d, want 2", len(res.Models))
	}
	if res.Models[0].Model != "gemini-2.5-pro" || res.Models[0].TotalTokens != 900 || res.Models[0].Steps != 1 {
		t.Errorf("Models[0] = %+v, want gemini-2.5-pro with 900 total / 1 step", res.Models[0])
	}
	if res.Models[1].Model != "claude-sonnet-4" || res.Models[1].TotalTokens != 500 || res.Models[1].Steps != 2 {
		t.Errorf("Models[1] = %+v, want claude-sonnet-4 with 500 total / 2 steps", res.Models[1])
	}

	table := query.FormatTable(res)
	if !strings.Contains(table, "By Model:") || !strings.Contains(table, "gemini-2.5-pro") {
		t.Errorf("table missing By Model section:\n%s", table)
	}

	filtered, err := query.Run(ctx, st, query.Options{
		Agg:         "sum",
		Window:      time.Hour,
		Bucket:      time.Hour,
		Metric:      "total",
		ModelFilter: "claude",
		ByModel:     true,
		Now:         now,
	})
	if err != nil {
		t.Fatalf("Run modelFilter: %v", err)
	}
	if len(filtered.Models) != 1 || filtered.Models[0].Model != "claude-sonnet-4" {
		t.Errorf("filtered Models = %+v, want only claude-sonnet-4", filtered.Models)
	}
	if filtered.Buckets[0].Tokens == nil || *filtered.Buckets[0].Tokens != 500 {
		t.Errorf("filtered Tokens = %v, want 500", filtered.Buckets[0].Tokens)
	}
}

func TestRunWindowAll(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	// Empty DB with window=all -> 0 buckets, nil summaries.
	emptyRes, err := query.Run(ctx, st, query.Options{
		Agg:    "sum",
		Window: 0,
		Bucket: 0,
		Metric: "total",
		Now:    now,
	})
	if err != nil {
		t.Fatalf("Run empty all: %v", err)
	}
	if emptyRes.Window != "all" || len(emptyRes.Buckets) != 0 {
		t.Errorf("empty all result = %+v, want window=all and 0 buckets", emptyRes)
	}

	if _, err := st.InsertTokenEvents(ctx, []schema.TokenEvent{
		{
			ConversationID: "c1",
			StepIndex:      0,
			CreatedAt:      now.Add(-2*time.Hour - 30*time.Minute),
			Model:          "claude-sonnet-4",
			TotalTokens:    120,
		},
		{
			ConversationID: "c1",
			StepIndex:      1,
			CreatedAt:      now.Add(-10 * time.Minute),
			Model:          "claude-sonnet-4",
			TotalTokens:    80,
		},
	}); err != nil {
		t.Fatalf("insert token events: %v", err)
	}

	res, err := query.Run(ctx, st, query.Options{
		Agg:    "sum",
		Window: 0,
		Bucket: time.Hour,
		Metric: "total",
		Now:    now,
	})
	if err != nil {
		t.Fatalf("Run window=all: %v", err)
	}
	if res.Window != "all" {
		t.Errorf("Window = %q, want all", res.Window)
	}
	if len(res.Buckets) != 3 {
		t.Fatalf("len(Buckets) = %d, want 3", len(res.Buckets))
	}
	if res.TokenSummary.Sum == nil || *res.TokenSummary.Sum != 200 {
		t.Errorf("TokenSummary.Sum = %v, want 200", res.TokenSummary.Sum)
	}
}

func TestFormatChartWithNullGaps(t *testing.T) {
	if got := query.FormatChart(nil); got != "" {
		t.Fatalf("FormatChart(nil) = %q, want empty string", got)
	}

	base := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	res := &query.Result{
		Window: "7d",
		Bucket: "1d",
		Agg:    "sum",
		Metric: "total",
		Buckets: []query.BucketRow{
			{Start: base, End: base.Add(day), Tokens: ptrFloat(40700000), TokenEvents: 12},
			{Start: base.Add(1 * day), End: base.Add(2 * day), Tokens: nil, TokenEvents: 0},
			{Start: base.Add(2 * day), End: base.Add(3 * day), Tokens: ptrFloat(81400000), TokenEvents: 25},
			{Start: base.Add(3 * day), End: base.Add(4 * day), Tokens: ptrFloat(20350000), TokenEvents: 6},
			{Start: base.Add(4 * day), End: base.Add(5 * day), Tokens: nil, TokenEvents: 0},
			{Start: base.Add(5 * day), End: base.Add(6 * day), Tokens: ptrFloat(61050000), TokenEvents: 18},
			{Start: base.Add(6 * day), End: base.Add(7 * day), Tokens: ptrFloat(5087500), TokenEvents: 2},
		},
		TokenSummary: query.Summary{
			ObservedBuckets: 5,
			TotalBuckets:    7,
			Sum:             ptrFloat(208587500),
			Avg:             ptrFloat(41717500),
			Max:             ptrFloat(81400000),
			Min:             ptrFloat(5087500),
		},
		Models: []query.ModelBreakdown{
			{
				Model:           "claude-sonnet-4",
				InputTokens:     150000000,
				CacheReadTokens: 40000000,
				OutputTokens:    18587500,
				TotalTokens:     208587500,
				Steps:           63,
			},
		},
		NoColor: true,
		Width:   100,
	}

	out := query.FormatChart(res)

	requiredSubstrings := []string{
		"Window: 7d | Bucket: 1d",
		"Tokens by Type (sum)",
		"M ┤",
		"2026-11-27",
		"2026-12-03",
		"Tokens: sum=208.6M avg=41.7M max=81.4M min=5.1M (5/7 buckets)",
		"By Model:",
		"claude-sonnet-4",
	}
	for _, want := range requiredSubstrings {
		if !strings.Contains(out, want) {
			t.Errorf("chart output missing %q:\n%s", want, out)
		}
	}
}

func assertGapColumnsBlank(t *testing.T, lines []string, headerPrefix, basePrefix string, prefixRunes, colWidth int, nullBuckets []int) {
	t.Helper()
	inPanel := false
	hasMarker := false
	for _, line := range lines {
		if strings.HasPrefix(line, headerPrefix) {
			inPanel = true
			continue
		}
		if !inPanel {
			continue
		}
		if strings.HasPrefix(line, basePrefix) {
			break
		}
		if strings.ContainsRune(line, '█') || strings.ContainsRune(line, '●') {
			hasMarker = true
		}
		runes := []rune(line)
		for _, bIdx := range nullBuckets {
			start := prefixRunes + bIdx*colWidth
			for offset := 0; offset < colWidth; offset++ {
				pos := start + offset
				if pos < len(runes) && runes[pos] != ' ' {
					t.Errorf("panel %q drew %q at null bucket %d (pos %d) in line %q", headerPrefix, runes[pos], bIdx, pos, line)
				}
			}
		}
	}
	if !hasMarker {
		t.Errorf("panel %q missing '●' data-point marker", headerPrefix)
	}
}

func TestQueryAndFormatChartPerModel(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	t.Run("per_model_false_leaves_series_empty", func(t *testing.T) {
		st := openTestStore(t)
		if _, err := st.InsertTokenEvents(ctx, []schema.TokenEvent{
			{
				ConversationID: "c1",
				StepIndex:      0,
				CreatedAt:      now.Add(-3*time.Hour - 30*time.Minute),
				Model:          "model-alpha",
				TotalTokens:    300,
			},
			{
				ConversationID: "c2",
				StepIndex:      0,
				CreatedAt:      now.Add(-30 * time.Minute),
				Model:          "model-beta",
				TotalTokens:    200,
			},
		}); err != nil {
			t.Fatalf("insert token events: %v", err)
		}

		res, err := query.Run(ctx, st, query.Options{
			Agg:      "sum",
			Window:   4 * time.Hour,
			Bucket:   time.Hour,
			Metric:   "total",
			PerModel: false,
			Now:      now,
		})
		if err != nil {
			t.Fatalf("query.Run: %v", err)
		}
		if len(res.ModelSeries) != 2 {
			t.Errorf("len(ModelSeries) = %d, want 2 (always populated for stacked bars)", len(res.ModelSeries))
		}
	})

	t.Run("per_model_true_plots_distinct_markers_and_gaps", func(t *testing.T) {
		st := openTestStore(t)
		// Buckets: [0]=08:00-09:00, [1]=09:00-10:00 (all nil gap), [2]=10:00-11:00, [3]=11:00-12:00
		if _, err := st.InsertTokenEvents(ctx, []schema.TokenEvent{
			{ConversationID: "a", StepIndex: 0, CreatedAt: now.Add(-3*time.Hour - 45*time.Minute), Model: "model-alpha", TotalTokens: 600},
			{ConversationID: "a", StepIndex: 1, CreatedAt: now.Add(-1*time.Hour - 45*time.Minute), Model: "model-alpha", TotalTokens: 300},
			{ConversationID: "a", StepIndex: 2, CreatedAt: now.Add(-45 * time.Minute), Model: "model-alpha", TotalTokens: 100},
			{ConversationID: "b", StepIndex: 0, CreatedAt: now.Add(-1*time.Hour - 30*time.Minute), Model: "model-beta", TotalTokens: 500},
			{ConversationID: "b", StepIndex: 1, CreatedAt: now.Add(-30 * time.Minute), Model: "model-beta", TotalTokens: 200},
			{ConversationID: "g", StepIndex: 0, CreatedAt: now.Add(-3*time.Hour - 15*time.Minute), Model: "model-gamma", TotalTokens: 200},
		}); err != nil {
			t.Fatalf("insert token events: %v", err)
		}

		res, err := query.Run(ctx, st, query.Options{
			Agg:      "sum",
			Window:   4 * time.Hour,
			Bucket:   time.Hour,
			Metric:   "total",
			PerModel: true,
			Now:      now,
		})
		if err != nil {
			t.Fatalf("query.Run: %v", err)
		}

		if len(res.ModelSeries) != 3 {
			t.Fatalf("len(ModelSeries) = %d, want 3", len(res.ModelSeries))
		}

		// Verify sorting by TotalTokens descending and explicit nil gaps per model.
		if res.ModelSeries[0].Model != "model-alpha" || res.ModelSeries[0].TotalTokens != 1000 {
			t.Errorf("ModelSeries[0] = %+v, want model-alpha (1000)", res.ModelSeries[0])
		}
		if res.ModelSeries[1].Model != "model-beta" || res.ModelSeries[1].TotalTokens != 700 {
			t.Errorf("ModelSeries[1] = %+v, want model-beta (700)", res.ModelSeries[1])
		}
		if res.ModelSeries[2].Model != "model-gamma" || res.ModelSeries[2].TotalTokens != 200 {
			t.Errorf("ModelSeries[2] = %+v, want model-gamma (200)", res.ModelSeries[2])
		}

		wantAlpha := []*float64{ptrFloat(600), nil, ptrFloat(300), ptrFloat(100)}
		wantBeta := []*float64{nil, nil, ptrFloat(500), ptrFloat(200)}
		wantGamma := []*float64{ptrFloat(200), nil, nil, nil}
		assertFloatPtrSliceEqual(t, "model-alpha", res.ModelSeries[0].Values, wantAlpha)
		assertFloatPtrSliceEqual(t, "model-beta", res.ModelSeries[1].Values, wantBeta)
		assertFloatPtrSliceEqual(t, "model-gamma", res.ModelSeries[2].Values, wantGamma)

		res.NoColor = true
		chartOut := query.FormatChart(res)
		for _, want := range []string{"Tokens by Type (sum)", "By Model:", "model-alpha", "model-beta", "model-gamma"} {
			if !strings.Contains(chartOut, want) {
				t.Errorf("per-model chart output missing %q:\n%s", want, chartOut)
			}
		}
		tableOut := query.FormatTable(res)
		for _, want := range []string{
			"● model-alpha (1.0K, 53%)",
			"▲ model-beta (700, 37%)",
			"◆ model-gamma (200, 11%)",
			"By Model:",
		} {
			if !strings.Contains(tableOut, want) {
				t.Errorf("per-model table output missing %q:\n%s", want, tableOut)
			}
		}
	})

	t.Run("per_model_caps_at_top3_plus_other", func(t *testing.T) {
		st := openTestStore(t)
		events := []schema.TokenEvent{
			{ConversationID: "m", StepIndex: 1, CreatedAt: now.Add(-90 * time.Minute), Model: "m1", TotalTokens: 8000},
			{ConversationID: "m", StepIndex: 2, CreatedAt: now.Add(-90 * time.Minute), Model: "m2", TotalTokens: 7000},
			{ConversationID: "m", StepIndex: 3, CreatedAt: now.Add(-30 * time.Minute), Model: "m3", TotalTokens: 6000},
			{ConversationID: "m", StepIndex: 4, CreatedAt: now.Add(-30 * time.Minute), Model: "m4", TotalTokens: 5000},
			{ConversationID: "m", StepIndex: 5, CreatedAt: now.Add(-90 * time.Minute), Model: "m5", TotalTokens: 4000},
			{ConversationID: "m", StepIndex: 6, CreatedAt: now.Add(-90 * time.Minute), Model: "m6", TotalTokens: 3000},
			{ConversationID: "m", StepIndex: 7, CreatedAt: now.Add(-90 * time.Minute), Model: "m7", TotalTokens: 2000},
			{ConversationID: "m", StepIndex: 8, CreatedAt: now.Add(-30 * time.Minute), Model: "m8", TotalTokens: 1000},
		}
		if _, err := st.InsertTokenEvents(ctx, events); err != nil {
			t.Fatalf("insert token events: %v", err)
		}

		res, err := query.Run(ctx, st, query.Options{
			Agg:      "sum",
			Window:   2 * time.Hour,
			Bucket:   time.Hour,
			Metric:   "total",
			PerModel: true,
			Now:      now,
		})
		if err != nil {
			t.Fatalf("query.Run: %v", err)
		}

		if len(res.ModelSeries) != 4 {
			t.Fatalf("len(ModelSeries) = %d, want 4 (top 3 + other)", len(res.ModelSeries))
		}
		wantOrder := []string{"m1", "m2", "m3", "other"}
		for i, wantModel := range wantOrder {
			if res.ModelSeries[i].Model != wantModel {
				t.Errorf("ModelSeries[%d].Model = %q, want %q", i, res.ModelSeries[i].Model, wantModel)
			}
		}
		if res.ModelSeries[3].TotalTokens != 15000 {
			t.Errorf("other TotalTokens = %d, want 15000", res.ModelSeries[3].TotalTokens)
		}
		assertFloatPtrSliceEqual(t, "other", res.ModelSeries[3].Values, []*float64{ptrFloat(9000), ptrFloat(6000)})

		res.NoColor = true
		chartOut := query.FormatChart(res)
		if !strings.Contains(chartOut, "By Model:") {
			t.Errorf("chart missing By Model section:\n%s", chartOut)
		}
		tableOut := query.FormatTable(res)
		for _, wantItem := range []string{"m1 (8.0K, 22%)", "m2 (7.0K, 19%)", "m3 (6.0K, 17%)", "other (15.0K, 42%)"} {
			if !strings.Contains(tableOut, wantItem) {
				t.Errorf("table missing capped Models legend item %q:\n%s", wantItem, tableOut)
			}
		}
	})
}

func assertFloatPtrSliceEqual(t *testing.T, label string, got, want []*float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s len = %d, want %d", label, len(got), len(want))
	}
	for i := range want {
		switch {
		case want[i] == nil && got[i] != nil:
			t.Errorf("%s[%d] = %v, want nil", label, i, *got[i])
		case want[i] != nil && got[i] == nil:
			t.Errorf("%s[%d] = nil, want %v", label, i, *want[i])
		case want[i] != nil && got[i] != nil && *got[i] != *want[i]:
			t.Errorf("%s[%d] = %v, want %v", label, i, *got[i], *want[i])
		}
	}
}

func TestFormatCSVWithNullGaps(t *testing.T) {
	if got := query.FormatCSV(nil); got != "" {
		t.Fatalf("FormatCSV(nil) = %q, want empty string", got)
	}

	base := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	res := &query.Result{
		Buckets: []query.BucketRow{
			{Start: base, End: base.Add(time.Hour), Tokens: ptrFloat(400), TokenEvents: 2},
			{Start: base.Add(1 * time.Hour), End: base.Add(2 * time.Hour), Tokens: nil, TokenEvents: 0},
			{Start: base.Add(2 * time.Hour), End: base.Add(3 * time.Hour), Tokens: ptrFloat(600), TokenEvents: 1},
			{Start: base.Add(3 * time.Hour), End: base.Add(4 * time.Hour), Tokens: nil, TokenEvents: 0},
		},
	}

	got := query.FormatCSV(res)
	want := strings.Join([]string{
		"start,end,tokens,token_events",
		"2026-12-03T08:00:00Z,2026-12-03T09:00:00Z,400,2",
		"2026-12-03T09:00:00Z,2026-12-03T10:00:00Z,null,0",
		"2026-12-03T10:00:00Z,2026-12-03T11:00:00Z,600,1",
		"2026-12-03T11:00:00Z,2026-12-03T12:00:00Z,null,0",
		"",
	}, "\n")

	if got != want {
		t.Errorf("FormatCSV mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}
