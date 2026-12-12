package query

import (
	"os"
	"strconv"
	"strings"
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
// Otherwise, it uses the detected terminal width minus a horizontal margin, capped at maxAutoContentWidth.
func resolveContentWidth(explicitWidth int) int {
	if explicitWidth > 0 {
		return clampInt(explicitWidth, minContentWidth, maxContentWidth)
	}
	w, _ := DetectTerminalSize()
	return clampInt(w-terminalHorizontalMargin, minContentWidth, maxAutoContentWidth)
}

// resolveGraphHeight determines the base plot height in rows.
// When explicitHeight > 0, it is clamped to [6, 28].
// Otherwise, it scales with terminal height.
func resolveGraphHeight(explicitHeight, _ int) int {
	if explicitHeight > 0 {
		return clampInt(explicitHeight, 6, 28)
	}
	_, h := DetectTerminalSize()
	return clampInt(h/3, minGraphHeight, maxGraphHeight)
}
