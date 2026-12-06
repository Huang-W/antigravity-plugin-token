//go:build !linux && !darwin

package query

func queryTerminalSize() (int, int) {
	return 0, 0
}
