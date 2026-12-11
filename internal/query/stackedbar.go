package query

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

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
	b.WriteByte('\n')

	// Render inline legend.
	legend := make([]string, 0, len(segments))
	for _, s := range segments {
		pct := (s.Value / total) * 100
		if useColor && s.Color != "" {
			legend = append(legend, fmt.Sprintf("%s%s%s %s %.1f%% (%s)", s.Color, s.Glyph, ansiReset, s.Label, pct, formatCompactNumber(s.Value)))
		} else {
			legend = append(legend, fmt.Sprintf("%s %s %.1f%% (%s)", s.Glyph, s.Label, pct, formatCompactNumber(s.Value)))
		}
	}
	b.WriteString(strings.Join(legend, "  "))
	b.WriteByte('\n')

	return b.String()
}

// renderTokenTypeStackedBarAndTable renders the token breakdown by type
// (Cache Read, Input, Output) as a compact header + horizontal stacked bar + inline legend.
func renderTokenTypeStackedBarAndTable(res *Result, useColor bool, contentWidth int) string {
	sp := res.TokenSplit
	total := sp.InputTokens + sp.CacheReadTokens + sp.OutputTokens
	if sp.Steps == 0 && total == 0 {
		return ""
	}
	if contentWidth <= 0 {
		contentWidth = stackedBarWidth
	}

	cacheColor, inputColor, outputColor := ansiGreen, ansiBlue, ansiYellow
	if !useColor {
		cacheColor, inputColor, outputColor = ansiGrayDark, ansiGrayMid, ansiGrayLight
	}
	segments := []Segment{
		{Label: "Cache Read", Value: float64(sp.CacheReadTokens), Glyph: "█", Color: cacheColor},
		{Label: "Input", Value: float64(sp.InputTokens), Glyph: "█", Color: inputColor},
		{Label: "Output", Value: float64(sp.OutputTokens), Glyph: "█", Color: outputColor},
	}

	hit := 0.0
	if denom := sp.InputTokens + sp.CacheReadTokens; denom > 0 {
		hit = float64(sp.CacheReadTokens) / float64(denom) * 100.0
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Token Breakdown by Type (%s total | %s steps | cache hit %.0f%%)\n",
		formatCompactNumber(float64(total)),
		formatInt64(int64(sp.Steps)),
		hit,
	)
	b.WriteString(RenderStackedBar(segments, contentWidth, true))

	return b.String()
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
