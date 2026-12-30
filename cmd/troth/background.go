package main

import (
	"log/slog"
	"os"

	"troth/internal/config"
	"troth/internal/platform"
	"troth/internal/shell"
)

// signInEntry is shell.SignIn for this copy of the program.
type signInEntry interface {
	shell.SignIn
	// FollowProgram lets an entry that is there start this copy from now on.
	FollowProgram() error
}

// openBackground returns the choices about how Troth goes on without its
// window. The demo keeps none of them, and nothing starts it.
func openBackground(demo bool, name, configDir string, logger *slog.Logger) (shell.BackgroundSettings, signInEntry) {
	own, err := os.Executable()
	if demo || err != nil {
		background, _ := config.OpenBackground("")
		return background, noSignIn{}
	}
	background, err := config.OpenBackground(configDir)
	if err != nil {
		logger.Warn("Whether Troth goes on without its window could not be read; it does until that is chosen again.")
	}
	return background, platform.NewSignIn(name, own)
}

// noSignIn is the entry of a run that nothing is to start.
type noSignIn struct{}

func (noSignIn) Possible() bool       { return false }
func (noSignIn) On() bool             { return false }
func (noSignIn) Set(bool) error       { return nil }
func (noSignIn) FollowProgram() error { return nil }
