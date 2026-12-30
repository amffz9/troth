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

// mayClose decides about a request to close the window, or, if ends is set, to
// end the program. When it returns false, the page has been told.
func (b *Bridge) mayClose(ends bool) bool {
	canAnswer := b.mayAsk()
	b.mu.Lock()
	confirmed := b.closeConfirmed
	b.closeNumber++
	number := b.closeNumber
	b.mu.Unlock()
	if confirmed || !canAnswer {
		return true
	}
	if !b.hasUnfinishedWork() {
		time.AfterFunc(savesWithin, func() {
			b.mu.Lock()
			isUnanswered := b.closeNumber == number
			b.mu.Unlock()
			if isUnanswered && !b.hasUnfinishedWork() {
				b.closeWindow() // also when the page is stuck
			}
		})
	}
	b.add(seqEvent{Closing: true, Ends: ends})
	return false
}

// mayAsk reports whether there is a page that can answer.
func (b *Bridge) mayAsk() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return !b.windowGone && (b.listening > 0 || time.Since(b.listened) < listensWithin)
}

// hasUnfinishedWork reports whether closing would undo or stop something.
func (b *Bridge) hasUnfinishedWork() bool {
	b.mu.Lock()
	isChanging := b.changesRunning > 0
	b.mu.Unlock()
	if isChanging {
		return true
	}
	for _, query := range b.core.Queries(context.Background()) {
		if query.Transaction.Open || (query.Run != nil && query.Run.State == api.RunRunning) {
			return true
		}
	}
	return false
}

// changeStarts counts a change of structure that starts (1) or has ended (-1).
func (b *Bridge) changeStarts(count int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.changesRunning += count
}

type closeWindowArgs struct {
	// Ends is set when the user wants the program to end with its window, instead
	// of going on without one (background.go).
	Ends bool `json:"ends"`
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

// windowOpened starts over for a new window, which closeNow closes.
func (b *Bridge) windowOpened(closeNow func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closeNow, b.closeConfirmed, b.windowGone, b.endsWithWindow = closeNow, false, false, false
	b.listened = time.Time{}
	b.closeNumber++
}

// holdWindow keeps the window open while the page asks the user something: it
// is there, so the time a silent page gets (savesWithin) does not apply.
func (b *Bridge) holdWindow() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closeNumber++
}

// windowClosed says that nobody is there to be asked until windowOpened.
func (b *Bridge) windowClosed() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closeNow, b.saveDialog, b.openDialog = nil, nil, nil
	b.windowGone = true
}

// staysRunning reports whether the user lets the program go on without its
// window: nobody asked to quit now, nor chose to quit with every window.
func (b *Bridge) staysRunning() bool {
	if !b.background().StaysRunning {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return !b.endsWithWindow
}

// endQueries closes every query tab of a window that is gone. The server
// rolls back what was not committed, as the user was told.
func (b *Bridge) endQueries(ctx context.Context) {
	for _, query := range b.core.Queries(ctx) {
		_ = b.core.CloseQuery(ctx, query.ID, true) // gone already is as good
	}
}

// onQuit sets what ends the program.
func (b *Bridge) onQuit(quit func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.quit = quit
}

func init() {
	methods["showTraySettings"] = takes(func(_ context.Context, b *Bridge, _ noArgs) (any, error) {
		b.mu.Lock()
		show := b.services.ShowTraySettings
		b.mu.Unlock()
		if show == nil {
			return nil, nil
		}
		return nil, show()
	})
	methods["holdWindow"] = takes(func(_ context.Context, b *Bridge, _ noArgs) (any, error) {
		b.holdWindow()
		return nil, nil
	})
	methods["quitProgram"] = takes(func(_ context.Context, b *Bridge, _ noArgs) (any, error) {
		b.mu.Lock()
		quit := b.quit
		b.mu.Unlock()
		if quit != nil {
			go quit() // it asks first, as closing the window does
		}
		return nil, nil
	})
}
