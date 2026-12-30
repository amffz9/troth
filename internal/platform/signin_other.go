//go:build !windows

package platform

import "errors"

type signInKeys struct{}

var defaultSignInKeys signInKeys

// Possible reports whether this system has such an entry.
func (SignIn) Possible() bool { return false }

// On reports whether the program starts when the user signs in.
func (SignIn) On() bool { return false }

// Set makes the entry or takes it away.
func (SignIn) Set(bool) error {
	return errors.New("Troth cannot start by itself at sign-in on this system yet")
}

// FollowProgram lets an entry that is there start this program from now on.
func (SignIn) FollowProgram() error { return nil }
