package platform

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows/registry"
)

// signInKeys are the places in the user's part of the registry; the tests use
// others.
type signInKeys struct {
	// run holds a command for each program to start.
	run string
	// approved holds what the user has turned off in Windows' own list of
	// startup apps (Task Manager, Settings). The command stays in run then.
	approved string
}

var defaultSignInKeys = signInKeys{
	run:      `Software\Microsoft\Windows\CurrentVersion\Run`,
	approved: `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`,
}

// Possible reports whether this system has such an entry.
func (SignIn) Possible() bool { return true }

// On reports whether the program starts when the user signs in.
func (s SignIn) On() bool {
	command, err := s.command()
	return err == nil && command != "" && !s.turnedOffInWindows()
}

// Set makes the entry or takes it away. Making it also takes back that the
// user turned it off in Windows: this is the later choice.
func (s SignIn) Set(on bool) error {
	if err := deleteValue(s.keys.approved, s.name); err != nil {
		return fmt.Errorf("Windows did not let Troth change what starts at sign-in: %w", err)
	}
	var err error
	if on {
		err = s.write()
	} else {
		err = deleteValue(s.keys.run, s.name)
	}
	if err != nil {
		return fmt.Errorf("Windows did not let Troth change what starts at sign-in: %w", err)
	}
	return nil
}

// FollowProgram lets an entry that is there start this program from now on:
// Troth is a single file that the user can move, or replace by a newer one in
// another folder. Whether Windows' own list has it turned off stays as it is.
func (s SignIn) FollowProgram() error {
	command, err := s.command()
	if err != nil || command == "" || command == s.wanted() {
		return err
	}
	return s.write()
}

func (s SignIn) wanted() string { return `"` + s.program + `" ` + BackgroundFlag }

// command returns what the entry starts, or "" when there is none.
func (s SignIn) command() (string, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, s.keys.run, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer key.Close()
	command, _, err := key.GetStringValue(s.name)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	return command, err
}

func (s SignIn) write() error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, s.keys.run, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetStringValue(s.name, s.wanted())
}

// turnedOffInWindows reads the mark of Windows' own list: its first byte is
// odd for an entry that is turned off. Without a mark the entry counts.
func (s SignIn) turnedOffInWindows() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, s.keys.approved, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	mark, _, err := key.GetBinaryValue(s.name)
	return err == nil && len(mark) > 0 && mark[0]&1 == 1
}

// deleteValue takes a value away; one that is not there is as good.
func deleteValue(path, name string) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err == nil {
		defer key.Close()
		err = key.DeleteValue(name)
	}
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}
