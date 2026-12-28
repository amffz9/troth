// troth-editor is the part of Troth that an editor plugin carries with it,
// so that the plugin works where Troth is not installed: it colours SQL by
// itself, and relays to the Troth program for names once that runs. It is
// `troth editor` without the rest of the program: no window, no database
// drivers, nothing written anywhere. See internal/editor/README.md.
//
//	troth-editor [--demo]
package main

import (
	"os"

	"troth/internal/editor/link"
	"troth/internal/platform"
)

// version is Troth's, the same as in cmd/troth/main.go (RELEASING.md).
const version = "0.5.1"

// instance is the name the desktop program runs under (cmd/troth/main.go).
const instance = "troth"

func main() {
	os.Exit(link.RunEditor(os.Args[1:], instance, version, "", platform.DefaultFolders))
}
