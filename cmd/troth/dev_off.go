//go:build !devserver

package main

import (
	"context"
	"flag"
	"io/fs"

	"troth/internal/shell"
)

// Without the devserver build tag the program has no way to serve the window
// over the network: it never opens a listening socket.
type devOptions struct{}

func devFlags(*flag.FlagSet) devOptions                            { return devOptions{} }
func (devOptions) enabled() bool                                   { return false }
func (devOptions) run(context.Context, *shell.Bridge, fs.FS) error { return nil }
