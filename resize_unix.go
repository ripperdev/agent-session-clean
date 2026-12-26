//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package main

import (
	"os"
	"os/signal"
	"syscall"
)

func subscribeResize(ch chan<- os.Signal, enabled bool) func() {
	if !enabled {
		return func() {}
	}
	signal.Notify(ch, syscall.SIGWINCH)
	return func() {
		signal.Stop(ch)
	}
}
