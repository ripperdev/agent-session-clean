package main

import (
	"os"

	"agent-session-clean/internal/cli"
)

var version = "0.2.0"

var exitProcess = os.Exit

func main() {
	exitProcess(cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, version))
}
