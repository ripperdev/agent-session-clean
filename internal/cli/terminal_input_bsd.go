//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package cli

import "golang.org/x/sys/unix"

const (
	terminalReadTermios  = unix.TIOCGETA
	terminalWriteTermios = unix.TIOCSETA
)
