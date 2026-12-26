//go:build unix

package filelock

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestAcquireReleaseAndIsHeld(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.lock")

	isHeld, err := IsHeld(path)
	if err != nil {
		t.Fatal(err)
	}
	if isHeld {
		t.Fatal("missing lock file reported as held")
	}

	held, err := Acquire(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	isHeld, err = IsHeld(path)
	if err != nil {
		t.Fatal(err)
	}
	if !isHeld {
		t.Fatal("IsHeld returned false for an exclusively locked file")
	}
	if _, err := Acquire(path, 0); !errors.Is(err, ErrBusy) {
		t.Fatalf("second Acquire error = %v, want ErrBusy", err)
	}
	if _, err := Acquire(path, time.Millisecond); !errors.Is(err, ErrBusy) {
		t.Fatalf("waiting Acquire error = %v, want ErrBusy", err)
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	if err := held.Release(); err != nil {
		t.Fatalf("second Release returned error: %v", err)
	}
	isHeld, err = IsHeld(path)
	if err != nil {
		t.Fatal(err)
	}
	if isHeld {
		t.Fatal("IsHeld returned true after Release")
	}
	if err := (*Lock)(nil).Release(); err != nil {
		t.Fatalf("nil Release returned error: %v", err)
	}
	if err := (&Lock{}).Release(); err != nil {
		t.Fatalf("empty Release returned error: %v", err)
	}
}

func TestAcquireWaitsForLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.lock")
	first, err := Acquire(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan error, 1)
	go func() {
		time.Sleep(65 * time.Millisecond)
		released <- first.Release()
	}()

	second, err := Acquire(path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-released; err != nil {
		t.Fatal(err)
	}
	if err := second.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestAcquireOpenError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing", "session.lock")
	if _, err := Acquire(missing, 0); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Acquire error = %v, want os.ErrNotExist", err)
	}
}

func TestAcquireAndIsHeldErrors(t *testing.T) {
	originalFlock := flock
	originalOpen := openFile
	t.Cleanup(func() {
		flock = originalFlock
		openFile = originalOpen
	})

	flock = func(int, int) error {
		return syscall.EBADF
	}
	path := filepath.Join(t.TempDir(), "session.lock")
	if _, err := Acquire(path, 0); !errors.Is(err, syscall.EBADF) {
		t.Fatalf("Acquire error = %v, want EBADF", err)
	}
	if _, err := IsHeld(path); !errors.Is(err, syscall.EBADF) {
		t.Fatalf("IsHeld error = %v, want EBADF", err)
	}

	flock = originalFlock
	openFile = func(string) (*os.File, error) {
		return nil, os.ErrPermission
	}
	if _, err := IsHeld(path); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("IsHeld open error = %v, want permission error", err)
	}
}

func TestReleaseReturnsUnlockError(t *testing.T) {
	originalFlock := flock
	t.Cleanup(func() {
		flock = originalFlock
	})

	lock, err := Acquire(filepath.Join(t.TempDir(), "session.lock"), 0)
	if err != nil {
		t.Fatal(err)
	}
	flock = func(int, int) error {
		return syscall.EIO
	}
	if err := lock.Release(); !errors.Is(err, syscall.EIO) {
		t.Fatalf("Release error = %v, want EIO", err)
	}
}
