//go:build !linux && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd

package cli

import (
	"errors"
	"os"
)

func prepareTerminalInput(*os.File) (func() error, error) {
	return nil, errors.New("terminal line editing is not supported on this platform")
}
