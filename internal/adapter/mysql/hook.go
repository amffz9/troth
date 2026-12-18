package mysql

import "testing"

// The hooks in this file exist only for this package's tests. They are
// unexported, so no other package can set them, and they are honoured only
// inside a test binary (testing.Testing), so no build of the program can
// switch them on.

// testHooks are points in the connection's work where a test can act, so
// that an ordering can be forced instead of waited for.
type testHooks struct {
	dialed        func() // a login's TCP connection is open but not yet recorded
	loginWatchRan func() // a login's context ended and its watcher has finished
	// pause returns a statement put after the first section of a read's
	// first pass, such as DO GET_LOCK(...) on a lock the test holds, so that
	// the test can change the database in the middle of a read.
	pause func() string
}

// call runs one of the hooks if a test set it.
func (testHooks) call(hook func()) {
	if hook != nil && testing.Testing() {
		hook()
	}
}

// pauseStatement is the pause hook's statement, or "".
func (h testHooks) pauseStatement() string {
	if h.pause == nil || !testing.Testing() {
		return ""
	}
	return h.pause()
}
