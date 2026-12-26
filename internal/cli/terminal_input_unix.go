//go:build linux || darwin || dragonfly || freebsd || netbsd || openbsd

package cli

import (
	"os"

	"golang.org/x/sys/unix"
)

var (
	ioctlGetTermios = unix.IoctlGetTermios
	ioctlSetTermios = unix.IoctlSetTermios
)

func prepareTerminalInput(file *os.File) (func() error, error) {
	fd := int(file.Fd())
	original, err := ioctlGetTermios(fd, terminalReadTermios)
	if err != nil {
		return nil, err
	}

	inputMode := *original
	inputMode.Lflag &^= unix.ICANON | unix.ECHO | unix.ECHONL
	inputMode.Cc[unix.VMIN] = 1
	inputMode.Cc[unix.VTIME] = 0
	if err := ioctlSetTermios(fd, terminalWriteTermios, &inputMode); err != nil {
		return nil, err
	}
	return func() error {
		return ioctlSetTermios(fd, terminalWriteTermios, original)
	}, nil
}
