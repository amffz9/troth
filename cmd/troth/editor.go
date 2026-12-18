package main

// `troth editor` is the proxy an editor starts: it opens no window, writes
// nothing but LSP to standard output, and relays to the running program's
// editor link. The running program listens on that link while its window is
// open. See internal/editor/README.md.

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"

	"troth/internal/api"
	"troth/internal/editor/link"
	"troth/internal/editor/lsp"
	"troth/internal/fakecore"
	"troth/internal/platform"
)

// runEditor runs the proxy until the editor exits.
func runEditor(args []string) int {
	fs := flag.NewFlagSet("troth editor", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	demo := fs.Bool("demo", false, "use the editor link of `troth --demo`")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	// The folders are found, not prepared: the proxy creates nothing. A
	// missing folder means Troth has never run, and the proxy waits for it.
	folders, err := defaultFolders("Troth")
	if err != nil {
		fmt.Fprintln(os.Stderr, "troth editor: the settings folder could not be found:", err)
		return 1
	}
	name := instanceName
	if *demo {
		name += "-demo"
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return link.RunProxy(ctx, os.Stdin, os.Stdout, link.ProxyConfig{Dial: link.Dialer(name, folders.Config, version), Version: version})
}

// startEditorLink opens the editor link for the running program. Without it
// the program works as before; the reason is logged without any names. The
// returned server is the program's api.Editors.
func startEditorLink(core api.Core, configDir, name string, logger *slog.Logger) (api.Editors, func()) {
	catalogs, ok := core.(lsp.Catalogs)
	if !ok {
		return nil, func() {}
	}
	// The demo keeps its approvals apart from the real ones, whose connections
	// it does not have, and gets something to show in the Editors settings.
	dir := configDir
	fake, isDemo := core.(*fakecore.Fake)
	if isDemo {
		dir = filepath.Join(configDir, "demo")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			logger.Warn("The editor link is off: the demo's folder could not be made.")
			return nil, func() {}
		}
	}
	srv, err := lsp.NewServer(lsp.Config{Catalogs: catalogs, Dir: dir, Version: version, DrivePaths: platform.UsesDrivePaths(), Log: logger})
	if err != nil {
		logger.Warn("The editor link is off: the editor grants file could not be read.")
		return nil, func() {}
	}
	if isDemo {
		if demo, ok := fakecore.EditorDemoOf(fake); ok {
			if err := srv.SeedDemo(demo.Profile, demo.Billing, demo.Archive); err != nil {
				logger.Warn("The demo's editor requests could not be made.")
			}
		}
	}
	l, err := link.Listen(name, configDir, srv, version)
	if err != nil {
		logger.Warn("The editor link is off: it could not listen.")
		srv.Close()
		return nil, func() {}
	}
	return srv, func() {
		l.Close()
		srv.Close()
	}
}
