package shell

import (
	"context"
	"time"

	"troth/internal/api"
)

// Closing the window ends every query's session, and the server then rolls back
// what was not committed. The page also holds text that it has not saved yet. So
// the program refuses the close at first and sends the page a closing event. The
// page saves, asks the user if a transaction is open or a statement runs, and
// answers with a call of closeWindow.

// listensWithin is how long after its last wait for events the page still counts
// as there. It waits again at once, so a longer silence means it is stuck or
// gone, and then nobody could answer the question.
const listensWithin = 3 * time.Second

// savesWithin is how long the page gets to save when there is nothing to ask.
const savesWithin = 2 * time.Second

// mayClose decides about a request to close the window. When it returns false,
// the page has been told.
func (b *Bridge) mayClose() bool {
	b.mu.Lock()
	canAnswer := b.listening > 0 || time.Since(b.listened) < listensWithin
	confirmed := b.closeConfirmed
	b.mu.Unlock()
	if confirmed || !canAnswer {
		return true
	}
	if !b.hasUnfinishedQuery() {
		time.AfterFunc(savesWithin, func() {
			if !b.hasUnfinishedQuery() {
				b.closeWindow() // also when the page is stuck
			}
		})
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

// closeWindow closes the window without asking again.
func (b *Bridge) closeWindow() {
	b.mu.Lock()
	b.closeConfirmed = true
	closeNow := b.closeNow
	b.mu.Unlock()
	if closeNow != nil {
		go closeNow() // the page gets its answer first
	}
}
