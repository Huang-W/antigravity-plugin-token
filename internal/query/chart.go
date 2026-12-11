package query

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

var modelMarkers = []rune{'●', '▲', '◆', '■', '★', '✚'}

// FormatChart renders res as a terminal report composed of:
//  1. Query metadata header
//  2. Vertical eighth-block stacked bar chart of token usage by type (clamped to latest 14d)
//  3. Compact horizontal stacked bar + inline summary for token breakdown by type
//  4. Summary, per-model breakdown table, and notice footers.
//
// It returns "" if res is nil.
func FormatChart(res *Result) string {
	if res == nil {
		return ""
	}

	useColor := !res.NoColor
	contentWidth := resolveContentWidth(res.Width)
	baseHeight := resolveGraphHeight(res.Height, maxInt(1, len(res.ModelSeries)))

	var b strings.Builder
	writeResultHeader(&b, res)

	b.WriteString(renderTokenTypeBarChart(res, useColor, contentWidth, baseHeight))
	b.WriteString(renderTokenTypeStackedBarAndTable(res, useColor, contentWidth))
	writeChartFooter(&b, res, contentWidth)
	return b.String()
}

// FormatCSV renders res as RFC4180-compatible CSV with UTC RFC3339 bucket
// timestamps and explicit "null" values for unobserved token fields.
// It returns "" if res is nil.
func FormatCSV(res *Result) string {
	if res == nil {
		return ""
	}

	var b strings.Builder
	b.WriteString("start,end,tokens,token_events")
	if res.Agg == "all" {
		b.WriteString(",tokens_sum,tokens_avg,tokens_max,tokens_min")
	}
	for _, ms := range res.ModelSeries {
		b.WriteString("," + csvEscape("model:"+ms.Model))
	}
	b.WriteString("\n")
	for rowIdx, row := range res.Buckets {
		tokensStr := "null"
		if row.Tokens != nil {
			tokensStr = strconv.FormatFloat(*row.Tokens, 'f', -1, 64)
		}
		fmt.Fprintf(&b, "%s,%s,%s,%d",
			row.Start.Format(time.RFC3339),
			row.End.Format(time.RFC3339),
			tokensStr,
			row.TokenEvents,
		)
		if res.Agg == "all" {
			for _, p := range []*float64{row.TokensSum, row.TokensAvg, row.TokensMax, row.TokensMin} {
				b.WriteString("," + csvFloat(p))
			}
		}
		for _, ms := range res.ModelSeries {
			var p *float64
			if rowIdx < len(ms.Values) {
				p = ms.Values[rowIdx]
			}
			b.WriteString("," + csvFloat(p))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func isDailyBucket(bucketLabel string) bool {
	return bucketLabel == "1d" || strings.HasSuffix(bucketLabel, "d") || strings.HasSuffix(bucketLabel, "w")
}

func formatCompactNumber(v float64) string {
	if math.Abs(v) < 0.05 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}

	var out string
	switch {
	case v >= 1e9:
		out = fmt.Sprintf("%.1fB", v/1e9)
	case v >= 1e6:
		out = fmt.Sprintf("%.1fM", v/1e6)
	case v >= 1e3:
		out = fmt.Sprintf("%.1fK", v/1e3)
	case math.Abs(v-math.Round(v)) < 0.05:
		out = fmt.Sprintf("%.0f", math.Round(v))
	default:
		out = fmt.Sprintf("%.1f", v)
	}

	if neg {
		return "-" + out
	}
	return out
}
