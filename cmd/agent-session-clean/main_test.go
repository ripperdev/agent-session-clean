package main

import (
	"os"
	"testing"
)

func TestMainRunsCLI(t *testing.T) {
	originalExit := exitProcess
	originalArgs := os.Args
	t.Cleanup(func() {
		exitProcess = originalExit
		os.Args = originalArgs
	})

	exitCode := -1
	exitProcess = func(code int) {
		exitCode = code
	}
	os.Args = []string{"agent-session-clean", "--version"}

	main()

	if exitCode != 0 {
		t.Fatalf("exit code = %d, want 0", exitCode)
	}
}
