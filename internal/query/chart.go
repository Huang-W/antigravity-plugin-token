package query

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var ansiEscapeRegexp = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripANSI(s string) string {
	return ansiEscapeRegexp.ReplaceAllString(s, "")
}

func visibleRuneLen(s string) int {
	return runeLen(stripANSI(s))
}

func writeBoxTop(b *strings.Builder, boxWidth int) {
	b.WriteString("╭" + strings.Repeat("─", maxInt(0, boxWidth-2)) + "╮\n")
}

func writeBoxDivider(b *strings.Builder, boxWidth int) {
	b.WriteString("├" + strings.Repeat("─", maxInt(0, boxWidth-2)) + "┤\n")
}

func writeBoxBottom(b *strings.Builder, boxWidth int) {
	b.WriteString("╰" + strings.Repeat("─", maxInt(0, boxWidth-2)) + "╯\n")
}

func writeBoxLine(b *strings.Builder, line string, innerWidth int) {
	vis := visibleRuneLen(line)
	if vis > innerWidth && !strings.Contains(line, "\x1b[") {
		line = truncateRunes(line, innerWidth)
		vis = runeLen(line)
	}
	b.WriteString("│ ")
	b.WriteString(line)
	if pad := innerWidth - vis; pad > 0 {
		b.WriteString(strings.Repeat(" ", pad))
	}
	b.WriteString(" │\n")
}

func writeBoxSection(b *strings.Builder, content string, innerWidth int) {
	trimmed := strings.TrimSuffix(content, "\n")
	for _, line := range strings.Split(trimmed, "\n") {
		writeBoxLine(b, line, innerWidth)
	}
}

var modelMarkers = []rune{'●', '▲', '◆', '■', '★', '✚'}

// FormatChart renders res as a boxed terminal report composed of:
//  1. Query metadata header
//  2. Vertical eighth-block stacked bar chart of token usage by type (clamped to latest 14d)
//  3. Compact horizontal stacked bar + inline summary + token summary line
//  4. Per-model breakdown table and optional notice footers.
//
// It returns "" if res is nil.
func FormatChart(res *Result) string {
	if res == nil {
		return ""
	}

	useColor := !res.NoColor
	boxWidth := resolveContentWidth(res.Width)
	innerWidth := maxInt(1, boxWidth-4)
	baseHeight := resolveGraphHeight(res.Height, maxInt(1, len(res.ModelSeries)))

	var sections []string

	var hdr strings.Builder
	writeResultHeader(&hdr, res)
	if s := hdr.String(); s != "" {
		sections = append(sections, s)
	}

	if barChart := renderTokenTypeBarChart(res, useColor, innerWidth, baseHeight); barChart != "" {
		sections = append(sections, barChart)
	}

	var breakdown strings.Builder
	breakdown.WriteString(renderTokenTypeStackedBarAndTable(res, useColor, innerWidth))
	writeChartTokenSummary(&breakdown, res)
	if s := breakdown.String(); s != "" {
		sections = append(sections, s)
	}

	if len(res.Models) > 0 {
		var models strings.Builder
		writeChartModelTable(&models, res, innerWidth)
		if s := models.String(); s != "" {
			sections = append(sections, s)
		}
	}

	if strings.TrimSpace(res.Notice) != "" {
		var notice strings.Builder
		writeNotice(&notice, res)
		if s := strings.TrimPrefix(notice.String(), "\n"); s != "" {
			sections = append(sections, s)
		}
	}

	var b strings.Builder
	writeBoxTop(&b, boxWidth)
	for i, sec := range sections {
		if i > 0 {
			writeBoxDivider(&b, boxWidth)
		}
		writeBoxSection(&b, sec, innerWidth)
	}
	writeBoxBottom(&b, boxWidth)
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
