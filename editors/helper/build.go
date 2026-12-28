//go:build ignore

// Builds troth-editor, the program the editor plugins carry, for every
// system they run on:
//
//	go run editors/helper/build.go <folder>
//
// It writes <folder>/<system>-<processor>/troth-editor (.exe on Windows),
// with Go's names: windows, darwin, linux; amd64, arm64. Run it from the
// repository's root. Both plugins' builds call it (editors/vscode/package.json,
// editors/jetbrains/build.gradle.kts).
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

var systems = []string{"windows", "darwin", "linux"}
var processors = []string{"amd64", "arm64"}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: go run editors/helper/build.go <folder>")
		os.Exit(2)
	}
	for _, system := range systems {
		for _, processor := range processors {
			if err := build(os.Args[1], system, processor); err != nil {
				fmt.Fprintln(os.Stderr, "troth-editor for", system, processor+":", err)
				os.Exit(1)
			}
		}
	}
}

func build(folder, system, processor string) error {
	name := "troth-editor"
	if system == "windows" {
		name += ".exe"
	}
	out, err := filepath.Abs(filepath.Join(folder, system+"-"+processor, name))
	if err != nil {
		return err
	}
	// -s -w leaves out the debugger's tables: the program is a third smaller.
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w", "-o", out, "./cmd/troth-editor")
	// No C: the program then builds for any system from any other.
	cmd.Env = append(os.Environ(), "GOOS="+system, "GOARCH="+processor, "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
