package query

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/guptarohit/asciigraph"
)

const maxGraphWindowDays = 14

// ANSI foreground color codes shared across token graph and stacked bar renderers.
const (
	ansiReset  = "\033[0m"
	ansiRed    = "\033[31m"
	ansiGreen  = "\033[32m"
	ansiYellow = "\033[33m"
	ansiBlue   = "\033[34m"
)

// seriesBaseColors assigns base ANSI colors to up to 4 model series (top 3 + "other").
var seriesBaseColors = []asciigraph.AnsiColor{
	asciigraph.Blue,
	asciigraph.Green,
	asciigraph.Yellow,
	asciigraph.Red,
}

// clampBucketsTo14Days restricts plotted buckets and series values to the latest 14 days
// whenever the full query span exceeds 15 days (14 days + up to 1 partial day of local-midnight
// bucket alignment). ModelSeries.TotalTokens is preserved from the full window.
func clampBucketsTo14Days(buckets []BucketRow, series []ModelSeries) ([]BucketRow, []ModelSeries, bool) {
	n := len(buckets)
	if n == 0 {
		return buckets, series, false
	}
	span := buckets[n-1].End.Sub(buckets[0].Start)
	if span <= (maxGraphWindowDays+1)*24*time.Hour {
		return buckets, series, false
	}

	cutoff := buckets[n-1].End.Add(-maxGraphWindowDays * 24 * time.Hour)
	startIdx := 0
	for startIdx < n-1 && !buckets[startIdx].End.After(cutoff) {
		startIdx++
	}
	if startIdx == 0 {
		return buckets, series, false
	}

	clampedBuckets := buckets[startIdx:]
	clampedSeries := make([]ModelSeries, len(series))
	for i, ms := range series {
		var vals []*float64
		if startIdx < len(ms.Values) {
			vals = ms.Values[startIdx:]
		}
		clampedSeries[i] = ModelSeries{
			Model:       ms.Model,
			TotalTokens: ms.TotalTokens,
			Values:      vals,
		}
	}
	return clampedBuckets, clampedSeries, true
}

// interpolateSeries linearly resamples values to width samples, matching asciigraph's
// endpoint-preserving interpolation without propagating NaNs.
func interpolateSeries(values []float64, width int) []float64 {
	if len(values) == 0 || width <= 0 {
		return nil
	}
	out := make([]float64, width)
	if width == 1 || len(values) == 1 {
		for i := range out {
			out[i] = values[0]
		}
		return out
	}

	springFactor := float64(len(values)-1) / float64(width-1)
	out[0] = values[0]
	for i := 1; i < width-1; i++ {
		spring := float64(i) * springFactor
		before := int(math.Floor(spring))
		after := int(math.Ceil(spring))
		atPoint := spring - float64(before)
		out[i] = values[before] + (values[after]-values[before])*atPoint
	}
	out[width-1] = values[len(values)-1]
	return out
}

// buildStackedSeries orders series bottom-to-top by descending TotalTokens (including "other"),
// pre-interpolates each series to plotWidth columns, stacks them cumulatively, and enforces
// at least 1 grid row of separation between active layers while setting zero-contribution upper
// layers to NaN so lines never overlap.
func buildStackedSeries(series []ModelSeries, numBuckets, plotWidth, baseHeight int) (ordered []ModelSeries, data [][]float64, height int, upperBound float64, observed int) {
	ordered = make([]ModelSeries, len(series))
	copy(ordered, series)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].TotalTokens != ordered[j].TotalTokens {
			return ordered[i].TotalTokens > ordered[j].TotalTokens
		}
		return ordered[i].Model < ordered[j].Model
	})

	interpRaw := make([][]float64, len(ordered))
	for si, ms := range ordered {
		raw := make([]float64, numBuckets)
		for bi := 0; bi < numBuckets; bi++ {
			if bi < len(ms.Values) && ms.Values[bi] != nil {
				observed++
				if *ms.Values[bi] > 0 {
					raw[bi] = *ms.Values[bi]
				}
			}
		}
		interpRaw[si] = interpolateSeries(raw, plotWidth)
	}

	cum := make([][]float64, len(ordered))
	maxVal := 0.0
	for si := range ordered {
		cum[si] = make([]float64, plotWidth)
		for x := 0; x < plotWidth; x++ {
			v := interpRaw[si][x]
			if si > 0 {
				v += cum[si-1][x]
			}
			cum[si][x] = v
			if v > maxVal {
				maxVal = v
			}
		}
	}

	data = make([][]float64, len(ordered))
	for si := range ordered {
		data[si] = make([]float64, plotWidth)
	}

	if maxVal <= 0 {
		for si := 1; si < len(ordered); si++ {
			for x := 0; x < plotWidth; x++ {
				data[si][x] = math.NaN()
			}
		}
		return ordered, data, baseHeight, 1, observed
	}

	minRowGap := 1
	if baseHeight >= minGraphHeight {
		minRowGap = 2
	}

	rowStep := maxVal / float64(baseHeight)
	maxRow := baseHeight
	for x := 0; x < plotWidth; x++ {
		prevRow := -1
		for si := range ordered {
			if si > 0 && interpRaw[si][x] <= 0 {
				data[si][x] = math.NaN()
				continue
			}
			r := int(math.Round(cum[si][x] / rowStep))
			if prevRow < 0 {
				if r < 0 {
					r = 0
				}
			} else if r < prevRow+minRowGap {
				r = prevRow + minRowGap
			}
			prevRow = r
			data[si][x] = float64(r) * rowStep
			if r > maxRow {
				maxRow = r
			}
		}
	}

	return ordered, data, maxRow, float64(maxRow) * rowStep, observed
}

// renderTokenModelGraph renders token usage by model over time using asciigraph.PlotMany,
// asciigraph.SeriesColors (base colors), and asciigraph.SeriesLegends.
func renderTokenModelGraph(res *Result, useColor bool, contentWidth, baseHeight int) string {
	var b strings.Builder

	buckets, series, clamped := clampBucketsTo14Days(res.Buckets, res.ModelSeries)
	title := fmt.Sprintf("Tokens by Model (%s)", res.Agg)
	if clamped {
		title = fmt.Sprintf("Tokens by Model (%s, last %dd)", res.Agg, maxGraphWindowDays)
	}
	fmt.Fprintf(&b, "\n%s\n", title)

	if len(buckets) == 0 {
		b.WriteString("(no buckets)\n")
		return b.String()
	}

	if len(series) == 0 {
		vals := make([]*float64, len(buckets))
		for i, row := range buckets {
			vals[i] = row.Tokens
		}
		series = []ModelSeries{{
			Model:       "all",
			TotalTokens: res.TokenSplit.TotalTokens,
			Values:      vals,
		}}
	}

	maxCombined := 0.0
	for bi := range buckets {
		bucketSum := 0.0
		for _, ms := range series {
			if bi < len(ms.Values) && ms.Values[bi] != nil && *ms.Values[bi] > 0 {
				bucketSum += *ms.Values[bi]
			}
		}
		if bucketSum > maxCombined {
			maxCombined = bucketSum
		}
	}

	leftPad := len(formatCompactNumber(maxCombined)) + 3
	if leftPad < 8 {
		leftPad = 8
	}
	xRightOverhang := 0
	if len(buckets) >= 2 {
		xRightOverhang = 5
	}
	plotWidth := contentWidth - leftPad - xRightOverhang
	if plotWidth < 36 {
		plotWidth = 36
	}

	ordered, data, height, upperBound, observedPoints := buildStackedSeries(series, len(buckets), plotWidth, baseHeight)
	if observedPoints == 0 {
		b.WriteString("(no token data in this window)\n")
		return b.String()
	}

	var totalAll int64
	for _, ms := range ordered {
		totalAll += ms.TotalTokens
	}

	legends := make([]string, len(ordered))
	colors := make([]asciigraph.AnsiColor, len(ordered))
	for si, ms := range ordered {
		share := ""
		if totalAll > 0 {
			share = fmt.Sprintf(", %.0f%%", float64(ms.TotalTokens)/float64(totalAll)*100.0)
		}
		legends[si] = fmt.Sprintf("%s (%s%s)", ms.Model, formatCompactNumber(float64(ms.TotalTokens)), share)
		colors[si] = seriesBaseColors[si%len(seriesBaseColors)]
	}

	opts := []asciigraph.Option{
		asciigraph.Height(height),
		asciigraph.LowerBound(0),
		asciigraph.UpperBound(upperBound),
		asciigraph.YAxisValueFormatter(func(v float64) string {
			return formatCompactNumber(v)
		}),
		asciigraph.SeriesLegends(legends...),
	}

	if useColor {
		opts = append(opts, asciigraph.SeriesColors(colors...))
	}

	daily := isDailyBucket(res.Bucket)
	dateLayout := "01-02 15:04"
	if daily {
		dateLayout = "2006-01-02"
	}

	if len(buckets) >= 2 {
		tickCount := 3
		if plotWidth >= 80 && len(buckets) >= 5 {
			tickCount = 5
		}
		opts = append(opts,
			asciigraph.XAxisRange(0, float64(len(buckets)-1)),
			asciigraph.XAxisTickCount(tickCount),
			asciigraph.XAxisValueFormatter(func(v float64) string {
				idx := int(math.Round(v))
				if idx < 0 {
					idx = 0
				}
				if idx >= len(buckets) {
					idx = len(buckets) - 1
				}
				return buckets[idx].Start.Format(dateLayout)
			}),
		)
	}

	plot := asciigraph.PlotMany(data, opts...)
	if !useColor {
		// asciigraph.addLegends unconditionally wraps legend swatches with Default ("\033[0m").
		plot = strings.ReplaceAll(plot, ansiReset, "")
	}
	b.WriteString(plot)
	b.WriteByte('\n')
	return b.String()
}
