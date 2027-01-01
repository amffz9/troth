//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
)

// run runs the command as it is: only Windows has desktops to run apart on.
func run(arguments []string) (exitCode int, err error) {
	command := exec.Command(arguments[0], arguments[1:]...)
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = command.Run()
	var ended *exec.ExitError
	if errors.As(err, &ended) {
		return ended.ExitCode(), nil
	}
	return 0, err
}
