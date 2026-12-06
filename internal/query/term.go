package query

import (
	"os"
	"strconv"
	"strings"
)

const (
	defaultTerminalWidth     = 100
	defaultTerminalHeight    = 30
	terminalHorizontalMargin = 4
	minContentWidth          = 50
	maxContentWidth          = 140
	minGraphHeight           = 18
	maxGraphHeight           = 28
)

// DetectTerminalSize returns the best-effort terminal dimensions (width, height)
// in character cells. It queries OS terminal size via ioctl (stdout, stderr, /dev/tty),
// honors positive COLUMNS and LINES environment overrides, and falls back to
// sensible defaults when running without a TTY.
func DetectTerminalSize() (width, height int) {
	width, height = queryTerminalSize()

	if cols, ok := parsePositiveEnvInt("COLUMNS"); ok {
		width = cols
	}
	if lines, ok := parsePositiveEnvInt("LINES"); ok {
		height = lines
	}

	if width <= 0 {
		width = defaultTerminalWidth
	}
	if height <= 0 {
		height = defaultTerminalHeight
	}
	return width, height
}

func parsePositiveEnvInt(key string) (int, bool) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return 0, false
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return 0, false
	}
	return v, true
}

func clampInt(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

// resolveContentWidth determines the target column width for rendered charts and tables.
// When explicitWidth > 0, it is clamped directly to [minContentWidth, maxContentWidth].
// Otherwise, it uses the detected terminal width minus a horizontal margin.
func resolveContentWidth(explicitWidth int) int {
	if explicitWidth > 0 {
		return clampInt(explicitWidth, minContentWidth, maxContentWidth)
	}
	w, _ := DetectTerminalSize()
	return clampInt(w-terminalHorizontalMargin, minContentWidth, maxContentWidth)
}

// resolveGraphHeight determines the base plot height in rows.
// When explicitHeight > 0, it is clamped to [12, 36].
// Otherwise, it scales with terminal height and series count so stacked lines have room.
func resolveGraphHeight(explicitHeight, numSeries int) int {
	if explicitHeight > 0 {
		return clampInt(explicitHeight, 12, 36)
	}
	_, h := DetectTerminalSize()
	base := clampInt(h/2, minGraphHeight, maxGraphHeight)
	minForSeries := 16 + 2*numSeries
	if minForSeries > maxGraphHeight {
		minForSeries = maxGraphHeight
	}
	if base < minForSeries {
		base = minForSeries
	}
	return base
}
