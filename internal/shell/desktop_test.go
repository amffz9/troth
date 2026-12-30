package shell

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"testing"
	"time"
)

// fakeWindow is the window's process, played by the test.
type fakeWindow struct {
	link   *link
	exit   func() // ends the process, as a crash does
	asked  chan string
	killed chan struct{}
}

// desk is a Desktop whose windows the test plays.
type desk struct {
	*Desktop
	core    *busyCore
	windows chan *fakeWindow
	quits   chan struct{}
	told    chan string
}

func newDesk(t *testing.T, choice BackgroundSettings) *desk {
	t.Helper()
	d := &desk{core: &busyCore{query: finished}, windows: make(chan *fakeWindow, 4), quits: make(chan struct{}, 4), told: make(chan string, 4)}
	bridge := NewBridge(d.core, Info{})
	bridge.Attach(Services{Background: choice})
	d.Desktop = NewDesktop(bridge, DesktopOptions{
		Start: func() (*WindowProcess, error) {
			window, process := playWindow()
			d.windows <- window
			return process, nil
		},
		Quit: func() { d.quits <- struct{}{} },
		Tell: func(message string) { d.told <- message },
	})
	return d
}

func playWindow() (*fakeWindow, *WindowProcess) {
	toWindow, fromProgram := io.Pipe()
	toProgram, fromWindow := io.Pipe()
	ended := make(chan struct{})
	window := &fakeWindow{asked: make(chan string, 8), killed: make(chan struct{})}
	window.exit = func() { fromWindow.Close(); toWindow.Close(); close(ended) }
	note := func(what string) answerer {
		return func(context.Context, json.RawMessage) (any, error) { window.asked <- what; return nil, nil }
	}
	window.link = newLink(fromWindow, map[string]answerer{askComeForward: note(askComeForward), askClose: note(askClose)})
	go window.link.listen(toWindow)
	return window, &WindowProcess{In: fromProgram, Out: toProgram, Wait: func() error { <-ended; return errors.New("exit 1") }, Kill: func() {}}
}

// mayClose asks as the window does when it is to close.
func (w *fakeWindow) mayClose(t *testing.T) bool {
	t.Helper()
	raw, err := w.link.ask(context.Background(), askMayClose, nil)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw) == "true"
}

func received[T any](t *testing.T, from chan T, what string) T {
	t.Helper()
	select {
	case value := <-from:
		return value
	case <-time.After(3 * time.Second):
		t.Fatalf("never: %s", what)
		panic("unreachable")
	}
}

func (d *desk) waitUntilClosed(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		d.mu.Lock()
		isClosed := d.Desktop.open == nil
		d.mu.Unlock()
		if isClosed {
			return
		}
	}
	t.Fatal("the window stays open")
}

func expectNone[T any](t *testing.T, from chan T, what string) {
	t.Helper()
	select {
	case value := <-from:
		t.Fatalf("%s: %v", what, value)
	case <-time.After(100 * time.Millisecond):
	}
}

// There is one window: asking for it again brings it forward.
func TestDesktopOpensOneWindow(t *testing.T) {
	d := newDesk(t, &chosen{})
	d.Show()
	window := received(t, d.windows, "a window")
	d.Show()
	if asked := received(t, window.asked, "the second request"); asked != askComeForward {
		t.Fatal(asked)
	}
	expectNone(t, d.windows, "a second window")
}

// A window that crashes takes its queries with it and nothing else: calls it
// was waiting for are cancelled, the user is told, and another can open.
func TestDesktopSurvivesACrash(t *testing.T) {
	for _, choice := range []*chosen{{}, {stays: new(bool)}} { // also if closing the window quits Troth
		d := newDesk(t, choice)
		d.core.query = withTransaction
		d.core.query.ID = "q1"
		d.Show()
		window := received(t, d.windows, "a window")
		go func() { _, _ = window.link.ask(context.Background(), askEvents, 0) }() // a page that listens
		for !d.bridge.mayAsk() {
			time.Sleep(5 * time.Millisecond)
		}

		window.exit()

		if message := received(t, d.told, "what the user is told"); message != windowEnded {
			t.Fatal(message)
		}
		d.waitUntilClosed(t)
		if !slices.Equal(d.core.calls, []string{"CloseQuery(q1, true)"}) {
			t.Fatalf("calls: %q, want the query closed", d.core.calls)
		}
		expectNone(t, d.quits, "the program ends")
		d.Show()
		received(t, d.windows, "a new window")
	}
}

// Closing the window ends the program only if the user chose that.
func TestDesktopFollowsTheChoiceWhenItsWindowCloses(t *testing.T) {
	quits := false
	for _, test := range []struct {
		choice *chosen
		ends   bool
	}{{&chosen{}, false}, {&chosen{stays: &quits}, true}} {
		d := newDesk(t, test.choice)
		d.Show()
		window := received(t, d.windows, "a window")
		if !window.mayClose(t) { // no page listens, so nobody is asked
			t.Fatal("it may not close")
		}
		window.exit()
		if test.ends {
			received(t, d.quits, "the program ends")
			d.Show()
			expectNone(t, d.windows, "a window of a program that ends")
		} else {
			d.waitUntilClosed(t)
			expectNone(t, d.quits, "the program ends")
		}
		expectNone(t, d.told, "a message about a window that was closed")
	}
}

// A window asked for while the last one is closing opens after it.
func TestDesktopOpensAgainAfterClosing(t *testing.T) {
	d := newDesk(t, &chosen{})
	d.Show()
	window := received(t, d.windows, "a window")
	if !window.mayClose(t) {
		t.Fatal("it may not close")
	}
	d.Show()
	expectNone(t, d.windows, "a second window beside the first")
	window.exit()
	received(t, d.windows, "the window asked for meanwhile")
}

// Quitting with a window open closes that first, and then ends the program.
func TestDesktopQuitsAfterItsWindow(t *testing.T) {
	d := newDesk(t, &chosen{})
	if !d.MayQuit() {
		t.Fatal("a program without a window may end at once")
	}
	d = newDesk(t, &chosen{})
	d.Show()
	window := received(t, d.windows, "a window")
	if d.MayQuit() {
		t.Fatal("the program would end before its window")
	}
	if asked := received(t, window.asked, "the window is asked to close"); asked != askClose {
		t.Fatal(asked)
	}
	window.exit()
	received(t, d.quits, "the program ends")
	if !d.MayQuit() {
		t.Fatal("the program does not end after its window")
	}
}

func listens(t *testing.T, d *desk, window *fakeWindow) {
	t.Helper()
	go func() { _, _ = window.link.ask(context.Background(), askEvents, 0) }()
	for deadline := time.Now().Add(3 * time.Second); !d.bridge.mayAsk(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the page does not listen")
		}
	}
}

func (d *desk) isClosing() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.Desktop.open != nil && d.Desktop.open.isClosing
}

// The window asks again when it is told to close. It gets the same answer, also
// if its page has begun to listen meanwhile: it is about to be ended.
func TestDesktopKeepsItsPermissionToClose(t *testing.T) {
	d := newDesk(t, &chosen{})
	d.core.query = withTransaction
	d.Show()
	window := received(t, d.windows, "a window")
	d.MayQuit() // no page listens yet
	received(t, window.asked, "the window is asked to close")
	listens(t, d, window)
	if !window.mayClose(t) {
		t.Fatal("the window is refused what it was told to do")
	}
	window.exit()
	received(t, d.quits, "the program ends")
}

// What the user wants while a window that crashed is cleaned up after is done.
func TestDesktopIsAskedWhileItCleansUp(t *testing.T) {
	for _, wish := range []string{"open", "quit"} {
		t.Run(wish, func(t *testing.T) {
			d := newDesk(t, &chosen{})
			d.core.query, d.core.closing = withTransaction, make(chan struct{})
			d.Show()
			window := received(t, d.windows, "a window")
			listens(t, d, window)
			d.mu.Lock()
			ended := d.Desktop.open.link.ended
			d.mu.Unlock()
			window.exit()
			<-ended

			if wish == "open" {
				d.Show()
			} else if d.MayQuit() {
				t.Fatal("the program would end before the queries have")
			}
			close(d.core.closing)

			if wish == "open" {
				received(t, d.windows, "the window asked for")
			} else {
				received(t, d.quits, "the program ends")
			}
		})
	}
}

// A window that the page has agreed to close is ended if it does not close.
func TestDesktopEndsAWindowThatDoesNotClose(t *testing.T) {
	d := newDesk(t, &chosen{})
	d.Show()
	window := received(t, d.windows, "a window")
	d.bridge.closeWindow()
	received(t, window.asked, "the window is asked to close")
	if !d.isClosing() {
		t.Fatal("nothing sees to it that the window closes")
	}
}
