package shell

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// linked returns two ends of a link and what breaks it.
func linked(t *testing.T, here, there map[string]answerer) (a, b *link, sever func()) {
	t.Helper()
	readA, writeB := io.Pipe()
	readB, writeA := io.Pipe()
	a, b = newLink(writeA, here), newLink(writeB, there)
	go a.listen(readA)
	go b.listen(readB)
	sever = func() { writeA.Close(); writeB.Close() }
	t.Cleanup(sever)
	return a, b, sever
}

func echo(_ context.Context, value json.RawMessage) (any, error) { return value, nil }

// Both sides ask, answers come back as they were given, also large ones, and
// an error is an error.
func TestLinkAsksBothWays(t *testing.T) {
	refuse := func(context.Context, json.RawMessage) (any, error) { return nil, errors.New("no: <&>") }
	fail := func(context.Context, json.RawMessage) (any, error) { panic("a mistake") }
	a, b, _ := linked(t, map[string]answerer{"echo": echo}, map[string]answerer{"echo": echo, "refuse": refuse, "fail": fail})
	large := strings.Repeat("ä<\n", 2<<20)
	for _, side := range []*link{a, b} {
		raw, err := side.ask(context.Background(), "echo", large)
		if err != nil {
			t.Fatal(err)
		}
		var back string
		if err := json.Unmarshal(raw, &back); err != nil || back != large {
			t.Fatalf("a text of %d bytes came back as %d (%v)", len(large), len(back), err)
		}
	}
	for ask, want := range map[string]string{"refuse": "no: <&>", "fail": "internal error in fail", "unknown": "there is no answer to unknown"} {
		if _, err := a.ask(context.Background(), ask, nil); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %q", ask, err, want)
		}
	}
}

// A question that waits holds up no other, and giving it up reaches the side
// that works on it.
func TestLinkWaitsBesideOtherQuestions(t *testing.T) {
	cancelled := make(chan struct{})
	wait := func(ctx context.Context, _ json.RawMessage) (any, error) {
		<-ctx.Done()
		close(cancelled)
		return nil, ctx.Err()
	}
	a, _, _ := linked(t, nil, map[string]answerer{"wait": wait, "echo": echo})
	ctx, giveUp := context.WithCancel(context.Background())
	waited := make(chan error, 1)
	go func() { _, err := a.ask(ctx, "wait", nil); waited <- err }()
	if raw, err := a.ask(context.Background(), "echo", 7); err != nil || string(raw) != "7" {
		t.Fatalf("%s, %v", raw, err)
	}
	time.Sleep(50 * time.Millisecond) // the wait arrives there
	giveUp()
	if err := <-waited; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("the other side works on")
	}
}

// When one side is gone, the other's questions end, and what it was asked is
// cancelled.
func TestLinkEndsWithTheOtherSide(t *testing.T) {
	working, cancelled := make(chan struct{}), make(chan struct{})
	work := func(ctx context.Context, _ json.RawMessage) (any, error) {
		close(working)
		<-ctx.Done()
		close(cancelled)
		return nil, nil
	}
	a, b, sever := linked(t, nil, map[string]answerer{"work": work})
	asked := make(chan error, 1)
	go func() { _, err := a.ask(context.Background(), "work", nil); asked <- err }()
	<-working
	sever()
	if err := <-asked; !errors.Is(err, errLinkEnded) {
		t.Fatal(err)
	}
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("work for a side that is gone goes on")
	}
	for _, side := range []*link{a, b} {
		if _, err := side.ask(context.Background(), "echo", nil); !errors.Is(err, errLinkEnded) {
			t.Fatalf("a question after the end: %v", err)
		}
	}
}

// A side that has stopped reading holds up nobody who gives up waiting.
func TestLinkGivesUpOnASideThatDoesNotRead(t *testing.T) {
	_, nobodyReads := io.Pipe()
	defer nobodyReads.Close()
	a := newLink(nobodyReads, nil)
	defer a.end()
	for range 2 { // the second question waits behind the first
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		gaveUp := make(chan error, 1)
		go func() { _, err := a.ask(ctx, "echo", nil); gaveUp <- err }()
		select {
		case err := <-gaveUp:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("the question waits for ever")
		}
	}
}
