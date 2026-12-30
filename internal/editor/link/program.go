package link

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"troth/internal/platform"
)

// RunEditor is the program an editor starts, from its arguments on: `troth
// editor`, and the small troth-editor that an editor plugin carries with it.
// It runs the proxy until the editor exits and returns the exit code.
//
// instance is the name the desktop program runs under; folders finds its
// settings folder. The folders are found, not prepared: the proxy creates
// nothing. A missing folder means Troth has never run, and the proxy waits
// for it.
//
// program is the Troth program to start when the editor asks, if the caller
// is it; "" lets the proxy find one (FindProgram).
func RunEditor(args []string, instance, version, program string, folders func(app string) (platform.Folders, error)) int {
	fs := flag.NewFlagSet("troth editor", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	demo := fs.Bool("demo", false, "use the editor link of `troth --demo`")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	found, err := folders("Troth")
	if err != nil {
		fmt.Fprintln(os.Stderr, "troth editor: the settings folder could not be found:", err)
		return 1
	}
	if *demo {
		instance += "-demo"
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return RunProxy(ctx, os.Stdin, os.Stdout, ProxyConfig{Dial: Dialer(instance, found.Config, version), Version: version,
		Start:         Starter(found.Config, program, *demo),
		StartsUnasked: func() bool { return !*demo && mayStart(found.Config) }})
}
