// Package query computes sliding-window token usage aggregations with explicit null gaps and formats results as charts, tables, CSV, or JSON.
package query

import (
	"time"

	"github.com/Huang-W/antigravity-plugin-token/internal/schema"
)

const (
	wideLegendWidth          = 78
	stackedBarWidth          = 50
	defaultTerminalWidth     = 88
	defaultTerminalHeight    = 30
	terminalHorizontalMargin = 4
	minContentWidth          = 50
	maxAutoContentWidth      = 96
	maxContentWidth          = 140
	minGraphHeight           = 10
	maxGraphHeight           = 14
	maxGraphWindowDays       = 14
)

// ANSI 256-color foreground codes shared across token graph and stacked bar renderers.
const (
	ansiReset     = "\033[0m"
	ansiGreen     = "\033[38;5;36m"
	ansiYellow    = "\033[38;5;214m"
	ansiBlue      = "\033[38;5;33m"
	ansiGrayDark  = "\033[38;5;240m"
	ansiGrayMid   = "\033[38;5;247m"
	ansiGrayLight = "\033[38;5;253m"
)

// Segment describes a single slice of a horizontal stacked bar chart.
type Segment struct {
	Label string
	Value float64
	Glyph string
	Color string
}

// Options configures a sliding-window token usage query.
type Options struct {
	// Agg specifies the token aggregation function: "sum", "avg", "max", "min", or "all" (defaults to "sum").
	Agg string
	// Window specifies the lookback duration ending at Now; values <= 0 query all available data.
	Window time.Duration
	// Bucket specifies the time bucket width; zero selects a width automatically via AutoBucket (negative values return an error).
	Bucket time.Duration
	// Metric selects which token counter to aggregate: "total", "input", "output", or "cache_read" (defaults to "total").
	Metric string
	// ModelFilter restricts token events to matching model names (substring or glob pattern).
	ModelFilter string
	// ByModel includes a per-model token usage breakdown in Result.Models when true.
	ByModel bool
	// PerModel populates Result.ModelSeries and plots a separate line per model on the same Tokens graph when true.
	PerModel bool
	// Now sets the query window end timestamp; the zero value defaults to the current UTC time.
	Now time.Time
	// Location selects the timezone for bucket alignment and labels. Nil inherits Now.Location()
	// (or time.Local when Now is zero).
	Location *time.Location
	// ConversationID restricts token events to a conversation ID (exact/prefix match, or glob with * or ?).
	ConversationID string
	// WindowLabel optionally overrides the Window label shown in the result (for example "today").
	WindowLabel string
	// NoColor switches chart output to the 256-color grayscale ANSI palette when true.
	NoColor bool
	// Width optionally overrides the target output width in columns (0 = auto-detect terminal width).
	Width int
	// Height optionally overrides the base token graph height in rows (0 = auto-detect terminal height).
	Height int
}

// BucketRow represents a single time-aligned bucket in the query output.
// Pointer fields omit `omitempty` so missing intervals serialize as explicit JSON null.
type BucketRow struct {
	// Start is the inclusive UTC start timestamp of the bucket.
	Start time.Time `json:"start"`
	// End is the exclusive UTC end timestamp of the bucket.
	End time.Time `json:"end"`
	// Tokens is the aggregated token metric for the bucket, or nil when no token events were observed.
	Tokens *float64 `json:"tokens"`
	// TokenEvents is the number of token events falling within the bucket.
	TokenEvents int `json:"token_events"`
	// CacheReadTokens, InputTokens, and OutputTokens accumulate per-bucket token types.
	CacheReadTokens int64 `json:"cache_read_tokens,omitempty"`
	InputTokens     int64 `json:"input_tokens,omitempty"`
	OutputTokens    int64 `json:"output_tokens,omitempty"`
	// TokensSum, TokensAvg, TokensMax, and TokensMin are populated for observed buckets when Agg is "all".
	TokensSum *float64 `json:"tokens_sum,omitempty"`
	TokensAvg *float64 `json:"tokens_avg,omitempty"`
	TokensMax *float64 `json:"tokens_max,omitempty"`
	TokensMin *float64 `json:"tokens_min,omitempty"`
}

// Summary aggregates statistics across non-null (observed) buckets only.
// Pointer fields omit `omitempty` so empty windows serialize as explicit JSON null.
type Summary struct {
	// ObservedBuckets is the count of buckets with a non-nil value.
	ObservedBuckets int `json:"observed_buckets"`
	// TotalBuckets is the total number of contiguous buckets in the query window.
	TotalBuckets int `json:"total_buckets"`
	// Sum is the sum of observed bucket values, or nil when ObservedBuckets is zero.
	Sum *float64 `json:"sum"`
	// Avg is the arithmetic mean of observed bucket values, or nil when ObservedBuckets is zero.
	Avg *float64 `json:"avg"`
	// Max is the maximum observed bucket value, or nil when ObservedBuckets is zero.
	Max *float64 `json:"max"`
	// Min is the minimum observed bucket value, or nil when ObservedBuckets is zero.
	Min *float64 `json:"min"`
}

// ModelBreakdown summarizes token usage for a single model across the query window.
type ModelBreakdown struct {
	// Model is the model identifier, or "(unknown)" when an event has no model name.
	Model string `json:"model"`
	// InputTokens is the cumulative input token count for the model.
	InputTokens int64 `json:"input_tokens"`
	// CacheReadTokens is the cumulative cache-read token count for the model.
	CacheReadTokens int64 `json:"cache_read_tokens"`
	// OutputTokens is the cumulative output token count for the model.
	OutputTokens int64 `json:"output_tokens"`
	// TotalTokens is the cumulative total token count for the model.
	TotalTokens int64 `json:"total_tokens"`
	// Steps is the number of token events recorded for the model.
	Steps int `json:"steps"`
}

// Result holds the complete output of a sliding-window query.
type Result struct {
	// Window is the formatted query window duration or "all".
	Window string `json:"window"`
	// Bucket is the formatted time bucket duration.
	Bucket string `json:"bucket"`
	// Agg is the normalized token aggregation name.
	Agg string `json:"agg"`
	// Metric is the normalized token metric name.
	Metric string `json:"metric"`
	// Buckets contains the contiguous time-ordered buckets covering the query window.
	Buckets []BucketRow `json:"buckets"`
	// TokenSummary summarizes token values across observed buckets.
	TokenSummary Summary `json:"token_summary"`
	// Models contains per-model token totals sorted by TotalTokens descending when Options.ByModel is true.
	Models []ModelBreakdown `json:"models,omitempty"`
	// ModelSeries contains per-bucket token series per model (capped at top 3 + "other") when Options.PerModel is true.
	ModelSeries []ModelSeries `json:"model_series,omitempty"`
	// Timezone is the abbreviation of the timezone used for bucket boundaries (for example "PST" or "UTC").
	Timezone string `json:"timezone,omitempty"`
	// ModelFilter echoes the applied model filter, if any.
	ModelFilter string `json:"model_filter,omitempty"`
	// ConversationID echoes the applied conversation filter, if any.
	ConversationID string `json:"conversation_id,omitempty"`
	// TokenSplit summarizes input, cache-read, and output tokens across all matched events.
	TokenSplit TokenSplit `json:"token_split"`
	// Notice is an optional human-readable warning appended to rendered output.
	Notice string `json:"notice,omitempty"`
	// NoColor switches rendered chart output to the 256-color grayscale ANSI palette.
	NoColor bool `json:"-"`
	// Width optionally overrides the target output width in columns (0 = auto-detect).
	Width int `json:"-"`
	// Height optionally overrides the base token graph height in rows (0 = auto-detect).
	Height int `json:"-"`
}

// TokenSplit summarizes token counters across all events matched by a query.
type TokenSplit struct {
	InputTokens     int64 `json:"input_tokens"`
	CacheReadTokens int64 `json:"cache_read_tokens"`
	OutputTokens    int64 `json:"output_tokens"`
	TotalTokens     int64 `json:"total_tokens"`
	Steps           int   `json:"steps"`
}

// ModelSeries holds per-bucket aggregated token values for a single model (or "other")
// aligned 1:1 with Result.Buckets. Nil entries indicate unobserved buckets for that model.
type ModelSeries struct {
	// Model is the model identifier, "(unknown)" for empty model names, or "other" for merged tail models.
	Model string `json:"model"`
	// TotalTokens is the cumulative total token count for the model across the query window.
	TotalTokens int64 `json:"total_tokens"`
	// Values holds per-bucket aggregated token metric values aligned 1:1 with Result.Buckets.
	Values []*float64 `json:"values"`
}

// renderedRow holds formatted column strings for a single bucket row in FormatTable.
type renderedRow struct {
	timeStr  string
	tokenStr string
	trendStr string
}

// mRow holds formatted column strings for a single model row in FormatTable and FormatChart.
type mRow struct {
	model, steps, in, cache, out, tot string
}

// modelSeriesAccum accumulates per-bucket token events for a single model.
type modelSeriesAccum struct {
	model       string
	totalTokens int64
	perBucket   [][]schema.TokenEvent
}
