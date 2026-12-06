package query

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/huang-w/antigravity-token-watcher/internal/schema"
	"github.com/huang-w/antigravity-token-watcher/internal/store"
)

const wideLegendWidth = 78

// resolveLocation picks the timezone used for bucket alignment and labels: Options.Location,
// else the location of Options.Now when set, else time.Local.
func resolveLocation(opts Options) *time.Location {
	if opts.Location != nil {
		return opts.Location
	}
	if !opts.Now.IsZero() {
		return opts.Now.Location()
	}
	return time.Local
}

// alignBucketStart floors t to a bucket boundary in loc. Day-multiple buckets align to local
// midnight (multi-day buckets align by calendar day count), sub-day buckets align relative to
// local midnight, and any other width falls back to Truncate.
func alignBucketStart(t time.Time, d time.Duration, loc *time.Location) time.Time {
	const day = 24 * time.Hour
	y, m, dd := t.Date()
	if d >= day && d%day == 0 {
		days := int(d / day)
		if days > 1 {
			dn := int(time.Date(y, m, dd, 0, 0, 0, 0, time.UTC).Sub(time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC)) / day)
			dd -= dn % days
		}
		return time.Date(y, m, dd, 0, 0, 0, 0, loc)
	}
	if d > 0 && d < day {
		midnight := time.Date(y, m, dd, 0, 0, 0, 0, loc)
		k := t.Sub(midnight) / d
		return midnight.Add(k * d)
	}
	return t.Truncate(d)
}

// advanceBucket returns the start of the bucket following the one starting at t.
func advanceBucket(t time.Time, d time.Duration) time.Time {
	const day = 24 * time.Hour
	if d >= day && d%day == 0 {
		return t.AddDate(0, 0, int(d/day))
	}
	return t.Add(d)
}

// finalizeResult fills the timezone, filters, token split, and per-bucket agg=all statistics of res.
func finalizeResult(
	_ context.Context,
	_ *store.Store,
	res *Result,
	events []schema.TokenEvent,
	eventBuckets [][]schema.TokenEvent,
	opts Options,
	loc *time.Location,
	_, queryEnd time.Time,
) error {
	zone, _ := queryEnd.In(loc).Zone()
	if zone == "" {
		zone = loc.String()
	}
	res.Timezone = zone
	res.ModelFilter = strings.TrimSpace(opts.ModelFilter)
	res.ConversationID = strings.TrimSpace(opts.ConversationID)

	for _, ev := range events {
		res.TokenSplit.InputTokens += ev.InputTokens
		res.TokenSplit.CacheReadTokens += ev.CacheReadTokens
		res.TokenSplit.OutputTokens += ev.OutputTokens
		res.TokenSplit.TotalTokens += ev.TotalTokens
		res.TokenSplit.Steps++
	}

	if res.Agg == "all" {
		for i := range res.Buckets {
			if i >= len(eventBuckets) || len(eventBuckets[i]) == 0 {
				continue
			}
			evs := eventBuckets[i]
			res.Buckets[i].TokensSum = aggregateTokens(evs, res.Metric, "sum")
			res.Buckets[i].TokensAvg = aggregateTokens(evs, res.Metric, "avg")
			res.Buckets[i].TokensMax = aggregateTokens(evs, res.Metric, "max")
			res.Buckets[i].TokensMin = aggregateTokens(evs, res.Metric, "min")
		}
	}

	return nil
}

func runeLen(s string) int { return len([]rune(s)) }

func padRightRunes(s string, width int) string {
	n := runeLen(s)
	if n >= width {
		return s
	}
	return s + strings.Repeat(" ", width-n)
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}

// writeGridTable renders a pipe-separated table: first column left-aligned, the rest right-aligned.
func writeGridTable(b *strings.Builder, headers []string, rows [][]string, targetWidth int) {
	w := make([]int, len(headers))
	for i, h := range headers {
		w[i] = runeLen(h)
	}
	for _, r := range rows {
		for i, c := range r {
			if l := runeLen(c); l > w[i] {
				w[i] = l
			}
		}
	}
	if targetWidth > 0 && len(w) > 0 {
		natural := (len(w) - 1) * 3
		for _, colW := range w {
			natural += colW
		}
		if natural < targetWidth {
			w[0] += targetWidth - natural
		}
	}
	line := func(cells []string) {
		parts := make([]string, len(cells))
		for i, c := range cells {
			if i == 0 {
				parts[i] = padRightRunes(c, w[i])
			} else {
				parts[i] = padLeftRunes(c, w[i])
			}
		}
		b.WriteString(strings.Join(parts, " | "))
		b.WriteByte('\n')
	}
	line(headers)
	seps := make([]string, len(w))
	for i := range w {
		seps[i] = strings.Repeat("-", w[i])
	}
	b.WriteString(strings.Join(seps, "-+-"))
	b.WriteByte('\n')
	for _, r := range rows {
		line(r)
	}
	b.WriteString(strings.Join(seps, "-+-"))
	b.WriteByte('\n')
}

// writeModelsLegend writes a wrapped "Models:" legend with per-model token totals and share of total.
func writeModelsLegend(b *strings.Builder, labels []string, markers []rune, totals []int64, maxWidth int) {
	if maxWidth <= 0 {
		maxWidth = wideLegendWidth
	}
	var all int64
	for _, t := range totals {
		all += t
	}
	const prefix = "Models: "
	indent := strings.Repeat(" ", len(prefix))
	line := prefix
	first := true
	for i, label := range labels {
		share := ""
		if all > 0 {
			share = fmt.Sprintf(", %.0f%%", float64(totals[i])/float64(all)*100)
		}
		item := fmt.Sprintf("%c %s (%s%s)", markers[i%len(markers)], label, formatCompactNumber(float64(totals[i])), share)
		if !first && runeLen(line)+2+runeLen(item) > maxWidth {
			b.WriteString(line)
			b.WriteByte('\n')
			line = indent
			first = true
		}
		if !first {
			line += "  "
		}
		line += item
		first = false
	}
	b.WriteString(line)
	b.WriteByte('\n')
}

// FormatTable renders res as an aligned plain-text report containing a header summary, time buckets
// (in the result timezone) with trend bars, explicit "—" markers for unobserved intervals, token and
// usage summary lines, and per-model breakdown tables. It switches to a wide layout with per-bucket
// sum/avg/max/min columns for agg=all and one column per model for per-model results.
// It returns "" if res is nil.
func FormatTable(res *Result) string {
	if res == nil {
		return ""
	}
	if res.Agg == "all" || len(res.ModelSeries) > 0 {
		return formatTableWide(res)
	}
	return formatTableBasic(res)
}

func formatTableWide(res *Result) string {
	contentWidth := resolveContentWidth(res.Width)
	var b strings.Builder
	writeResultHeader(&b, res)

	if len(res.ModelSeries) > 0 {
		labels := make([]string, len(res.ModelSeries))
		markers := make([]rune, len(res.ModelSeries))
		totals := make([]int64, len(res.ModelSeries))
		for i, ms := range res.ModelSeries {
			labels[i] = ms.Model
			markers[i] = modelMarkers[i%len(modelMarkers)]
			totals[i] = ms.TotalTokens
		}
		writeModelsLegend(&b, labels, markers, totals, contentWidth)
	}

	timeHdr := "Time Bucket"
	if res.Timezone != "" {
		timeHdr = fmt.Sprintf("Time Bucket (%s)", res.Timezone)
	}
	headers := []string{timeHdr}
	if res.Agg == "all" {
		headers = append(headers, "Sum", "Avg", "Max", "Min", "Events")
	} else {
		headers = append(headers, fmt.Sprintf("Tokens (%s)", res.Agg))
	}
	for i, ms := range res.ModelSeries {
		headers = append(headers, fmt.Sprintf("%c %s", modelMarkers[i%len(modelMarkers)], truncateRunes(ms.Model, 14)))
	}

	num := func(p *float64) string {
		if p == nil {
			return "—"
		}
		return formatNumber(*p)
	}
	daily := isDailyBucket(res.Bucket)
	rows := make([][]string, len(res.Buckets))
	for i, row := range res.Buckets {
		layout := "2006-01-02 15:04"
		if daily {
			layout = "2006-01-02"
		}
		cells := []string{row.Start.Format(layout)}
		if res.Agg == "all" {
			cells = append(cells, num(row.TokensSum), num(row.TokensAvg), num(row.TokensMax), num(row.TokensMin), formatInt64(int64(row.TokenEvents)))
		} else {
			cells = append(cells, num(row.Tokens))
		}
		for _, ms := range res.ModelSeries {
			var v *float64
			if i < len(ms.Values) {
				v = ms.Values[i]
			}
			cells = append(cells, num(v))
		}
		rows[i] = cells
	}
	writeGridTable(&b, headers, rows, contentWidth)
	writeResultFooter(&b, res, contentWidth)
	return b.String()
}

// writeTokenSplit writes the aggregate input/cache_read/output token split summary line.
func writeTokenSplit(b *strings.Builder, res *Result) {
	sp := res.TokenSplit
	if sp.Steps > 0 {
		total := float64(sp.InputTokens + sp.CacheReadTokens + sp.OutputTokens)
		pct := func(v int64) float64 {
			if total <= 0 {
				return 0
			}
			return float64(v) / total * 100
		}
		hit := 0.0
		if d := sp.InputTokens + sp.CacheReadTokens; d > 0 {
			hit = float64(sp.CacheReadTokens) / float64(d) * 100
		}
		fmt.Fprintf(b, "Split:  input=%s (%.0f%%) cache_read=%s (%.0f%%) output=%s (%.0f%%) | %s steps | cache hit %.0f%%\n",
			formatInt64(sp.InputTokens), pct(sp.InputTokens),
			formatInt64(sp.CacheReadTokens), pct(sp.CacheReadTokens),
			formatInt64(sp.OutputTokens), pct(sp.OutputTokens),
			formatInt64(int64(sp.Steps)), hit)
	}
}

func writeNotice(b *strings.Builder, res *Result) {
	if res.Notice != "" {
		fmt.Fprintf(b, "\nNotice: %s\n", res.Notice)
	}
}

func shortConversationID(id string) string {
	if len(id) > 8 && !strings.ContainsAny(id, "*?") {
		return id[:8]
	}
	return id
}

func formatTotalWithShare(total, all int64) string {
	if all <= 0 {
		return formatInt64(total)
	}
	return fmt.Sprintf("%s (%.0f%%)", formatInt64(total), float64(total)/float64(all)*100)
}

func csvFloat(p *float64) string {
	if p == nil {
		return "null"
	}
	return strconv.FormatFloat(*p, 'f', -1, 64)
}

func csvEscape(s string) string {
	if strings.ContainsAny(s, ",\"\n\r") {
		return "\"" + strings.ReplaceAll(s, "\"", "\"\"") + "\""
	}
	return s
}
