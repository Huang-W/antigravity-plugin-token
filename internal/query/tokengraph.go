package query

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

var lowerBlocks = []rune{' ', '▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

type barLayerStyle struct {
	color string
	glyph rune
}

var tokenBarLayers = [3]barLayerStyle{
	{color: ansiGreen, glyph: '█'},  // Cache Read
	{color: ansiBlue, glyph: '▓'},   // Input
	{color: ansiYellow, glyph: '▒'}, // Output
}

var tokenBarGrayLayers = [3]barLayerStyle{
	{color: ansiGrayDark, glyph: '█'},  // Cache Read
	{color: ansiGrayMid, glyph: '█'},   // Input
	{color: ansiGrayLight, glyph: '█'}, // Output
}

func tokenBarPalette(useColor bool) [3]barLayerStyle {
	if useColor {
		return tokenBarLayers
	}
	return tokenBarGrayLayers
}

type tokenBarCol struct {
	start    time.Time
	cache    float64
	input    float64
	output   float64
	observed bool
}

func (c tokenBarCol) total() float64 {
	return c.cache + c.input + c.output
}

// clampBucketsTo14Days restricts plotted buckets to the latest 14 days whenever
// the full query span exceeds 15 days (14 days + up to 1 partial day of local-midnight
// bucket alignment).
func clampBucketsTo14Days(buckets []BucketRow) ([]BucketRow, bool) {
	n := len(buckets)
	if n == 0 {
		return buckets, false
	}
	span := buckets[n-1].End.Sub(buckets[0].Start)
	if span <= (maxGraphWindowDays+1)*24*time.Hour {
		return buckets, false
	}

	cutoff := buckets[n-1].End.Add(-maxGraphWindowDays * 24 * time.Hour)
	startIdx := 0
	for startIdx < n-1 && !buckets[startIdx].End.After(cutoff) {
		startIdx++
	}
	if startIdx == 0 {
		return buckets, false
	}
	return buckets[startIdx:], true
}

func extractBucketLayers(row BucketRow, res *Result) tokenBarCol {
	col := tokenBarCol{start: row.Start}
	if row.Tokens == nil {
		return col
	}
	col.observed = true
	val := *row.Tokens
	if val <= 0 {
		return col
	}

	switch res.Metric {
	case "cache_read":
		col.cache = val
		return col
	case "input":
		col.input = val
		return col
	case "output":
		col.output = val
		return col
	}

	rawSum := float64(row.CacheReadTokens + row.InputTokens + row.OutputTokens)
	if rawSum > 0 {
		scale := 1.0
		if res.Agg != "sum" && res.Agg != "" {
			scale = val / rawSum
		}
		col.cache = float64(row.CacheReadTokens) * scale
		col.input = float64(row.InputTokens) * scale
		col.output = float64(row.OutputTokens) * scale
		return col
	}

	// Fallback for synthetic buckets without per-bucket type counters.
	sp := res.TokenSplit
	spSum := float64(sp.CacheReadTokens + sp.InputTokens + sp.OutputTokens)
	if spSum > 0 {
		col.cache = val * float64(sp.CacheReadTokens) / spSum
		col.input = val * float64(sp.InputTokens) / spSum
		col.output = val * float64(sp.OutputTokens) / spSum
		return col
	}

	col.cache = val
	return col
}

func groupBarColumns(cols []tokenBarCol, maxCols int) []tokenBarCol {
	if len(cols) <= maxCols || maxCols <= 0 {
		return cols
	}
	grouped := make([]tokenBarCol, maxCols)
	for i := 0; i < maxCols; i++ {
		startIdx := i * len(cols) / maxCols
		endIdx := (i + 1) * len(cols) / maxCols
		if endIdx <= startIdx {
			endIdx = startIdx + 1
		}
		g := tokenBarCol{start: cols[startIdx].start}
		for j := startIdx; j < endIdx && j < len(cols); j++ {
			if cols[j].observed {
				g.observed = true
			}
			g.cache += cols[j].cache
			g.input += cols[j].input
			g.output += cols[j].output
		}
		grouped[i] = g
	}
	return grouped
}

// allocateSubHeights distributes totalSub eighth-block units across the 3 layers
// using largest-remainder allocation, ensuring each non-zero layer gets at least
// 1 eighth when totalSub permits.
func allocateSubHeights(vals [3]float64, totalSub int) [3]int {
	var out [3]int
	if totalSub <= 0 {
		return out
	}
	sum := vals[0] + vals[1] + vals[2]
	if sum <= 0 {
		return out
	}

	type alloc struct {
		idx       int
		units     int
		remainder float64
	}
	allocs := make([]alloc, 0, 3)
	used := 0
	for i, v := range vals {
		if v <= 0 {
			continue
		}
		exact := (v / sum) * float64(totalSub)
		whole := int(math.Floor(exact))
		if whole == 0 {
			whole = 1
		}
		allocs = append(allocs, alloc{idx: i, units: whole, remainder: exact - float64(whole)})
		used += whole
	}

	sort.Slice(allocs, func(i, j int) bool {
		if allocs[i].remainder != allocs[j].remainder {
			return allocs[i].remainder > allocs[j].remainder
		}
		return allocs[i].idx < allocs[j].idx
	})

	for i := 0; used < totalSub && len(allocs) > 0; i = (i + 1) % len(allocs) {
		allocs[i].units++
		used++
	}
	for used > totalSub {
		trimmed := false
		for i := len(allocs) - 1; i >= 0 && used > totalSub; i-- {
			if allocs[i].units > 1 {
				allocs[i].units--
				used--
				trimmed = true
			}
		}
		if !trimmed {
			for i := len(allocs) - 1; i >= 0 && used > totalSub; i-- {
				if allocs[i].units > 0 {
					allocs[i].units--
					used--
				}
			}
		}
	}

	for _, a := range allocs {
		out[a.idx] = a.units
	}
	return out
}

func dominantLayerInCell(e1, e2, e3, lo, hi int) int {
	if e3 <= lo {
		return -1
	}
	bounds := [3][2]int{{0, e1}, {e1, e2}, {e2, e3}}
	bestIdx := -1
	bestOverlap := 0
	for i, b := range bounds {
		s := maxInt(b[0], lo)
		e := minInt(b[1], hi)
		if e-s > bestOverlap {
			bestOverlap = e - s
			bestIdx = i
		}
	}
	return bestIdx
}

func outputCapRow(e1, e2, e3, height int) (capRow, capFill int) {
	if e3 <= e2 || e3 <= 8 {
		return -1, 0
	}
	for r := 0; r < height; r++ {
		if dominantLayerInCell(e1, e2, e3, r*8, (r+1)*8) == 2 {
			return -1, 0
		}
	}
	topRow := (e3 - 1) / 8
	if e3 == (topRow+1)*8 && topRow+1 < height {
		return topRow + 1, 1
	}
	if topRow == height-1 && e3 == height*8 {
		return topRow, 1
	}
	return topRow, e3 - topRow*8
}

func renderBarCell(e1, e2, e3, lo, hi, barWidth int, useColor bool, forceOutputFill int) string {
	palette := tokenBarPalette(useColor)
	if forceOutputFill > 0 {
		st := palette[2]
		if forceOutputFill > 8 {
			forceOutputFill = 8
		}
		return st.color + strings.Repeat(string(lowerBlocks[forceOutputFill]), barWidth) + ansiReset
	}

	bestIdx := dominantLayerInCell(e1, e2, e3, lo, hi)
	if bestIdx < 0 {
		return strings.Repeat(" ", barWidth)
	}
	st := palette[bestIdx]

	if e3 >= hi {
		return st.color + strings.Repeat("█", barWidth) + ansiReset
	}
	fill := e3 - lo
	if fill < 1 {
		fill = 1
	}
	if fill > 8 {
		fill = 8
	}
	return st.color + strings.Repeat(string(lowerBlocks[fill]), barWidth) + ansiReset
}

func selectBarTicks(n, axisWidth int) []int {
	if n <= 0 {
		return nil
	}
	if n == 1 {
		return []int{0}
	}
	count := 3
	if axisWidth < 30 {
		count = 2
	} else if axisWidth >= 60 && n >= 5 {
		count = 5
	}
	if count > n {
		count = n
	}

	ticks := make([]int, 0, count)
	seen := make(map[int]bool, count)
	for i := 0; i < count; i++ {
		idx := int(math.Round(float64(i) * float64(n-1) / float64(count-1)))
		if !seen[idx] {
			seen[idx] = true
			ticks = append(ticks, idx)
		}
	}
	return ticks
}

// renderTokenTypeBarChart renders token usage by type (Cache Read, Input, Output)
// over time as a vertical eighth-block stacked bar chart.
func renderTokenTypeBarChart(res *Result, useColor bool, contentWidth, height int) string {
	var b strings.Builder

	buckets, clamped := clampBucketsTo14Days(res.Buckets)
	title := fmt.Sprintf("Tokens by Type (%s)", res.Agg)
	if clamped {
		title = fmt.Sprintf("Tokens by Type (%s, last %dd)", res.Agg, maxGraphWindowDays)
	}
	fmt.Fprintf(&b, "%s\n", title)

	if len(buckets) == 0 {
		b.WriteString("(no buckets)\n")
		return b.String()
	}

	cols := make([]tokenBarCol, len(buckets))
	observedCount := 0
	for i, row := range buckets {
		cols[i] = extractBucketLayers(row, res)
		if cols[i].observed {
			observedCount++
		}
	}
	if observedCount == 0 {
		b.WriteString("(no token data in this window)\n")
		return b.String()
	}

	maxVal := 0.0
	for _, c := range cols {
		if t := c.total(); t > maxVal {
			maxVal = t
		}
	}
	if maxVal <= 0 {
		maxVal = 1
	}

	yLabelWidth := len(formatCompactNumber(maxVal))
	if yLabelWidth < 5 {
		yLabelWidth = 5
	}
	prefixWidth := yLabelWidth + 2
	plotWidth := contentWidth - prefixWidth
	if plotWidth < 20 {
		plotWidth = 20
	}

	if len(cols) > plotWidth {
		cols = groupBarColumns(cols, plotWidth)
		maxVal = 0
		for _, c := range cols {
			if t := c.total(); t > maxVal {
				maxVal = t
			}
		}
		if maxVal <= 0 {
			maxVal = 1
		}
	}

	n := len(cols)
	gap := 0
	barWidth := 1
	if n == 1 {
		barWidth = minInt(8, plotWidth)
	} else if plotWidth >= 2*n-1 {
		gap = 1
		barWidth = minInt(8, (plotWidth-(n-1)*gap)/n)
		if barWidth < 1 {
			barWidth = 1
		}
	}
	axisWidth := n*barWidth + (n-1)*gap

	if height < 4 {
		height = 4
	}
	totalSubMax := height * 8
	e1 := make([]int, n)
	e2 := make([]int, n)
	e3 := make([]int, n)
	capRows := make([]int, n)
	capFills := make([]int, n)
	for i, c := range cols {
		capRows[i] = -1
		tot := c.total()
		if tot <= 0 {
			continue
		}
		barSub := int(math.Round((tot / maxVal) * float64(totalSubMax)))
		if barSub < 1 {
			barSub = 1
		}
		if barSub > totalSubMax {
			barSub = totalSubMax
		}
		subs := allocateSubHeights([3]float64{c.cache, c.input, c.output}, barSub)
		e1[i] = subs[0]
		e2[i] = subs[0] + subs[1]
		e3[i] = subs[0] + subs[1] + subs[2]
		capRows[i], capFills[i] = outputCapRow(e1[i], e2[i], e3[i], height)
	}

	tickStep := maxInt(2, height/4)
	labelRow := make(map[int]string)
	labelRow[height-1] = formatCompactNumber(maxVal)
	for r := height - 1 - tickStep; r >= 1; r -= tickStep {
		v := maxVal * float64(r+1) / float64(height)
		labelRow[r] = formatCompactNumber(v)
	}

	gapStr := strings.Repeat(" ", gap)
	for r := height - 1; r >= 0; r-- {
		lo := r * 8
		hi := (r + 1) * 8
		if lbl, ok := labelRow[r]; ok {
			fmt.Fprintf(&b, "%*s ┤", yLabelWidth, lbl)
		} else {
			fmt.Fprintf(&b, "%*s │", yLabelWidth, "")
		}

		var rowBuf strings.Builder
		for i := 0; i < n; i++ {
			if i > 0 && gap > 0 {
				rowBuf.WriteString(gapStr)
			}
			forceFill := 0
			if capRows[i] == r {
				forceFill = capFills[i]
			}
			rowBuf.WriteString(renderBarCell(e1[i], e2[i], e3[i], lo, hi, barWidth, useColor, forceFill))
		}
		b.WriteString(strings.TrimRight(rowBuf.String(), " "))
		b.WriteByte('\n')
	}

	ticks := selectBarTicks(n, axisWidth)
	tickPos := make(map[int]bool, len(ticks))
	for _, idx := range ticks {
		col := idx*(barWidth+gap) + barWidth/2
		tickPos[col] = true
	}

	fmt.Fprintf(&b, "%*s ┼", yLabelWidth, "0")
	for x := 0; x < plotWidth; x++ {
		if tickPos[x] {
			b.WriteRune('┬')
		} else {
			b.WriteRune('─')
		}
	}
	b.WriteByte('\n')

	daily := isDailyBucket(res.Bucket)
	dateLayout := "01-02 15:04"
	if daily {
		dateLayout = "2006-01-02"
	}

	totalLabelLineWidth := contentWidth
	labelCells := make([]rune, totalLabelLineWidth)
	for i := range labelCells {
		labelCells[i] = ' '
	}

	// Place endpoints first, then interior ticks, skipping collisions.
	orderedTicks := make([]int, 0, len(ticks))
	if len(ticks) > 0 {
		orderedTicks = append(orderedTicks, ticks[0])
		if len(ticks) > 1 {
			orderedTicks = append(orderedTicks, ticks[len(ticks)-1])
		}
		for i := 1; i < len(ticks)-1; i++ {
			orderedTicks = append(orderedTicks, ticks[i])
		}
	}

	occupied := make([]bool, totalLabelLineWidth)
	for _, idx := range orderedTicks {
		lbl := []rune(cols[idx].start.Format(dateLayout))
		center := prefixWidth + idx*(barWidth+gap) + barWidth/2
		start := center - len(lbl)/2
		if start < 0 {
			start = 0
		}
		if start+len(lbl) > totalLabelLineWidth {
			start = totalLabelLineWidth - len(lbl)
		}
		if start < 0 {
			continue
		}
		canPlace := true
		checkStart := maxInt(0, start-1)
		checkEnd := minInt(totalLabelLineWidth, start+len(lbl)+1)
		for pos := checkStart; pos < checkEnd; pos++ {
			if occupied[pos] {
				canPlace = false
				break
			}
		}
		if !canPlace {
			continue
		}
		for j, ch := range lbl {
			labelCells[start+j] = ch
			occupied[start+j] = true
		}
	}

	b.WriteString(strings.TrimRight(string(labelCells), " "))
	b.WriteByte('\n')

	b.WriteString(renderBarChartLegend(res.Metric, prefixWidth, contentWidth, useColor))
	b.WriteByte('\n')
	return b.String()
}

func renderBarChartLegend(metric string, prefixWidth, contentWidth int, useColor bool) string {
	type legendLayer struct {
		label string
		style barLayerStyle
	}
	palette := tokenBarPalette(useColor)
	var items []legendLayer
	switch metric {
	case "cache_read":
		items = []legendLayer{{label: "Cache Read", style: palette[0]}}
	case "input":
		items = []legendLayer{{label: "Input", style: palette[1]}}
	case "output":
		items = []legendLayer{{label: "Output", style: palette[2]}}
	default:
		items = []legendLayer{
			{label: "Cache Read", style: palette[0]},
			{label: "Input", style: palette[1]},
			{label: "Output", style: palette[2]},
		}
	}

	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = item.style.color + "█" + ansiReset + " " + item.label
	}
	legendCore := strings.Join(parts, "  ")
	indent := prefixWidth
	if contentWidth > 0 && indent+visibleRuneLen(legendCore) > contentWidth {
		indent = maxInt(0, contentWidth-visibleRuneLen(legendCore))
	}
	return strings.Repeat(" ", indent) + legendCore
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
