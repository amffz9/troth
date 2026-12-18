package sqlite

import "testing"

// The hook in this file exists only for this package's tests. It is
// unexported, so no other package can set it, and it is honoured only inside
// a test binary (testing.Testing), so no build of the program can switch it
// on.

// hookPoint is a place in a catalog read where a test can act, such as
// changing the file from another connection while the read's transaction is
// open.
type hookPoint int

const (
	hookStarted     hookPoint = iota // the transaction has read schema_version
	hookObjectRead                   // the names read has read one table's or view's facts
	hookContentRead                  // the content is read; schema_version follows
)

// activeHook returns the test's hook, or nil.
func (c *conn) activeHook() func(hookPoint) {
	if c.hook == nil || !testing.Testing() {
		return nil
	}
	return c.hook
}
