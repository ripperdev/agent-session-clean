//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package main

import "os"

func subscribeResize(ch chan<- os.Signal, enabled bool) func() {
	return func() {}
}
