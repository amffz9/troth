package mssql

import (
	"testing"
	"time"
)

// The hooks in this file exist only for this package's tests. They are
// unexported, so no other package can set them, and they are honoured only
// inside a test binary (testing.Testing), so no build of the program can
// switch them on.

// activeHook returns the pause hook, which inserts a statement between the
// sections of a batch. Tests use it to make the batch wait on the server for
// an application lock that the test holds.
func (c *conn) activeHook() func(hookPoint) string {
	if c.hook == nil || !testing.Testing() {
		return nil
	}
	return c.hook
}

// testHooks are points in the connection's work where a test can act, so
// that an ordering can be forced instead of waited for.
type testHooks struct {
	dialed        func()                                    // a login's TCP connection is open but not yet recorded
	loginWatchRan func()                                    // a login's context ended and its watcher has finished
	checkout      func(database string, deadline time.Time) // a call asks a pool for a session
}

// call runs one of the hooks if a test set it.
func (testHooks) call(hook func()) {
	if hook != nil && testing.Testing() {
		hook()
	}
}
