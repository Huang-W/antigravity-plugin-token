package query

import (
	"math"
	"strings"
	"testing"
	"time"
)

func ptrF(v float64) *float64 { return &v }

func TestBuildStackedSeriesOrderingAndNonOverlap(t *testing.T) {
	// Include "other" with higher TotalTokens than model-c so we verify
	// strict descending sorting bottom-to-top without mutating the input slice.
	input := []ModelSeries{
		{Model: "model-a", TotalTokens: 400, Values: []*float64{ptrF(200), ptrF(200), nil}},
		{Model: "model-b", TotalTokens: 250, Values: []*float64{ptrF(100), ptrF(150), nil}},
		{Model: "model-c", TotalTokens: 50, Values: []*float64{ptrF(25), ptrF(25), nil}},
		{Model: "other", TotalTokens: 300, Values: []*float64{ptrF(150), ptrF(150), nil}},
	}

	const (
		numBuckets = 3
		plotWidth  = 12
		baseHeight = 12
	)
	ordered, data, height, upperBound, observed := buildStackedSeries(input, numBuckets, plotWidth, baseHeight)
	if observed != 8 {
		t.Fatalf("observed = %d, want 8", observed)
	}
	if len(ordered) != 4 {
		t.Fatalf("len(ordered) = %d, want 4", len(ordered))
	}

	wantOrder := []string{"model-a", "other", "model-b", "model-c"}
	for i, want := range wantOrder {
		if ordered[i].Model != want {
			t.Errorf("ordered[%d].Model = %q, want %q", i, ordered[i].Model, want)
		}
	}
	// Original input slice must remain unmutated.
	if input[1].Model != "model-b" || input[3].Model != "other" {
		t.Errorf("input slice was mutated: %+v", input)
	}

	rowStep := upperBound / float64(height)
	for x := 0; x < plotWidth; x++ {
		prevRow := -1
		for si := range ordered {
			v := data[si][x]
			if math.IsNaN(v) {
				if si == 0 {
					t.Errorf("bottom series must not be NaN at col %d", x)
				}
				continue
			}
			r := int(math.Round(v / rowStep))
			if r <= prevRow {
				t.Errorf("overlap/inversion at col %d series %d (%s): row %d <= prevRow %d", x, si, ordered[si].Model, r, prevRow)
			}
			prevRow = r
		}
	}

	// On the final column (bucket 2, all nil/0), upper layers should be NaN so they don't overwrite baseline.
	for si := 1; si < len(ordered); si++ {
		if !math.IsNaN(data[si][plotWidth-1]) {
			t.Errorf("expected NaN for zero-contribution upper layer %d at final col, got %v", si, data[si][plotWidth-1])
		}
	}
}

func TestBuildStackedSeriesEdgeCases(t *testing.T) {
	t.Run("single bucket", func(t *testing.T) {
		series := []ModelSeries{
			{Model: "m1", TotalTokens: 100, Values: []*float64{ptrF(100)}},
			{Model: "m2", TotalTokens: 50, Values: []*float64{ptrF(50)}},
		}
		ordered, data, height, upperBound, observed := buildStackedSeries(series, 1, 10, 12)
		if observed != 2 || len(ordered) != 2 || height < 12 || upperBound <= 0 {
			t.Fatalf("unexpected single-bucket result: len=%d height=%d upper=%v obs=%d", len(ordered), height, upperBound, observed)
		}
		if len(data[0]) != 10 || len(data[1]) != 10 {
			t.Fatalf("expected width 10, got %d and %d", len(data[0]), len(data[1]))
		}
	})

	t.Run("all zero observed", func(t *testing.T) {
		series := []ModelSeries{
			{Model: "m1", TotalTokens: 0, Values: []*float64{ptrF(0), ptrF(0)}},
			{Model: "m2", TotalTokens: 0, Values: []*float64{ptrF(0), ptrF(0)}},
		}
		_, data, _, upperBound, observed := buildStackedSeries(series, 2, 10, 12)
		if observed != 4 || upperBound != 1 {
			t.Fatalf("expected observed=4 upperBound=1, got %d / %v", observed, upperBound)
		}
		for x := 0; x < 10; x++ {
			if data[0][x] != 0 || !math.IsNaN(data[1][x]) {
				t.Fatalf("unexpected zero-window values at col %d: %v, %v", x, data[0][x], data[1][x])
			}
		}
	})

	t.Run("upper series all zero in plotted window", func(t *testing.T) {
		base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		day := 24 * time.Hour
		res := &Result{
			Window: "2d", Bucket: "1d", Agg: "sum", Metric: "total",
			Buckets: []BucketRow{
				{Start: base, End: base.Add(day), Tokens: ptrF(1000)},
				{Start: base.Add(day), End: base.Add(2 * day), Tokens: ptrF(500)},
			},
			ModelSeries: []ModelSeries{
				{Model: "m1", TotalTokens: 1500, Values: []*float64{ptrF(1000), ptrF(500)}},
				{Model: "m2", TotalTokens: 200, Values: []*float64{ptrF(0), ptrF(0)}},
			},
			TokenSplit: TokenSplit{TotalTokens: 1700, Steps: 2},
			NoColor:    true,
		}
		out := renderTokenModelGraph(res, false, 80, 18)
		if !strings.Contains(out, "m1") || !strings.Contains(out, "m2") {
			t.Errorf("expected both series in legend:\n%s", out)
		}
	})
}

func TestStackedGraphYAxisReflectsCombinedTotal(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	res := &Result{
		Window: "2d", Bucket: "1d", Agg: "sum", Metric: "total",
		Buckets: []BucketRow{
			{Start: base, End: base.Add(day), Tokens: ptrF(1000)},
			{Start: base.Add(day), End: base.Add(2 * day), Tokens: ptrF(500)},
		},
		ModelSeries: []ModelSeries{
			{Model: "claude-sonnet", TotalTokens: 900, Values: []*float64{ptrF(600), ptrF(300)}},
			{Model: "gemini-pro", TotalTokens: 600, Values: []*float64{ptrF(400), ptrF(200)}},
		},
		TokenSplit: TokenSplit{TotalTokens: 1500, Steps: 2},
		TokenSummary: Summary{
			ObservedBuckets: 2, TotalBuckets: 2,
			Sum: ptrF(1500), Avg: ptrF(750), Max: ptrF(1000), Min: ptrF(500),
		},
	}

	colored := FormatChart(res)
	if !strings.Contains(colored, "1.0K") && !strings.Contains(colored, "1K") {
		t.Errorf("expected stacked Y-axis to reach combined total (1.0K / 1K):\n%s", colored)
	}

	res.NoColor = true
	plain := FormatChart(res)
	if strings.Contains(plain, "\033[") {
		t.Errorf("NoColor chart must not contain ANSI escape sequences:\n%s", plain)
	}
}

func TestStackedSeriesVerticalSeparationAtTallHeight(t *testing.T) {
	input := []ModelSeries{
		{Model: "m1", TotalTokens: 400, Values: []*float64{ptrF(200), ptrF(200)}},
		{Model: "m2", TotalTokens: 300, Values: []*float64{ptrF(150), ptrF(150)}},
		{Model: "m3", TotalTokens: 200, Values: []*float64{ptrF(100), ptrF(100)}},
		{Model: "m4", TotalTokens: 100, Values: []*float64{ptrF(50), ptrF(50)}},
	}

	ordered, data, height, upperBound, _ := buildStackedSeries(input, 2, 20, 24)
	if height < 24 {
		t.Fatalf("expected height >= 24, got %d", height)
	}
	rowStep := upperBound / float64(height)
	for x := 0; x < 20; x++ {
		prevRow := -1
		for si := range ordered {
			r := int(math.Round(data[si][x] / rowStep))
			if prevRow >= 0 && r < prevRow+2 {
				t.Errorf("col %d series %d (%s): row %d < prevRow+2 (%d)", x, si, ordered[si].Model, r, prevRow+2)
			}
			prevRow = r
		}
	}
}

func TestChartScalesAndAlignsToWidth(t *testing.T) {
	base := time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	buckets := make([]BucketRow, 14)
	m1Vals := make([]*float64, 14)
	m2Vals := make([]*float64, 14)
	m3Vals := make([]*float64, 14)
	for i := 0; i < 14; i++ {
		v1 := float64((i + 1) * 1_000_000)
		v2 := float64((i + 1) * 600_000)
		v3 := float64((i + 1) * 300_000)
		tot := v1 + v2 + v3
		buckets[i] = BucketRow{Start: base.Add(time.Duration(i) * day), End: base.Add(time.Duration(i+1) * day), Tokens: &tot, TokenEvents: 3}
		m1Vals[i] = &v1
		m2Vals[i] = &v2
		m3Vals[i] = &v3
	}

	makeRes := func(width int) *Result {
		return &Result{
			Window: "14d", Bucket: "1d", Agg: "sum", Metric: "total",
			Buckets: buckets,
			ModelSeries: []ModelSeries{
				{Model: "gemini-4-neon-medium", TotalTokens: 105_000_000, Values: m1Vals},
				{Model: "claude-sonnet-5-5-medium", TotalTokens: 63_000_000, Values: m2Vals},
				{Model: "other", TotalTokens: 31_500_000, Values: m3Vals},
			},
			Models: []ModelBreakdown{
				{Model: "gemini-4-neon-medium", Steps: 14, InputTokens: 20_000_000, CacheReadTokens: 80_000_000, OutputTokens: 5_000_000, TotalTokens: 105_000_000},
				{Model: "claude-sonnet-5-5-medium", Steps: 14, InputTokens: 10_000_000, CacheReadTokens: 50_000_000, OutputTokens: 3_000_000, TotalTokens: 63_000_000},
				{Model: "other", Steps: 14, InputTokens: 5_000_000, CacheReadTokens: 25_000_000, OutputTokens: 1_500_000, TotalTokens: 31_500_000},
			},
			TokenSplit:   TokenSplit{InputTokens: 35_000_000, CacheReadTokens: 155_000_000, OutputTokens: 9_500_000, TotalTokens: 199_500_000, Steps: 42},
			TokenSummary: Summary{ObservedBuckets: 14, TotalBuckets: 14, Sum: ptrF(199_500_000), Avg: ptrF(14_250_000), Max: ptrF(26_600_000), Min: ptrF(1_900_000)},
			NoColor:      true,
			Width:        width,
		}
	}

	out84 := FormatChart(makeRes(84))
	out120 := FormatChart(makeRes(120))

	findLine := func(out string, pred func(string) bool) string {
		for _, line := range strings.Split(out, "\n") {
			if pred(line) {
				return line
			}
		}
		return ""
	}

	bar84 := findLine(out84, func(s string) bool { return strings.Contains(s, "███") })
	bar120 := findLine(out120, func(s string) bool { return strings.Contains(s, "███") })
	if runeLen(bar84) != 84 {
		t.Errorf("width=84 stacked bar rune width = %d, want 84", runeLen(bar84))
	}
	if runeLen(bar120) != 120 {
		t.Errorf("width=120 stacked bar rune width = %d, want 120", runeLen(bar120))
	}

	bdSep120 := findLine(out120, func(s string) bool { return strings.Contains(s, "─┼─") })
	if runeLen(bdSep120) != 120 {
		t.Errorf("width=120 breakdown table separator rune width = %d, want 120", runeLen(bdSep120))
	}

	bmSep84 := findLine(out84, func(s string) bool { return strings.Contains(s, "-+-") })
	bmSep120 := findLine(out120, func(s string) bool { return strings.Contains(s, "-+-") })
	if runeLen(bmSep84) != 84 {
		t.Errorf("width=84 By Model separator rune width = %d, want 84", runeLen(bmSep84))
	}
	if runeLen(bmSep120) != 120 {
		t.Errorf("width=120 By Model separator rune width = %d, want 120", runeLen(bmSep120))
	}

	xAxis84 := findLine(out84, func(s string) bool { return strings.Contains(s, "└") })
	xAxis120 := findLine(out120, func(s string) bool { return strings.Contains(s, "└") })
	if runeLen(xAxis120) <= runeLen(xAxis84) {
		t.Errorf("expected width=120 X-axis (%d) > width=84 X-axis (%d)", runeLen(xAxis120), runeLen(xAxis84))
	}
	if runeLen(xAxis84) > 84 {
		t.Errorf("width=84 X-axis (%d) exceeds 84", runeLen(xAxis84))
	}
	if runeLen(xAxis120) > 120 {
		t.Errorf("width=120 X-axis (%d) exceeds 120", runeLen(xAxis120))
	}

	// COLUMNS env var controls auto-detected width when Width == 0.
	t.Setenv("COLUMNS", "110")
	outEnv := FormatChart(makeRes(0))
	barEnv := findLine(outEnv, func(s string) bool { return strings.Contains(s, "███") })
	if want := 110 - terminalHorizontalMargin; runeLen(barEnv) != want {
		t.Errorf("COLUMNS=110 stacked bar rune width = %d, want %d", runeLen(barEnv), want)
	}
}
