package query

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

const stackedBarWidth = 50

// Segment describes a single slice of a horizontal stacked bar chart.
type Segment struct {
	Label string
	Value float64
	Glyph string
	Color string
}

// RenderStackedBar renders a horizontal stacked bar of total width `width` using the
// largest-remainder allocation method, followed by an inline percentage legend.
// Tiny non-zero segments are clamped to at least 1 character so they remain visible.
func RenderStackedBar(segments []Segment, width int, useColor bool) string {
	var total float64
	for _, s := range segments {
		total += s.Value
	}
	if total <= 0 || width <= 0 || len(segments) == 0 {
		return ""
	}

	// Largest remainder method so widths sum cleanly to `width`.
	type alloc struct {
		idx       int
		chars     int
		remainder float64
	}
	allocs := make([]alloc, len(segments))
	used := 0
	for i, s := range segments {
		exact := (s.Value / total) * float64(width)
		whole := int(math.Floor(exact))
		if whole == 0 && s.Value > 0 {
			whole = 1 // ensure tiny non-zero slices remain visible
		}
		allocs[i] = alloc{idx: i, chars: whole, remainder: exact - float64(whole)}
		used += whole
	}

	// Distribute leftover remainder or trim excess from minimum-1 clamping.
	sort.Slice(allocs, func(i, j int) bool {
		return allocs[i].remainder > allocs[j].remainder
	})
	for i := 0; used < width; i = (i + 1) % len(allocs) {
		allocs[i].chars++
		used++
	}
	for i := len(allocs) - 1; used > width && i >= 0; i-- {
		if allocs[i].chars > 1 {
			allocs[i].chars--
			used--
		}
	}

	// Restore original slice order.
	widths := make([]int, len(segments))
	for _, a := range allocs {
		widths[a.idx] = a.chars
	}

	var b strings.Builder

	// Render bar.
	for i, s := range segments {
		if widths[i] <= 0 {
			continue
		}
		if useColor && s.Color != "" {
			b.WriteString(s.Color)
			b.WriteString(strings.Repeat(s.Glyph, widths[i]))
			b.WriteString(ansiReset)
		} else {
			b.WriteString(strings.Repeat(s.Glyph, widths[i]))
		}
	}
	b.WriteByte('\n')

	// Render inline legend.
	legend := make([]string, 0, len(segments))
	for _, s := range segments {
		pct := (s.Value / total) * 100
		if useColor && s.Color != "" {
			legend = append(legend, fmt.Sprintf("%s%s%s %s %.1f%%", s.Color, s.Glyph, ansiReset, s.Label, pct))
		} else {
			legend = append(legend, fmt.Sprintf("%s %s %.1f%%", s.Glyph, s.Label, pct))
		}
	}
	b.WriteString(strings.Join(legend, "  "))
	b.WriteByte('\n')

	return b.String()
}

// renderTokenTypeStackedBarAndTable renders the token breakdown by type
// (Cache Read, Input, Output) as a horizontal stacked bar + inline legend
// paired with a width-aligned summary table.
func renderTokenTypeStackedBarAndTable(res *Result, useColor bool, contentWidth int) string {
	sp := res.TokenSplit
	total := sp.InputTokens + sp.CacheReadTokens + sp.OutputTokens
	if sp.Steps == 0 && total == 0 {
		return ""
	}
	if contentWidth <= 0 {
		contentWidth = stackedBarWidth
	}

	segments := []Segment{
		{Label: "Cache Read", Value: float64(sp.CacheReadTokens), Glyph: "█", Color: ansiGreen},
		{Label: "Input", Value: float64(sp.InputTokens), Glyph: "▓", Color: ansiBlue},
		{Label: "Output", Value: float64(sp.OutputTokens), Glyph: "▒", Color: ansiYellow},
	}
	if useColor {
		for i := range segments {
			segments[i].Glyph = "█"
		}
	}

	var b strings.Builder
	b.WriteString("\nToken Breakdown by Type\n")
	b.WriteString(RenderStackedBar(segments, contentWidth, useColor))

	hit := 0.0
	if denom := sp.InputTokens + sp.CacheReadTokens; denom > 0 {
		hit = float64(sp.CacheReadTokens) / float64(denom) * 100.0
	}

	pct := func(v float64) float64 {
		if total <= 0 {
			return 0
		}
		return v / float64(total) * 100.0
	}

	totalStr := formatInt64(total)
	totalRight := fmt.Sprintf("%s steps (cache hit %.0f%%)", formatInt64(int64(sp.Steps)), hit)

	wType := 12
	wTokens := maxInt(len("Tokens"), maxInt(len(totalStr), 12))
	wShare := maxInt(len("Share"), maxInt(runeLen(totalRight), 6))

	if extra := (contentWidth - 6) - (wType + wTokens + wShare); extra > 0 {
		addType := extra * 40 / 100
		addTokens := extra * 30 / 100
		addShare := extra - addType - addTokens
		wType += addType
		wTokens += addTokens
		wShare += addShare
	}

	sep := strings.Repeat("─", wType) + "─┼─" + strings.Repeat("─", wTokens) + "─┼─" + strings.Repeat("─", wShare)

	fmt.Fprintf(&b, "\n%s | %s | %s\n",
		padRightRunes("Type", wType),
		padLeftRunes("Tokens", wTokens),
		padLeftRunes("Share", wShare),
	)
	b.WriteString(sep)
	b.WriteByte('\n')
	for _, s := range segments {
		swatch := s.Glyph
		if useColor {
			swatch = s.Color + s.Glyph + ansiReset
		}
		labelCell := swatch + " " + padRightRunes(s.Label, wType-2)
		fmt.Fprintf(&b, "%s | %s | %s\n",
			labelCell,
			padLeftRunes(formatInt64(int64(s.Value)), wTokens),
			padLeftRunes(fmt.Sprintf("%.0f%%", pct(s.Value)), wShare),
		)
	}
	b.WriteString(sep)
	b.WriteByte('\n')
	fmt.Fprintf(&b, "%s | %s | %s\n",
		padRightRunes("Total", wType),
		padLeftRunes(totalStr, wTokens),
		padLeftRunes(totalRight, wShare),
	)

	return b.String()
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
