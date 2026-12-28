package shell

import (
	"fmt"
	"runtime"
	"runtime/debug"
)

// logPanic writes down a call that failed inside the program, so that the
// failure can be found and reported. The stack names functions and lines.
// The reason is written only when the Go runtime gave it, such as an index
// out of range: any other value could hold what a server or the user wrote,
// and of that only the type is said.
func (b *Bridge) logPanic(method string, recovered any) {
	b.mu.Lock()
	log := b.services.Log
	b.mu.Unlock()
	if log == nil {
		return
	}
	reason := fmt.Sprintf("a value of type %T", recovered)
	if fault, ok := recovered.(runtime.Error); ok {
		reason = fault.Error()
	}
	log.Error("A call from the window failed inside Troth.", "method", method, "reason", reason, "stack", string(debug.Stack()))
}
