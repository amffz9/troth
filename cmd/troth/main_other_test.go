//go:build !windows

package main

import "errors"

// TestX1AndD4Window skips itself on these systems before it needs a window.

func findWindow(int, string) (uintptr, error) {
	return 0, errors.New("finding windows is written for Windows only")
}
func minimise(uintptr)         {}
func isMinimised(uintptr) bool { return false }

func closeWindow(uintptr) {}

func childOf(int) (int, error) { return 0, errors.New("written for Windows only") }
