package query

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/huang-w/antigravity-token-watcher/internal/schema"
	"github.com/huang-w/antigravity-token-watcher/internal/store"
)

// ParseDurationExt parses a positive duration string or "all" (case-insensitive,
// returning 0).
//
// It accepts standard Go time.ParseDuration units ("ns", "us", "µs", "ms", "s",
// "m", "h") as well as extended day ("d", 24h) and week ("w", 7*24h) suffixes,
// including multi-part expressions such as "1w2d". It returns an error if the
// input is empty, non-positive, overflows time.Duration, or contains unknown units.
func ParseDurationExt(s string) (time.Duration, error) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return 0, fmt.Errorf("empty duration")
	}
	if strings.EqualFold(trimmed, "all") {
		return 0, nil
	}

	if d, err := time.ParseDuration(trimmed); err == nil {
		if d <= 0 {
			return 0, fmt.Errorf("duration %q must be positive", s)
		}
		return d, nil
	}

	var total time.Duration
	i := 0
	for i < len(trimmed) {
		numStart := i
		hasDigit := false
		hasDot := false
		for i < len(trimmed) {
			ch := trimmed[i]
			if ch >= '0' && ch <= '9' {
				hasDigit = true
				i++
			} else if ch == '.' && !hasDot {
				hasDot = true
				i++
			} else {
				break
			}
		}
		if !hasDigit {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		val, err := strconv.ParseFloat(trimmed[numStart:i], 64)
		if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
			return 0, fmt.Errorf("invalid duration %q", s)
		}

		unitStart := i
		for i < len(trimmed) && (trimmed[i] < '0' || trimmed[i] > '9') && trimmed[i] != '.' {
			i++
		}
		unit := trimmed[unitStart:i]
		mult, err := unitDuration(unit)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q: %w", s, err)
		}

		part := val * float64(mult)
		if part > float64(math.MaxInt64) || float64(total)+part > float64(math.MaxInt64) {
			return 0, fmt.Errorf("duration %q overflows time.Duration", s)
		}
		total += time.Duration(part)
	}

	if total <= 0 {
		return 0, fmt.Errorf("duration %q must be positive", s)
	}
	return total, nil
}

func unitDuration(unit string) (time.Duration, error) {
	switch unit {
	case "w":
		return 7 * 24 * time.Hour, nil
	case "d":
		return 24 * time.Hour, nil
	case "h":
		return time.Hour, nil
	case "m":
		return time.Minute, nil
	case "s":
		return time.Second, nil
	case "ms":
		return time.Millisecond, nil
	case "us", "µs", "μs":
		return time.Microsecond, nil
	case "ns":
		return time.Nanosecond, nil
	default:
		return 0, fmt.Errorf("unknown unit %q", unit)
	}
}

// AutoBucket selects a default bucket width for a query window duration.
// Windows <= 2h use 15m, <= 48h use 1h, <= 90d (or <= 0 for "all") use 24h,
// and windows larger than 90d use 7d.
func AutoBucket(window time.Duration) time.Duration {
	switch {
	case window <= 0:
		return 24 * time.Hour
	case window <= 2*time.Hour:
		return 15 * time.Minute
	case window <= 48*time.Hour:
		return time.Hour
	case window <= 14*24*time.Hour:
		return 24 * time.Hour
	case window <= 90*24*time.Hour:
		return 24 * time.Hour
	default:
		return 7 * 24 * time.Hour
	}
}

// Run executes a sliding-window token query against st according to opts and
// returns contiguous time buckets with explicit nil gaps where no observations exist.
//
// When opts.Now is zero, the current UTC time is used as the window end. When
// opts.Window is zero, the query spans from the earliest observed token event
// up to Now (returning empty buckets when no data exists); negative Window or
// Bucket values return an error. A zero opts.Bucket selects a bucket width
// automatically via AutoBucket.
//
// Run populates TokenSummary over observed buckets only, populates Models sorted
// by TotalTokens descending, and populates ModelSeries per model (capped at top 3 + "other").
func Run(ctx context.Context, st *store.Store, opts Options) (*Result, error) {
	if st == nil {
		return nil, fmt.Errorf("store must not be nil")
	}

	agg, err := normalizeAgg(opts.Agg)
	if err != nil {
		return nil, err
	}
	metric, err := normalizeMetric(opts.Metric)
	if err != nil {
		return nil, err
	}
	if opts.Window < 0 {
		return nil, fmt.Errorf("window must be >= 0, got %s", opts.Window)
	}
	if opts.Bucket < 0 {
		return nil, fmt.Errorf("bucket must be >= 0, got %s", opts.Bucket)
	}

	loc := resolveLocation(opts)
	now := opts.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}

	var queryStart time.Time
	queryEnd := now
	if opts.Window > 0 {
		queryStart = queryEnd.Add(-opts.Window)
	}

	events, err := st.QueryTokenEventsFiltered(ctx, queryStart, queryEnd, opts.ModelFilter, opts.ConversationID)
	if err != nil {
		return nil, fmt.Errorf("query token events: %w", err)
	}

	bucketDur := opts.Bucket
	windowLabel := "all"
	if opts.Window > 0 {
		windowLabel = formatDurationExt(opts.Window)
		if opts.WindowLabel != "" {
			windowLabel = opts.WindowLabel
		}
		if bucketDur == 0 {
			bucketDur = AutoBucket(opts.Window)
		}
	} else {
		minTS, hasData := earliestTimestamp(events)
		if !hasData {
			if bucketDur == 0 {
				bucketDur = AutoBucket(0)
			}
			res := &Result{
				Window:  windowLabel,
				Bucket:  formatDurationExt(bucketDur),
				Agg:     agg,
				Metric:  metric,
				Buckets: []BucketRow{},
				NoColor: opts.NoColor,
				Width:   opts.Width,
				Height:  opts.Height,
			}
			if opts.ByModel {
				res.Models = []ModelBreakdown{}
			}
			if opts.PerModel {
				res.ModelSeries = []ModelSeries{}
			}
			return res, nil
		}
		queryStart = minTS
		if bucketDur == 0 {
			bucketDur = AutoBucket(queryEnd.Sub(queryStart))
		}
	}

	buckets := buildBuckets(queryStart, queryEnd, bucketDur, loc)
	eventBuckets := make([][]schema.TokenEvent, len(buckets))

	for _, ev := range events {
		idx := bucketIndex(ev.CreatedAt.UTC(), queryStart, queryEnd, bucketDur, buckets)
		if idx >= 0 {
			eventBuckets[idx] = append(eventBuckets[idx], ev)
		}
	}

	for i := range buckets {
		evs := eventBuckets[i]
		buckets[i].TokenEvents = len(evs)
		buckets[i].Tokens = aggregateTokens(evs, metric, agg)
	}

	res := &Result{
		Window:       windowLabel,
		Bucket:       formatDurationExt(bucketDur),
		Agg:          agg,
		Metric:       metric,
		Buckets:      buckets,
		TokenSummary: computeTokenSummary(buckets),
		// Always populate per-model breakdown and series so the token graph
		// and model legend/table are available by default without extra flags.
		Models:      computeModelBreakdown(events),
		ModelSeries: computeModelSeries(eventBuckets, metric, agg),
		NoColor:     opts.NoColor,
		Width:       opts.Width,
		Height:      opts.Height,
	}

	if err := finalizeResult(ctx, st, res, events, eventBuckets, opts, loc, queryStart, queryEnd); err != nil {
		return nil, err
	}
	return res, nil
}

func normalizeAgg(raw string) (string, error) {
	agg := strings.ToLower(strings.TrimSpace(raw))
	if agg == "" {
		agg = "sum"
	}
	switch agg {
	case "sum", "avg", "max", "min", "all":
		return agg, nil
	default:
		return "", fmt.Errorf("invalid aggregation %q (want sum, avg, max, min, or all)", raw)
	}
}

func normalizeMetric(raw string) (string, error) {
	metric := strings.ToLower(strings.TrimSpace(raw))
	if metric == "" {
		metric = "total"
	}
	switch metric {
	case "total", "input", "output", "cache_read":
		return metric, nil
	default:
		return "", fmt.Errorf("invalid metric %q (want total, input, output, or cache_read)", raw)
	}
}

func earliestTimestamp(events []schema.TokenEvent) (time.Time, bool) {
	var minTS time.Time
	found := false
	for _, ev := range events {
		ts := ev.CreatedAt.UTC()
		if !found || ts.Before(minTS) {
			minTS = ts
			found = true
		}
	}
	return minTS, found
}

func buildBuckets(start, end time.Time, bucketDur time.Duration, loc *time.Location) []BucketRow {
	if loc == nil {
		loc = time.UTC
	}
	alignedStart := alignBucketStart(start.In(loc), bucketDur, loc)
	endIn := end.In(loc)
	if !alignedStart.Before(endIn) {
		return []BucketRow{{
			Start: alignedStart,
			End:   advanceBucket(alignedStart, bucketDur),
		}}
	}

	est := int(endIn.Sub(alignedStart)/bucketDur) + 1
	buckets := make([]BucketRow, 0, est)
	for cur := alignedStart; cur.Before(endIn); {
		next := advanceBucket(cur, bucketDur)
		buckets = append(buckets, BucketRow{
			Start: cur,
			End:   next,
		})
		cur = next
	}
	return buckets
}

func bucketIndex(ts, start, end time.Time, bucketDur time.Duration, buckets []BucketRow) int {
	if len(buckets) == 0 {
		return -1
	}
	if ts.Before(start.UTC()) || ts.After(end.UTC()) {
		return -1
	}
	if ts.Before(buckets[0].Start) {
		return -1
	}
	lastEnd := buckets[len(buckets)-1].End
	if ts.Equal(end.UTC()) && ts.Equal(lastEnd) {
		return len(buckets) - 1
	}
	idx := sort.Search(len(buckets), func(i int) bool { return ts.Before(buckets[i].End) })
	if idx >= len(buckets) {
		return -1
	}
	return idx
}

func metricValue(ev schema.TokenEvent, metric string) float64 {
	switch metric {
	case "input":
		return float64(ev.InputTokens)
	case "output":
		return float64(ev.OutputTokens)
	case "cache_read":
		return float64(ev.CacheReadTokens)
	default:
		return float64(ev.TotalTokens)
	}
}

func aggregateTokens(evs []schema.TokenEvent, metric, agg string) *float64 {
	if len(evs) == 0 {
		return nil
	}

	sum := 0.0
	minVal := metricValue(evs[0], metric)
	maxVal := minVal
	for _, ev := range evs {
		v := metricValue(ev, metric)
		sum += v
		if v < minVal {
			minVal = v
		}
		if v > maxVal {
			maxVal = v
		}
	}

	var out float64
	switch agg {
	case "avg":
		out = sum / float64(len(evs))
	case "max":
		out = maxVal
	case "min":
		out = minVal
	default: // "sum", "all"
		out = sum
	}
	return &out
}

func computeTokenSummary(buckets []BucketRow) Summary {
	return computeFloatSummary(len(buckets), func(i int) *float64 {
		return buckets[i].Tokens
	})
}

func computeFloatSummary(total int, pick func(int) *float64) Summary {
	s := Summary{TotalBuckets: total}
	var sum, minVal, maxVal float64
	for i := 0; i < total; i++ {
		ptr := pick(i)
		if ptr == nil {
			continue
		}
		v := *ptr
		if s.ObservedBuckets == 0 {
			minVal = v
			maxVal = v
		} else {
			if v < minVal {
				minVal = v
			}
			if v > maxVal {
				maxVal = v
			}
		}
		sum += v
		s.ObservedBuckets++
	}
	if s.ObservedBuckets == 0 {
		return s
	}
	avg := sum / float64(s.ObservedBuckets)
	s.Sum = &sum
	s.Avg = &avg
	s.Max = &maxVal
	s.Min = &minVal
	return s
}

func computeModelBreakdown(events []schema.TokenEvent) []ModelBreakdown {
	byModel := make(map[string]*ModelBreakdown)
	for _, ev := range events {
		name := ev.Model
		if name == "" {
			name = "(unknown)"
		}
		mb, ok := byModel[name]
		if !ok {
			mb = &ModelBreakdown{Model: name}
			byModel[name] = mb
		}
		mb.InputTokens += ev.InputTokens
		mb.CacheReadTokens += ev.CacheReadTokens
		mb.OutputTokens += ev.OutputTokens
		mb.TotalTokens += ev.TotalTokens
		mb.Steps++
	}

	out := make([]ModelBreakdown, 0, len(byModel))
	for _, mb := range byModel {
		out = append(out, *mb)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TotalTokens != out[j].TotalTokens {
			return out[i].TotalTokens > out[j].TotalTokens
		}
		return out[i].Model < out[j].Model
	})
	return out
}

func computeModelSeries(eventBuckets [][]schema.TokenEvent, metric, agg string) []ModelSeries {
	numBuckets := len(eventBuckets)
	byModel := make(map[string]*modelSeriesAccum)
	for bIdx, evs := range eventBuckets {
		for _, ev := range evs {
			name := ev.Model
			if name == "" {
				name = "(unknown)"
			}
			acc, ok := byModel[name]
			if !ok {
				acc = &modelSeriesAccum{
					model:     name,
					perBucket: make([][]schema.TokenEvent, numBuckets),
				}
				byModel[name] = acc
			}
			acc.totalTokens += ev.TotalTokens
			acc.perBucket[bIdx] = append(acc.perBucket[bIdx], ev)
		}
	}

	if len(byModel) == 0 {
		return []ModelSeries{}
	}

	sorted := make([]*modelSeriesAccum, 0, len(byModel))
	for _, acc := range byModel {
		sorted = append(sorted, acc)
	}
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].totalTokens != sorted[j].totalTokens {
			return sorted[i].totalTokens > sorted[j].totalTokens
		}
		return sorted[i].model < sorted[j].model
	})

	// Cap plotted series to top 3 models + "other" (4 total) so each series
	// maps cleanly to a distinct base ANSI color in asciigraph.PlotMany.
	const maxPlottedModels = 4
	kept := sorted
	if len(sorted) > maxPlottedModels {
		kept = make([]*modelSeriesAccum, 0, maxPlottedModels)
		kept = append(kept, sorted[:maxPlottedModels-1]...)

		other := &modelSeriesAccum{
			model:     "other",
			perBucket: make([][]schema.TokenEvent, numBuckets),
		}
		for _, rest := range sorted[maxPlottedModels-1:] {
			other.totalTokens += rest.totalTokens
			for bIdx := 0; bIdx < numBuckets; bIdx++ {
				if len(rest.perBucket[bIdx]) > 0 {
					other.perBucket[bIdx] = append(other.perBucket[bIdx], rest.perBucket[bIdx]...)
				}
			}
		}
		kept = append(kept, other)
	}

	out := make([]ModelSeries, len(kept))
	for i, acc := range kept {
		vals := make([]*float64, numBuckets)
		for bIdx := 0; bIdx < numBuckets; bIdx++ {
			vals[bIdx] = aggregateTokens(acc.perBucket[bIdx], metric, agg)
		}
		out[i] = ModelSeries{
			Model:       acc.model,
			TotalTokens: acc.totalTokens,
			Values:      vals,
		}
	}
	return out
}

func formatDurationExt(d time.Duration) string {
	if d <= 0 {
		return "all"
	}
	const day = 24 * time.Hour
	if d%day == 0 {
		return fmt.Sprintf("%dd", d/day)
	}
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = s[:len(s)-2]
	}
	if strings.HasSuffix(s, "h0m") {
		s = s[:len(s)-2]
	}
	return s
}

// formatTableBasic renders res as an aligned plain-text report containing a header
// summary, UTC time buckets with Unicode trend bars, explicit "—" markers for
// unobserved intervals, token and usage summary lines, and an optional per-model
// breakdown table when res.Models is non-empty. It returns "" if res is nil.
func formatTableBasic(res *Result) string {
	if res == nil {
		return ""
	}

	var b strings.Builder
	writeResultHeader(&b, res)

	maxTokens := 0.0
	for _, row := range res.Buckets {
		if row.Tokens != nil && *row.Tokens > maxTokens {
			maxTokens = *row.Tokens
		}
	}

	contentWidth := resolveContentWidth(res.Width)

	colTime := "Time Bucket"
	if res.Timezone != "" {
		colTime = fmt.Sprintf("Time Bucket (%s)", res.Timezone)
	}
	colTokens := fmt.Sprintf("Tokens (%s)", res.Agg)
	colTrend := "Trend"

	rows := make([]renderedRow, len(res.Buckets))
	wTime := len(colTime)
	wTokens := len(colTokens)

	dailyBuckets := isDailyBucket(res.Bucket)

	for i, row := range res.Buckets {
		var timeStr string
		if dailyBuckets {
			timeStr = row.Start.Format("2006-01-02")
		} else {
			timeStr = row.Start.Format("2006-01-02 15:04")
		}

		tokenStr := "—"
		if row.Tokens != nil {
			tokenStr = formatNumber(*row.Tokens)
		}

		rows[i] = renderedRow{
			timeStr:  timeStr,
			tokenStr: tokenStr,
		}
		if len(timeStr) > wTime {
			wTime = len(timeStr)
		}
		if len([]rune(tokenStr)) > wTokens {
			wTokens = len([]rune(tokenStr))
		}
	}

	trendWidth := maxInt(12, contentWidth-wTime-wTokens-6)
	wTrend := maxInt(len(colTrend), trendWidth)
	for i, row := range res.Buckets {
		rows[i].trendStr = renderTrendBar(row.Tokens, maxTokens, trendWidth)
	}

	sep := fmt.Sprintf("%s-+-%s-+-%s",
		strings.Repeat("-", wTime),
		strings.Repeat("-", wTokens),
		strings.Repeat("-", wTrend),
	)

	fmt.Fprintf(&b, "%-*s | %*s | %-*s\n",
		wTime, colTime,
		wTokens, colTokens,
		wTrend, colTrend,
	)
	b.WriteString(sep)
	b.WriteByte('\n')

	for _, r := range rows {
		fmt.Fprintf(&b, "%-*s | %s | %-*s\n",
			wTime, r.timeStr,
			padLeftRunes(r.tokenStr, wTokens),
			wTrend, r.trendStr,
		)
	}

	b.WriteString(sep)
	b.WriteByte('\n')

	writeResultFooter(&b, res, contentWidth)

	return b.String()
}

func writeResultHeader(b *strings.Builder, res *Result) {
	fmt.Fprintf(b, "Window: %s | Bucket: %s", res.Window, res.Bucket)
	if res.Metric != "" && res.Metric != "total" {
		fmt.Fprintf(b, " | Metric: %s", res.Metric)
	}
	if res.Agg != "" && res.Agg != "sum" {
		fmt.Fprintf(b, " | Agg: %s", res.Agg)
	}
	if res.Timezone != "" {
		fmt.Fprintf(b, " | TZ: %s", res.Timezone)
	}
	if res.ModelFilter != "" {
		fmt.Fprintf(b, " | Model: %s", res.ModelFilter)
	}
	if res.ConversationID != "" {
		fmt.Fprintf(b, " | Session: %s", shortConversationID(res.ConversationID))
	}
	b.WriteByte('\n')
}

func writeResultFooter(b *strings.Builder, res *Result, contentWidth int) {
	writeResultFooterCore(b, res, true, contentWidth)
}

func writeChartFooter(b *strings.Builder, res *Result, contentWidth int) {
	writeResultFooterCore(b, res, false, contentWidth)
}

func writeResultFooterCore(b *strings.Builder, res *Result, includeSplit bool, contentWidth int) {
	ts := res.TokenSummary
	if ts.ObservedBuckets > 0 {
		fmt.Fprintf(b, "Tokens: sum=%s avg=%s max=%s min=%s (%d/%d buckets observed)\n",
			formatNumber(*ts.Sum),
			formatNumber(*ts.Avg),
			formatNumber(*ts.Max),
			formatNumber(*ts.Min),
			ts.ObservedBuckets, ts.TotalBuckets,
		)
	} else {
		fmt.Fprintf(b, "Tokens: sum=null avg=null max=null min=null (0/%d buckets observed)\n",
			ts.TotalBuckets,
		)
	}

	if includeSplit {
		writeTokenSplit(b, res)
	}

	if len(res.Models) > 0 {
		b.WriteString("\nBy Model:\n")
		wModel := len("Model")
		wSteps := len("Steps")
		wIn := len("Input")
		wCache := len("Cache Read")
		wOut := len("Output")
		wTot := len("Total")

		var totalAll int64
		for _, m := range res.Models {
			totalAll += m.TotalTokens
		}
		mRows := make([]mRow, len(res.Models))
		for i, m := range res.Models {
			mr := mRow{
				model: m.Model,
				steps: formatInt64(int64(m.Steps)),
				in:    formatInt64(m.InputTokens),
				cache: formatInt64(m.CacheReadTokens),
				out:   formatInt64(m.OutputTokens),
				tot:   formatTotalWithShare(m.TotalTokens, totalAll),
			}
			mRows[i] = mr
			if runeLen(mr.model) > wModel {
				wModel = runeLen(mr.model)
			}
			if len(mr.steps) > wSteps {
				wSteps = len(mr.steps)
			}
			if len(mr.in) > wIn {
				wIn = len(mr.in)
			}
			if len(mr.cache) > wCache {
				wCache = len(mr.cache)
			}
			if len(mr.out) > wOut {
				wOut = len(mr.out)
			}
			if len(mr.tot) > wTot {
				wTot = len(mr.tot)
			}
		}

		naturalWidth := wModel + wSteps + wIn + wCache + wOut + wTot + 15
		if contentWidth > 0 {
			if naturalWidth < contentWidth {
				extra := contentWidth - naturalWidth
				addModel := extra / 2
				wModel += addModel
				rem := extra - addModel
				targets := []*int{&wTot, &wCache, &wIn, &wOut, &wSteps}
				for i := 0; rem > 0; i = (i + 1) % len(targets) {
					*targets[i]++
					rem--
				}
			} else if naturalWidth > contentWidth {
				fixedCols := (naturalWidth - wModel)
				wModel = maxInt(12, contentWidth-fixedCols)
			}
		}

		fmt.Fprintf(b, "%s | %*s | %*s | %*s | %*s | %*s\n",
			padRightRunes("Model", wModel),
			wSteps, "Steps",
			wIn, "Input",
			wCache, "Cache Read",
			wOut, "Output",
			wTot, "Total",
		)
		fmt.Fprintf(b, "%s-+-%s-+-%s-+-%s-+-%s-+-%s\n",
			strings.Repeat("-", wModel),
			strings.Repeat("-", wSteps),
			strings.Repeat("-", wIn),
			strings.Repeat("-", wCache),
			strings.Repeat("-", wOut),
			strings.Repeat("-", wTot),
		)
		for _, mr := range mRows {
			modelLabel := truncateRunes(mr.model, wModel)
			fmt.Fprintf(b, "%s | %*s | %*s | %*s | %*s | %*s\n",
				padRightRunes(modelLabel, wModel),
				wSteps, mr.steps,
				wIn, mr.in,
				wCache, mr.cache,
				wOut, mr.out,
				wTot, mr.tot,
			)
		}
	}
	writeNotice(b, res)
}

func renderTrendBar(tokens *float64, maxTokens float64, width int) string {
	if tokens == nil {
		return strings.Repeat("·", width)
	}
	if maxTokens <= 0 || *tokens <= 0 {
		return strings.Repeat(" ", width)
	}
	filled := int(math.Round((*tokens / maxTokens) * float64(width)))
	if filled == 0 && *tokens > 0 {
		filled = 1
	}
	if filled > width {
		filled = width
	}
	return strings.Repeat("█", filled) + strings.Repeat(" ", width-filled)
}

func padLeftRunes(s string, width int) string {
	n := len([]rune(s))
	if n >= width {
		return s
	}
	return strings.Repeat(" ", width-n) + s
}

func formatNumber(v float64) string {
	if math.Abs(v-math.Round(v)) < 1e-6 {
		return formatInt64(int64(math.Round(v)))
	}
	negative := v < 0
	if negative {
		v = -v
	}
	whole := int64(v)
	frac := fmt.Sprintf("%.1f", v-float64(whole))
	if strings.HasPrefix(frac, "1.") {
		whole++
		frac = ".0"
	} else {
		frac = frac[1:]
	}
	out := formatInt64(whole) + frac
	if negative {
		return "-" + out
	}
	return out
}

func formatInt64(n int64) string {
	negative := n < 0
	if negative {
		n = -n
	}
	s := strconv.FormatInt(n, 10)
	if len(s) <= 3 {
		if negative {
			return "-" + s
		}
		return s
	}
	var parts []string
	for len(s) > 3 {
		parts = append(parts, s[len(s)-3:])
		s = s[:len(s)-3]
	}
	parts = append(parts, s)
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	out := strings.Join(parts, ",")
	if negative {
		return "-" + out
	}
	return out
}

// FormatJSON marshals res as pretty-printed JSON with two-space indentation,
// preserving explicit null values for unobserved buckets and summary statistics.
func FormatJSON(res *Result) (string, error) {
	b, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}
