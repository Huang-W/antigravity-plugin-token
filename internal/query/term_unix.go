//go:build linux || darwin

package query

import (
	"os"
	"syscall"
	"unsafe"
)

type winsize struct {
	Row    uint16
	Col    uint16
	Xpixel uint16
	Ypixel uint16
}

func ioctlWinsize(fd uintptr) (width, height int, ok bool) {
	var ws winsize
	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		fd,
		uintptr(tiocgwinsz),
		uintptr(unsafe.Pointer(&ws)),
	)
	if errno != 0 || ws.Col == 0 {
		return 0, 0, false
	}
	return int(ws.Col), int(ws.Row), true
}

func queryTerminalSize() (width, height int) {
	for _, f := range []*os.File{os.Stdout, os.Stderr} {
		if f == nil {
			continue
		}
		if w, h, ok := ioctlWinsize(f.Fd()); ok {
			return w, h
		}
	}
	tty, err := os.Open("/dev/tty")
	if err != nil {
		return 0, 0
	}
	defer func() { _ = tty.Close() }()
	if w, h, ok := ioctlWinsize(tty.Fd()); ok {
		return w, h
	}
	return 0, 0
}
