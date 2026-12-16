//go:build devserver

package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"os"

	"troth/internal/shell"
)

// Development only: `go run -tags devserver ./cmd/troth --demo --serve 127.0.0.1:0`
// serves the window to a browser on the loopback address. Release builds do
// not contain this code.
type devOptions struct{ addr *string }

func devFlags(flags *flag.FlagSet) devOptions {
	return devOptions{addr: flags.String("serve", "", "development only: serve the window to a browser at this loopback address")}
}

func (d devOptions) enabled() bool { return *d.addr != "" }

func (d devOptions) run(ctx context.Context, bridge *shell.Bridge, dist fs.FS) error {
	return shell.ServeDev(ctx, *d.addr, bridge, dist, func(url string) {
		fmt.Fprintln(os.Stdout, "TROTH-DEV-URL", url)
	})
}
