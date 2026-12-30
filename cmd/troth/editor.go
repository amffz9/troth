package main

// `troth editor` is the proxy an editor starts: it opens no window, writes
// nothing but LSP to standard output, and relays to the running program's
// editor link. The running program listens on that link as long as it runs,
// with or without its window. See internal/editor/README.md.

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"

	"troth/internal/api"
	"troth/internal/editor/link"
	"troth/internal/editor/lsp"
	"troth/internal/fakecore"
	"troth/internal/platform"
)

// runEditor runs the proxy until the editor exits.
func runEditor(args []string) int {
	own, _ := os.Executable() // "" lets the proxy look for the program
	return link.RunEditor(args, instanceName, version, own, defaultFolders)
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

// tellEditorsWhetherToStart keeps the note by which an editor starts Troth by
// itself: it is there while a connection connects by itself. The returned
// function stops keeping it, and leaves it for the time Troth is not running.
func tellEditorsWhetherToStart(core api.Core, configDir string, logger *slog.Logger) (stop func()) {
	connectsAtStart := func() bool {
		return slices.ContainsFunc(core.Connections(context.Background()), func(c api.ConnectionView) bool { return c.Profile.ConnectAtStart })
	}
	told := connectsAtStart()
	tell := func() {
		if err := link.LetEditorsStart(configDir, told); err != nil {
			logger.Warn("Whether editors may start Troth could not be written down.")
		}
	}
	tell()
	changed := make(chan struct{}, 1)
	done := make(chan struct{})
	cancel := core.Subscribe(func(event api.Event) {
		if event.Database != "" || event.Query != "" {
			return // of a connection's settings alone
		}
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-changed:
				if now := connectsAtStart(); now != told {
					told = now
					tell()
				}
			}
		}
	}()
	return func() {
		cancel()
		close(done)
	}
}
