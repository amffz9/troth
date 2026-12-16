package platform

import (
	"errors"
	"regexp"
	"sync"
)

// Instance is held by the first copy of the program for the current user.
// A later copy finds it, asks it to bring its window forward, and exits.
type Instance struct {
	mu       sync.Mutex
	closed   bool
	closeFn  func() error
	activate func()
}

// activateMessage is the only message a second copy sends.
const activateMessage = "activate\n"

var instanceName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,40}$`)

// AcquireInstance claims the single-instance slot called name for the current
// user. dir is a private folder used on systems that need a lock file; it is
// ignored on Windows. When another copy already holds the slot, it is asked to
// call its onActivate, and AcquireInstance returns (nil, false, nil).
func AcquireInstance(name, dir string, onActivate func()) (*Instance, bool, error) {
	if !instanceName.MatchString(name) {
		return nil, false, errors.New("invalid instance name")
	}
	if onActivate == nil {
		onActivate = func() {}
	}
	instance := &Instance{activate: onActivate}
	first, err := acquire(instance, name, dir)
	if err != nil || !first {
		return nil, first, err
	}
	return instance, true, nil
}

// fire asks the window to come forward. It does so in the background: a
// window that is busy or closing must not hold up the next copy or the exit.
func (in *Instance) fire() {
	in.mu.Lock()
	closed := in.closed
	in.mu.Unlock()
	if !closed {
		go in.activate()
	}
}

// Close releases the slot. The lock is not held while closeFn waits for the
// listener, which may be in fire and need the lock itself.
func (in *Instance) Close() error {
	in.mu.Lock()
	alreadyClosed := in.closed
	in.closed = true
	in.mu.Unlock()
	if alreadyClosed || in.closeFn == nil {
		return nil
	}
	return in.closeFn()
}
