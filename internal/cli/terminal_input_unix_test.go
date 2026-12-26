//go:build linux || darwin || dragonfly || freebsd || netbsd || openbsd

package cli

import (
	"errors"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func TestPrepareTerminalInput(t *testing.T) {
	file, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	t.Run("get error", func(t *testing.T) {
		replaceCLIDependency(t, &ioctlGetTermios, func(int, uint) (*unix.Termios, error) {
			return nil, errors.New("get failed")
		})
		if _, err := prepareTerminalInput(file); err == nil {
			t.Fatal("get error was ignored")
		}
	})

	t.Run("set error", func(t *testing.T) {
		replaceCLIDependency(t, &ioctlGetTermios, func(int, uint) (*unix.Termios, error) {
			return &unix.Termios{}, nil
		})
		replaceCLIDependency(t, &ioctlSetTermios, func(int, uint, *unix.Termios) error {
			return errors.New("set failed")
		})
		if _, err := prepareTerminalInput(file); err == nil {
			t.Fatal("set error was ignored")
		}
	})

	t.Run("success and restore error", func(t *testing.T) {
		original := unix.Termios{}
		original.Lflag = unix.ICANON | unix.ECHO | unix.ECHONL | unix.ISIG
		var applied unix.Termios
		calls := 0
		replaceCLIDependency(t, &ioctlGetTermios, func(int, uint) (*unix.Termios, error) {
			value := original
			return &value, nil
		})
		replaceCLIDependency(t, &ioctlSetTermios, func(_ int, _ uint, value *unix.Termios) error {
			calls++
			if calls == 1 {
				applied = *value
				return nil
			}
			if value.Lflag != original.Lflag {
				t.Fatalf("restored Lflag = %x, want %x", value.Lflag, original.Lflag)
			}
			return errors.New("restore failed")
		})

		restore, err := prepareTerminalInput(file)
		if err != nil {
			t.Fatal(err)
		}
		if applied.Lflag&(unix.ICANON|unix.ECHO|unix.ECHONL) != 0 {
			t.Fatalf("input flags were not cleared: %x", applied.Lflag)
		}
		if applied.Lflag&unix.ISIG == 0 {
			t.Fatal("signal handling was disabled")
		}
		if applied.Cc[unix.VMIN] != 1 || applied.Cc[unix.VTIME] != 0 {
			t.Fatalf("VMIN/VTIME = %d/%d", applied.Cc[unix.VMIN], applied.Cc[unix.VTIME])
		}
		if err := restore(); err == nil {
			t.Fatal("restore error was ignored")
		}
	})
}
