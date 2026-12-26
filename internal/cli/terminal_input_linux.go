//go:build linux

package cli

import "golang.org/x/sys/unix"

const (
	terminalReadTermios  = unix.TCGETS
	terminalWriteTermios = unix.TCSETS
)
