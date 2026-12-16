//go:build !windows

package main

import (
	"fmt"
	"os"
)

// showStartErrorWindow writes the message to standard error. On macOS and
// Linux Troth is started from a terminal in this version, so that is where
// the user is looking; a message window there is not built yet.
func showStartErrorWindow(message string) {
	fmt.Fprintln(os.Stderr, "troth:", message)
}
