package query

import (
	"strings"
	"testing"
	"time"
)

func ptrF(v float64) *float64 { return &v }

func TestAllocateSubHeights(t *testing.T) {
	// Tiny non-zero layers get at least 1 eighth when totalSub >= 3.
	subs := allocateSubHeights([3]float64{990, 9, 1}, 40)
	if subs[0]+subs[1]+subs[2] != 40 {
		t.Fatalf("sum = %d, want 40", subs[0]+subs[1]+subs[2])
	}
	if subs[1] < 1 || subs[2] < 1 {
		t.Errorf("expected tiny non-zero layers >= 1 eighth: %v", subs)
	}
	if subs[0] <= subs[1] || subs[1] < subs[2] {
		t.Errorf("unexpected ordering of sub-heights: %v", subs)
	}

	// Zero-value layers get 0.
	subs2 := allocateSubHeights([3]float64{500, 0, 500}, 16)
	if subs2[1] != 0 || subs2[0] != 8 || subs2[2] != 8 {
		t.Errorf("subs2 = %v, want [8 0 8]", subs2)
	}
}

func TestTokenTypeBarChartEdgeCases(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	day := 24 * time.Hour

	t.Run("empty buckets", func(t *testing.T) {
		res := &Result{Window: "2d", Bucket: "1d", Agg: "sum", Metric: "total", NoColor: true}
		out := renderTokenTypeBarChart(res, false, 80, 10)
		if !strings.Contains(out, "(no buckets)") {
			t.Errorf("expected (no buckets), got:\n%s", out)
		}
	})

	t.Run("single bucket", func(t *testing.T) {
		res := &Result{
			Window: "1d", Bucket: "1d", Agg: "sum", Metric: "total",
			Buckets: []BucketRow{
				{Start: base, End: base.Add(day), Tokens: ptrF(1000), CacheReadTokens: 700, InputTokens: 200, OutputTokens: 100},
			},
			TokenSplit: TokenSplit{CacheReadTokens: 700, InputTokens: 200, OutputTokens: 100, TotalTokens: 1000, Steps: 1},
			NoColor:    true,
		}
		out := renderTokenTypeBarChart(res, false, 80, 10)
		if !strings.Contains(out, "1.0K ┤") || !strings.Contains(out, "2026-12-01") {
			t.Errorf("unexpected single-bucket chart:\n%s", out)
		}
		for _, esc := range []string{ansiGrayDark, ansiGrayMid, ansiGrayLight, ansiReset, "█"} {
			if !strings.Contains(out, esc) {
				t.Errorf("expected grayscale ANSI %q in single-bucket bar:\n%s", esc, out)
			}
		}
	})

	t.Run("all zero observed", func(t *testing.T) {
		res := &Result{
			Window: "2d", Bucket: "1d", Agg: "sum", Metric: "total",
			Buckets: []BucketRow{
				{Start: base, End: base.Add(day), Tokens: ptrF(0)},
				{Start: base.Add(day), End: base.Add(2 * day), Tokens: ptrF(0)},
			},
			NoColor: true,
		}
		out := renderTokenTypeBarChart(res, false, 80, 10)
		if !strings.Contains(out, "Tokens by Type (sum)") || !strings.Contains(out, "2026-12-01") {
			t.Errorf("unexpected all-zero output:\n%s", out)
		}
	})

	t.Run("null gaps stay blank", func(t *testing.T) {
		res := &Result{
			Window: "3d", Bucket: "1d", Agg: "sum", Metric: "total",
			Buckets: []BucketRow{
				{Start: base, End: base.Add(day), Tokens: ptrF(1000), CacheReadTokens: 1000},
				{Start: base.Add(day), End: base.Add(2 * day), Tokens: nil},
				{Start: base.Add(2 * day), End: base.Add(3 * day), Tokens: ptrF(1000), CacheReadTokens: 1000},
			},
			NoColor: true,
		}
		out := renderTokenTypeBarChart(res, false, 80, 8)
		lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
		// Check top plot row has space between the first and third bar.
		var topPlot string
		for _, ln := range lines {
			if strings.Contains(ln, "1.0K ┤") {
				topPlot = ln
				break
			}
		}
		if topPlot == "" {
			t.Fatalf("missing 1.0K top plot row:\n%s", out)
		}
		idx := strings.Index(topPlot, "┤")
		barPart := topPlot[idx+len("┤"):]
		if !strings.Contains(barPart, " ") {
			t.Errorf("expected blank gap column in middle of %q", barPart)
		}
	})

	t.Run("groups buckets when exceeding plotWidth", func(t *testing.T) {
		buckets := make([]BucketRow, 120)
		for i := range buckets {
			v := float64((i%5 + 1) * 100)
			buckets[i] = BucketRow{
				Start:           base.Add(time.Duration(i) * time.Hour),
				End:             base.Add(time.Duration(i+1) * time.Hour),
				Tokens:          &v,
				CacheReadTokens: int64(v * 0.8),
				InputTokens:     int64(v * 0.15),
				OutputTokens:    int64(v * 0.05),
			}
		}
		res := &Result{
			Window:  "5d",
			Bucket:  "1h",
			Agg:     "sum",
			Metric:  "total",
			Buckets: buckets,
			NoColor: true,
		}
		out := renderTokenTypeBarChart(res, false, 60, 10)
		for _, ln := range strings.Split(out, "\n") {
			if strings.Contains(ln, "┼") {
				if runeLen(ln) > 60 {
					t.Errorf("grouped axis line exceeds contentWidth=60: len=%d %q", runeLen(ln), ln)
				}
				break
			}
		}
	})
}

func TestStackedBarChartColorsAndYAxis(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	res := &Result{
		Window: "2d", Bucket: "1d", Agg: "sum", Metric: "total",
		Buckets: []BucketRow{
			{Start: base, End: base.Add(day), Tokens: ptrF(1000), CacheReadTokens: 700, InputTokens: 200, OutputTokens: 100},
			{Start: base.Add(day), End: base.Add(2 * day), Tokens: ptrF(500), CacheReadTokens: 300, InputTokens: 150, OutputTokens: 50},
		},
		TokenSplit: TokenSplit{CacheReadTokens: 1000, InputTokens: 350, OutputTokens: 150, TotalTokens: 1500, Steps: 2},
		TokenSummary: Summary{
			ObservedBuckets: 2, TotalBuckets: 2,
			Sum: ptrF(1500), Avg: ptrF(750), Max: ptrF(1000), Min: ptrF(500),
		},
	}

	colored := FormatChart(res)
	if !strings.Contains(colored, "1.0K ┤") {
		t.Errorf("expected Y-axis 1.0K:\n%s", colored)
	}
	for _, esc := range []string{ansiGreen, ansiBlue, ansiYellow, ansiReset} {
		if !strings.Contains(colored, esc) {
			t.Errorf("expected ANSI escape %q in colored chart:\n%s", esc, colored)
		}
	}
	if strings.Contains(colored, ";4") {
		t.Errorf("colored chart must not contain background ANSI codes:\n%s", colored)
	}
	for _, want := range []string{ansiGreen + "█" + ansiReset + " Cache Read", ansiBlue + "█" + ansiReset + " Input", ansiYellow + "█" + ansiReset + " Output"} {
		if !strings.Contains(colored, want) {
			t.Errorf("expected colored bar chart legend %q:\n%s", want, colored)
		}
	}

	res.NoColor = true
	gray := FormatChart(res)
	for _, esc := range []string{ansiGrayDark, ansiGrayMid, ansiGrayLight, ansiReset} {
		if !strings.Contains(gray, esc) {
			t.Errorf("expected grayscale ANSI escape %q in NoColor chart:\n%s", esc, gray)
		}
	}
	for _, colorEsc := range []string{ansiGreen, ansiBlue, ansiYellow} {
		if strings.Contains(gray, colorEsc) {
			t.Errorf("NoColor chart must not contain color ANSI escape %q:\n%s", colorEsc, gray)
		}
	}
	if strings.Contains(gray, ";4") {
		t.Errorf("NoColor chart must not contain background ANSI codes:\n%s", gray)
	}
	for _, want := range []string{
		ansiGrayDark + "█" + ansiReset + " Cache Read",
		ansiGrayMid + "█" + ansiReset + " Input",
		ansiGrayLight + "█" + ansiReset + " Output",
	} {
		if !strings.Contains(gray, want) {
			t.Errorf("expected grayscale bar chart legend %q:\n%s", want, gray)
		}
	}
}

func TestLowOutputLayerVisibleInBarChart(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	res := &Result{
		Window: "2d", Bucket: "1d", Agg: "sum", Metric: "total",
		Buckets: []BucketRow{
			{Start: base, End: base.Add(day), Tokens: ptrF(60_000_000), CacheReadTokens: 49_200_000, InputTokens: 10_020_000, OutputTokens: 780_000},
			{Start: base.Add(day), End: base.Add(2 * day), Tokens: ptrF(30_000_000), CacheReadTokens: 24_600_000, InputTokens: 5_010_000, OutputTokens: 390_000},
		},
		TokenSplit: TokenSplit{CacheReadTokens: 73_800_000, InputTokens: 15_030_000, OutputTokens: 1_170_000, TotalTokens: 90_000_000, Steps: 10},
	}

	barOnly := renderTokenTypeBarChart(res, true, 80, 14)
	plotLines := strings.Split(barOnly, "\n")
	if len(plotLines) < 3 {
		t.Fatalf("unexpected bar chart output:\n%s", barOnly)
	}
	plotBody := strings.Join(plotLines[:len(plotLines)-2], "\n")
	for _, esc := range []string{ansiGreen, ansiBlue, ansiYellow} {
		if !strings.Contains(plotBody, esc) {
			t.Errorf("expected %q inside bar plot rows (not just legend):\n%s", esc, barOnly)
		}
	}
	if strings.Contains(barOnly, ";4") {
		t.Errorf("bar chart must not contain background ANSI codes:\n%s", barOnly)
	}
}

func TestChartScalesAndAlignsToWidth(t *testing.T) {
	base := time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	buckets := make([]BucketRow, 14)
	for i := 0; i < 14; i++ {
		v1 := float64((i + 1) * 1_000_000)
		v2 := float64((i + 1) * 600_000)
		v3 := float64((i + 1) * 300_000)
		tot := v1 + v2 + v3
		buckets[i] = BucketRow{
			Start:           base.Add(time.Duration(i) * day),
			End:             base.Add(time.Duration(i+1) * day),
			Tokens:          &tot,
			TokenEvents:     3,
			CacheReadTokens: int64(v1),
			InputTokens:     int64(v2),
			OutputTokens:    int64(v3),
		}
	}

	makeRes := func(width int) *Result {
		return &Result{
			Window: "14d", Bucket: "1d", Agg: "sum", Metric: "total",
			Buckets: buckets,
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

	assertBoxedWidth := func(out string, wantWidth int) {
		t.Helper()
		lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
		if len(lines) < 3 {
			t.Fatalf("expected boxed output with >= 3 lines, got %d", len(lines))
		}
		for i, line := range lines {
			stripped := stripANSI(line)
			if got := runeLen(stripped); got != wantWidth {
				t.Errorf("line %d visible width = %d, want %d: %q", i, got, wantWidth, stripped)
			}
			r := []rune(stripped)
			first, last := r[0], r[len(r)-1]
			switch i {
			case 0:
				if first != '╭' || last != '╮' {
					t.Errorf("top border invalid: %q", stripped)
				}
			case len(lines) - 1:
				if first != '╰' || last != '╯' {
					t.Errorf("bottom border invalid: %q", stripped)
				}
			default:
				if !((first == '│' && last == '│') || (first == '├' && last == '┤')) {
					t.Errorf("line %d border invalid: %q", i, stripped)
				}
			}
		}
	}
	assertBoxedWidth(out84, 84)
	assertBoxedWidth(out120, 120)

	findLine := func(out string, pred func(string) bool) string {
		for _, line := range strings.Split(out, "\n") {
			if pred(line) {
				return line
			}
		}
		return ""
	}
	unwrapBox := func(s string) string {
		stripped := stripANSI(s)
		stripped = strings.TrimPrefix(stripped, "│ ")
		return strings.TrimSuffix(stripped, " │")
	}

	isHorizontalBar := func(s string) bool {
		inner := unwrapBox(s)
		return strings.Contains(inner, "███") && !strings.Contains(inner, "│") && !strings.Contains(inner, "┤")
	}
	bar84 := unwrapBox(findLine(out84, isHorizontalBar))
	bar120 := unwrapBox(findLine(out120, isHorizontalBar))
	if runeLen(bar84) != 80 {
		t.Errorf("width=84 inner stacked bar rune width = %d, want 80", runeLen(bar84))
	}
	if runeLen(bar120) != 116 {
		t.Errorf("width=120 inner stacked bar rune width = %d, want 116", runeLen(bar120))
	}

	if !strings.Contains(out120, "Token Breakdown by Type (") || !strings.Contains(out120, "cache hit") {
		t.Errorf("expected compact Token Breakdown header in width=120 output:\n%s", out120)
	}

	bmSep84 := unwrapBox(findLine(out84, func(s string) bool { return strings.Contains(s, "-+-") }))
	bmSep120 := unwrapBox(findLine(out120, func(s string) bool { return strings.Contains(s, "-+-") }))
	if runeLen(bmSep84) != 80 {
		t.Errorf("width=84 By Model separator inner width = %d, want 80", runeLen(bmSep84))
	}
	if runeLen(bmSep120) != 116 {
		t.Errorf("width=120 By Model separator inner width = %d, want 116", runeLen(bmSep120))
	}

	xAxis84 := stripANSI(findLine(out84, func(s string) bool { return strings.Contains(s, "┼") }))
	xAxis120 := stripANSI(findLine(out120, func(s string) bool { return strings.Contains(s, "┼") }))
	if runeLen(xAxis84) != 84 {
		t.Errorf("width=84 X-axis width = %d, want 84", runeLen(xAxis84))
	}
	if runeLen(xAxis120) != 120 {
		t.Errorf("width=120 X-axis width = %d, want 120", runeLen(xAxis120))
	}

	// COLUMNS env var controls auto-detected box width when Width == 0, capped at maxAutoContentWidth.
	t.Setenv("COLUMNS", "110")
	outEnv := FormatChart(makeRes(0))
	assertBoxedWidth(outEnv, maxAutoContentWidth)
	barEnv := unwrapBox(findLine(outEnv, isHorizontalBar))
	if runeLen(barEnv) != maxAutoContentWidth-4 {
		t.Errorf("COLUMNS=110 inner stacked bar rune width = %d, want %d", runeLen(barEnv), maxAutoContentWidth-4)
	}

	t.Setenv("COLUMNS", "80")
	outEnv80 := FormatChart(makeRes(0))
	assertBoxedWidth(outEnv80, 80-terminalHorizontalMargin)
	barEnv80 := unwrapBox(findLine(outEnv80, isHorizontalBar))
	if want := 80 - terminalHorizontalMargin - 4; runeLen(barEnv80) != want {
		t.Errorf("COLUMNS=80 inner stacked bar rune width = %d, want %d", runeLen(barEnv80), want)
	}
}
