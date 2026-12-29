package link

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// An editor plugin carries troth-editor, not Troth, and does not know where
// Troth is. Troth writes down where it runs from each time it starts, in its
// own settings folder; the proxy reads that to start it when the editor asks
// (troth/startProgram). Nothing of this comes from a project.

// programFile holds the path of the Troth program that ran last.
const programFile = "program-path"

// StartMethod is the request that starts the Troth program.
const StartMethod = "troth/startProgram"

// StartResult answers StartMethod. Reason says why Troth was not started,
// as a sentence for the user.
type StartResult struct {
	Started bool   `json:"started"`
	Reason  string `json:"reason,omitempty"`
	// NotInstalled is set when there is no Troth to start, so that a plugin
	// can offer to open the page to get it from.
	NotInstalled bool `json:"notInstalled,omitempty"`
}

// errNotInstalled is what the user is told when no Troth program is found.
var errNotInstalled = errors.New("Troth is not installed on this computer, or has never been started. Get it from https://github.com/amffz9/troth/releases and start it once.")

// RecordProgram writes down where this program runs from, for FindProgram.
// The desktop program calls it when it starts.
func RecordProgram(configDir string) error {
	own, err := os.Executable()
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(configDir, programFile), []byte(own), 0o600)
}

// FindProgram returns the Troth program to start: the caller itself if it
// is Troth (own, "" for the small troth-editor), else the one that ran last,
// else one in a place where Troth is installed.
func FindProgram(configDir, own string) (string, bool) {
	candidates := []string{own}
	if recorded, err := os.ReadFile(filepath.Join(configDir, programFile)); err == nil {
		candidates = append(candidates, strings.TrimSpace(string(recorded)))
	}
	candidates = append(candidates, installPlaces()...)
	for _, candidate := range candidates {
		if candidate == "" || !filepath.IsAbs(candidate) {
			continue
		}
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, true
		}
	}
	if onPath, err := exec.LookPath("troth"); err == nil {
		return onPath, true
	}
	return "", false
}

// installPlaces are where Troth is installed by default (README.md of
// internal/editor).
func installPlaces() []string {
	switch runtime.GOOS {
	case "windows":
		var places []string
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			places = append(places, filepath.Join(local, "Programs", "Troth", "troth.exe"))
		}
		if programs := os.Getenv("ProgramFiles"); programs != "" {
			places = append(places, filepath.Join(programs, "Troth", "troth.exe"))
		}
		return places
	case "darwin":
		return []string{"/Applications/Troth.app/Contents/MacOS/troth"}
	}
	return nil
}

// Starter returns what starts the Troth program for a proxy: it finds the
// program and runs it on its own, so that it stays when the editor goes.
func Starter(configDir, own string, demo bool) func() error {
	return func() error {
		program, ok := FindProgram(configDir, own)
		if !ok {
			return errNotInstalled
		}
		var args []string
		if demo {
			args = []string{"--demo"}
		}
		cmd := exec.Command(program, args...)
		if err := cmd.Start(); err != nil {
			return errors.New("Troth could not be started from " + program + ".")
		}
		return cmd.Process.Release()
	}
}
