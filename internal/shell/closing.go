package shell

import (
	"context"
	"time"

	"troth/internal/api"
)

// Closing the window ends every query's session, and the server then rolls back
// what was not committed. So while a transaction is open, or a statement runs,
// the window asks first: the program refuses the close and sends the window a
// closing event, and the answer comes back as a call of closeWindow.

// listensWithin is how long after its last wait for events the page still counts
// as there. It waits again at once, so a longer silence means it is stuck or
// gone, and then nobody could answer the question.
const listensWithin = 3 * time.Second

// mayClose decides about a request to close the window. When it returns false,
// the page has been told to ask.
func (b *Bridge) mayClose() bool {
	b.mu.Lock()
	canAnswer := b.listening > 0 || time.Since(b.listened) < listensWithin
	confirmed := b.closeConfirmed
	b.mu.Unlock()
	if confirmed || !canAnswer || !b.hasUnfinishedQuery() {
		return true
	}
	b.add(seqEvent{Closing: true})
	return false
}

func (b *Bridge) hasUnfinishedQuery() bool {
	for _, query := range b.core.Queries(context.Background()) {
		if query.Transaction.Open || (query.Run != nil && query.Run.State == api.RunRunning) {
			return true
		}
	}
	return false
}

// closeWindow closes the window without asking again: the user has answered.
func (b *Bridge) closeWindow() {
	b.mu.Lock()
	b.closeConfirmed = true
	closeNow := b.closeNow
	b.mu.Unlock()
	if closeNow != nil {
		go closeNow() // the page gets its answer first
	}
}
