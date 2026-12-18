//go:build devserver

package main

import (
	"fmt"
	"os"

	"troth/internal/editor/lsp"
	"troth/internal/fakecore"
)

// demoEditors serves the Editors settings of the window from the made-up
// core: grants in memory only, so the demo writes nothing, and the requests
// and grant of lsp.SeedDemo to look at. No editor can connect: there is no
// link.
func demoEditors(fake *fakecore.Fake) (*lsp.Server, func()) {
	srv, err := lsp.NewServer(lsp.Config{Catalogs: fake, Version: "dev", DrivePaths: true})
	if err != nil {
		fmt.Fprintln(os.Stderr, "the demo's editor link:", err)
		return nil, func() {}
	}
	if demo, ok := fakecore.EditorDemoOf(fake); ok {
		if err := srv.SeedDemo(demo.Profile, demo.Billing, demo.Archive); err != nil {
			fmt.Fprintln(os.Stderr, "the demo's editor link:", err)
		}
	}
	return srv, srv.Close
}
