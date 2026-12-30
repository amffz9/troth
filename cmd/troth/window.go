package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"

	"troth/frontend"
	"troth/internal/shell"
)

// `troth window` is the window's process. Troth starts it by itself and talks
// to it over its standard input and output (internal/shell, link.go); nobody
// else has a use for it.
const windowCommand = "window"

// webViewArgument is given to the web view. Only the build of a test sets it, to
// use the page of the real window; a release has none.
var webViewArgument string

// runWindow shows the window until it closes.
func runWindow(args []string) int {
	flags := flag.NewFlagSet("troth "+windowCommand, flag.ContinueOnError)
	title := flags.String("title", "", "the window's title; Troth gives it when it opens its window")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *title == "" {
		fmt.Fprintln(os.Stderr, "troth: Troth opens its window by itself; start it without arguments")
		return 2
	}
	// Standard output belongs to the link. Whatever else is printed in this
	// process would break it, so that goes to standard error.
	toProgram := os.Stdout
	os.Stdout = os.Stderr

	folders, err := defaultFolders("Troth")
	if err != nil {
		return 1
	}
	logger, closeLog := openLog(folders.Logs)
	defer closeLog()
	window := shell.NewWindow(shell.WindowOptions{Title: *title, Dist: frontend.Dist(), Logger: logger, In: os.Stdin, Out: toProgram, WebViewArgument: webViewArgument})
	if err := window.Run(); err != nil {
		logger.Error("window stopped with an error")
		return 1
	}
	return 0
}

// windowStarter returns what starts the window's process.
func windowStarter(title string) func() (*shell.WindowProcess, error) {
	program, ownErr := os.Executable()
	var started fs.FileInfo // the file this process was started from
	if ownErr == nil {
		started, ownErr = os.Stat(program)
	}
	return func() (*shell.WindowProcess, error) {
		if ownErr != nil {
			return nil, ownErr
		}
		// Another version's window would not understand this program.
		if now, err := os.Stat(program); err != nil || !os.SameFile(started, now) || !started.ModTime().Equal(now.ModTime()) {
			return nil, errReplaced
		}
		cmd := exec.Command(program, windowCommand, "--title", title)
		cmd.Stderr = os.Stderr
		in, err := cmd.StdinPipe()
		if err != nil {
			return nil, err
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			return nil, err
		}
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		return &shell.WindowProcess{In: in, Out: out, Wait: cmd.Wait, Kill: func() { _ = cmd.Process.Kill() }}, nil
	}
}

var errReplaced = errors.New("The file of the Troth that is running was moved or replaced. Quit Troth from its icon, then start it again.")
