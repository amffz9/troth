package shell

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"

	"troth/internal/api"
	"troth/internal/platform"
)

// Desktop is the program's side of its window, which is a process of its own:
// it starts that process, answers it, and cleans up when it has ended,
// however it ended. There is one window at most.
type Desktop struct {
	bridge  *Bridge
	options DesktopOptions

	mu        sync.Mutex
	open      *openWindow // nil while there is none
	isWanted  bool        // it was asked for while the last one was ending
	quitAsked bool        // the user wants to end the program, not only the window
	isEnding  bool        // the program ends; no window opens any more
	wasOpened bool        // there has been a window
}

// DesktopOptions say how a Desktop reaches the rest of the program.
type DesktopOptions struct {
	// Start starts the window's process.
	Start func() (*WindowProcess, error)
	// Quit ends the program. It is called once no window is open.
	Quit func()
	// Tell shows the user a message without a window of Troth. It may wait for
	// the user.
	Tell   func(message string)
	Logger *slog.Logger // may be nil
}

// WindowProcess is a started process that shows the window (Window).
type WindowProcess struct {
	In   io.Writer    // its standard input
	Out  io.Reader    // its standard output
	Wait func() error // returns when it has ended
	Kill func()
}

type openWindow struct {
	process   *WindowProcess
	link      *link
	isClosing bool // it may close, and is about to
}

const (
	// closesWithin is how long a window that may close gets for it. Then its
	// process is ended: nothing is left in it to lose.
	closesWithin = 10 * time.Second
	// settlesWithin is how long calls of a window that is gone get to end after
	// they were cancelled, before its queries are closed all the same.
	settlesWithin = 5 * time.Second
)

// NewDesktop returns a Desktop without a window.
func NewDesktop(bridge *Bridge, options DesktopOptions) *Desktop {
	if options.Logger == nil {
		options.Logger = slog.New(slog.DiscardHandler)
	}
	d := &Desktop{bridge: bridge, options: options}
	bridge.windowClosed()
	return d
}

// Show brings the window forward, and opens one if there is none.
func (d *Desktop) Show() {
	platform.LetOthersComeForward() // the user asked this process, or one that passed it on
	d.mu.Lock()
	if d.isEnding {
		d.mu.Unlock()
		return
	}
	if open := d.open; open != nil {
		d.isWanted = open.isClosing || open.link.hasEnded() // closed opens the next one
		isWanted := d.isWanted
		d.mu.Unlock()
		if isWanted {
			return
		}
		if _, err := open.link.ask(context.Background(), askComeForward, nil); errors.Is(err, errLinkEnded) {
			d.Show() // it ended before it came forward
		}
		return
	}
	process, err := d.options.Start()
	if err != nil {
		d.mu.Unlock()
		d.options.Logger.Error("The window could not be started.")
		d.options.Tell("Troth's window could not be opened.\n\n" + err.Error())
		return
	}
	open := &openWindow{process: process}
	open.link = newLink(process.In, d.answersFor(open))
	d.open, d.quitAsked, d.wasOpened = open, false, true
	d.bridge.windowOpened(func() { d.close(open) })
	d.bridge.offerDialogs(open.link)
	d.mu.Unlock()

	go open.link.listen(process.Out)
	go func() {
		// The end of the process counts, not the end of its output: processes
		// that the web view started can hold that open for a while.
		_ = process.Wait() // whether it was to end is known from what it asked before
		open.link.end()
		d.closed(open)
	}()
}

// ComeForward brings the window forward if there is one.
func (d *Desktop) ComeForward() {
	d.mu.Lock()
	open := d.open
	d.mu.Unlock()
	if open != nil {
		_, _ = open.link.ask(context.Background(), askComeForward, nil)
	}
}

// WasOpened reports whether there has been a window since the program started.
func (d *Desktop) WasOpened() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.wasOpened
}

// answersFor are the answers to what a window asks.
func (d *Desktop) answersFor(open *openWindow) map[string]answerer {
	return map[string]answerer{
		askInvoke: func(ctx context.Context, value json.RawMessage) (any, error) {
			var question invokeQuestion
			if err := json.Unmarshal(value, &question); err != nil {
				return nil, err
			}
			return d.bridge.Invoke(ctx, question.Method, question.Args), nil
		},
		askEvents: func(ctx context.Context, value json.RawMessage) (any, error) {
			var since uint64
			if err := json.Unmarshal(value, &since); err != nil {
				return nil, err
			}
			return d.bridge.Events(ctx, since, eventsWait), nil
		},
		askMayClose: func(context.Context, json.RawMessage) (any, error) { return d.mayClose(open), nil },
		askQuit: func(context.Context, json.RawMessage) (any, error) {
			go d.options.Quit() // it asks MayQuit
			return nil, nil
		},
	}
}

// mayClose decides about a window that is to close. A permission stands: the
// window asks also when the program has just told it to close.
func (d *Desktop) mayClose(open *openWindow) bool {
	d.mu.Lock()
	isClosing := open.isClosing
	d.mu.Unlock()
	if isClosing {
		return true
	}
	may := d.bridge.mayClose(false)
	d.mu.Lock()
	defer d.mu.Unlock()
	if may {
		d.leaves(open)
	} else {
		d.quitAsked = false // this asks for the window alone, whatever was asked before
	}
	return may
}

// leaves notes that a window may close and sees to it that it does. d.mu is held.
func (d *Desktop) leaves(open *openWindow) {
	if !open.isClosing {
		open.isClosing = true
		time.AfterFunc(closesWithin, open.process.Kill) // does nothing once it has ended
	}
}

// close closes a window that the page has agreed to close.
func (d *Desktop) close(open *openWindow) {
	d.mu.Lock()
	d.leaves(open)
	d.mu.Unlock()
	_, _ = open.link.ask(context.Background(), askClose, nil)
}

// MayQuit reports whether the program can end now. With a window open it
// cannot yet: the page is asked first, and once the window has gone the
// program ends by DesktopOptions.Quit.
func (d *Desktop) MayQuit() bool {
	d.mu.Lock()
	open := d.open
	d.quitAsked = open != nil
	d.isEnding = open == nil
	d.mu.Unlock()
	if open == nil {
		return true
	}
	mayClose := d.bridge.mayClose(true)

	d.mu.Lock()
	hasChanged := d.open != open
	if !hasChanged && (mayClose || open.link.hasEnded()) { // one that crashed answers nothing
		d.leaves(open)
		go d.close(open)
	}
	d.mu.Unlock()
	if hasChanged { // it ended while the page was asked
		return d.MayQuit()
	}
	return false
}

// closed cleans up after a window whose process has ended, by itself or not,
// and decides what follows: the program goes on without one, or ends.
func (d *Desktop) closed(open *openWindow) {
	waitAtMost(settlesWithin, open.link.atWork.Wait)
	d.bridge.windowClosed()
	// Nobody can answer a question or look at a result any more, and an open
	// transaction holds locks on the server.
	d.bridge.endQueries(context.Background())

	d.mu.Lock()
	d.open = nil
	d.isEnding = open.isClosing && (d.quitAsked || !d.bridge.staysRunning())
	isEnding, isWanted, wasClosing := d.isEnding, d.isWanted, open.isClosing
	d.isWanted = false
	d.mu.Unlock()
	switch {
	case isEnding:
		d.options.Quit()
	case !wasClosing:
		d.options.Logger.Error("The window ended by itself.")
		if isWanted {
			d.Show()
		}
		d.options.Tell(windowEnded)
	case isWanted:
		d.Show()
	}
}

const windowEnded = "Troth's window has ended unexpectedly.\n\n" +
	"Its queries were stopped, and what was not committed was rolled back. Their texts are kept as last saved. " +
	"Connections, editors and assistants go on.\n\nTroth's icon, or starting Troth, opens the window again."

// waitAtMost waits for something that is about to end, up to a limit.
func waitAtMost(limit time.Duration, wait func()) {
	done := make(chan struct{})
	go func() { wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(limit):
	}
}

// offerDialogs gives the bridge the system's dialogs, which the window's
// process shows.
func (b *Bridge) offerDialogs(window *link) {
	askPath := func(what string, value any) (path string, err error) {
		raw, err := window.ask(context.Background(), what, value)
		if err != nil {
			return "", err
		}
		return path, json.Unmarshal(raw, &path)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.saveDialog = func(name string, format api.ExportFormat) (string, error) {
		return askPath(askSaveDialog, saveQuestion{Name: name, Format: format})
	}
	b.openDialog = func(folder string) (string, error) { return askPath(askOpenDialog, folder) }
}
