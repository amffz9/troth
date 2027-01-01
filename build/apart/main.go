// Command apart runs a command where the windows it opens are not seen: on
// Windows, on a desktop of its own that is never shown. The tests that start
// the real window otherwise put it in front of whatever is being worked on.
//
//	go run ./build/apart go test ./cmd/troth ./internal/shell
//
// The command's output and exit code are passed on. The programs it starts
// are on that desktop too, and none of them outlives this one. On other
// systems the command runs as it is.
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: apart command [arguments]")
		os.Exit(2)
	}
	exitCode, err := run(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "apart:", err)
		os.Exit(2)
	}
	os.Exit(exitCode)
}
