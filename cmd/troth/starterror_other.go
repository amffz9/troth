//go:build !windows

package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

// askYesNo asks in the terminal that Troth was started from. Without one the
// answer is no.
func askYesNo(question string) bool {
	fmt.Fprintf(os.Stderr, "%s [y/N] ", question)
	answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes"
}

// showMessage writes the message to standard error. On macOS and
// Linux Troth is started from a terminal in this version, so that is where
// the user is looking; a message window there is not built yet.
func showMessage(_, message string) {
	fmt.Fprintln(os.Stderr, "troth:", message)
}
