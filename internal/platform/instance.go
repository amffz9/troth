package platform

import (
	"errors"
	"regexp"
	"strings"
	"sync"
)

// Instance is held by the first copy of the program for the current user.
// A later copy finds it, tells it what is wanted (TellFirst), and exits.
type Instance struct {
	mu      sync.Mutex
	closed  bool
	closeFn func() error
	onWish  func(Wish)
}

// Wish is what a later copy wants of the first. An older Troth ignores one that
// it does not know.
type Wish string

const (
	// WishWindow asks for the window, in front of others.
	WishWindow Wish = "activate"
	// WishStay asks a copy that an editor started, and that would end with the
	// editor, to stay.
	WishStay Wish = "stay"

	quitPrefix = "quit "
)

// WishQuit asks the copy that calls itself id to end, for a newer one that the
// user started. Any other copy that holds the slot by now is not meant. It may
// have to ask the user first.
func WishQuit(id string) Wish { return Wish(quitPrefix + id) }

// A wish is sent as one line.
func (w Wish) line() string { return string(w) + "\n" }

// longestWish is more than any wish takes, with its line end.
const longestWish = 64

var instanceName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,40}$`)

var errInstanceName = errors.New("invalid instance name")

// AcquireInstance claims the single-instance slot called name for the current
// user. dir is a private folder used on systems that need a lock file; it is
// ignored on Windows. onWish is called with what later copies want. When
// another copy already holds the slot, AcquireInstance returns
// (nil, false, nil), and that copy hears nothing of it.
func AcquireInstance(name, dir string, onWish func(Wish)) (*Instance, bool, error) {
	if !instanceName.MatchString(name) {
		return nil, false, errInstanceName
	}
	if onWish == nil {
		onWish = func(Wish) {}
	}
	instance := &Instance{onWish: onWish}
	first, err := acquire(instance, name, dir)
	if err != nil || !first {
		return nil, first, err
	}
	return instance, true, nil
}

// TellFirst tells the copy that holds the slot what is wanted. It also makes
// sure that this copy is one of this user's.
func TellFirst(name, dir string, wish Wish) error {
	if !instanceName.MatchString(name) {
		return errInstanceName
	}
	return tellFirst(name, dir, wish.line())
}

// hear passes a line that a later copy sent on, if it is a wish. It does so in
// the background: a window that is busy or closing must not hold up the next
// copy or the exit.
func (in *Instance) hear(line string) {
	wish := Wish(strings.TrimSuffix(line, "\n"))
	if wish != WishWindow && wish != WishStay && !strings.HasPrefix(string(wish), quitPrefix) {
		return
	}
	in.mu.Lock()
	closed := in.closed
	in.mu.Unlock()
	if !closed {
		go in.onWish(wish)
	}
}

// Close releases the slot. The lock is not held while closeFn waits for the
// listener, which may be in hear and need the lock itself.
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
