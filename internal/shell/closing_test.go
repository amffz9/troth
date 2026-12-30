package shell

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"troth/internal/api"
)

// busyCore has one query, in a state the test chooses.
type busyCore struct {
	recorder
	query   api.QueryView
	closing chan struct{} // if set, closing a query waits for it
	change  chan struct{} // if set, a change of structure runs until then
}

func (c *busyCore) CloseQuery(ctx context.Context, id api.QueryID, discard bool) error {
	if c.closing != nil {
		<-c.closing
	}
	return c.recorder.CloseQuery(ctx, id, discard)
}

func (c *busyCore) RunPlan(ctx context.Context, plan api.PlanID) (api.PlanOutcome, error) {
	if c.change != nil {
		<-c.change
	}
	return c.recorder.RunPlan(ctx, plan)
}

func (c *busyCore) Queries(context.Context) []api.QueryView { return []api.QueryView{c.query} }

var (
	withTransaction = api.QueryView{Transaction: api.TransactionView{Open: true}}
	withStatement   = api.QueryView{Run: &api.QueryRun{State: api.RunRunning}}
	finished        = api.QueryView{Run: &api.QueryRun{State: api.RunDone}}
)

// The page is told before the window closes: it saves the texts of the queries,
// and asks the user if something would be undone.
func TestClosingTellsThePageFirst(t *testing.T) {
	for _, test := range []struct {
		name     string
		query    api.QueryView
		isPage   bool
		mayClose bool
	}{
		{"nothing open", finished, true, false},
		{"nothing open, and the page is gone", finished, false, true},
		{"an open transaction", withTransaction, true, false},
		{"a running statement", withStatement, true, false},
		{"an open transaction, but the page is gone", withTransaction, false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Set up: a page that has listened for events, or none.
			bridge := NewBridge(&busyCore{query: test.query}, Info{})
			if test.isPage {
				bridge.Events(context.Background(), 0, time.Millisecond)
			}

			// Act and expect.
			if got := bridge.mayClose(false); got != test.mayClose {
				t.Fatalf("may close: %v, want %v", got, test.mayClose)
			}
			if test.mayClose {
				return
			}
			batch := bridge.Events(context.Background(), 0, time.Millisecond)
			if len(batch.Events) != 1 || !batch.Events[0].Closing {
				t.Fatalf("the page was not asked: %+v", batch)
			}

			// Act: the user answers that it may close.
			if reply := bridge.Invoke(context.Background(), "closeWindow", nil); reply.Error != "" {
				t.Fatal(reply.Error)
			}
			if !bridge.mayClose(false) {
				t.Fatal("the window must close after the answer")
			}
		})
	}
}

// A page that does not answer keeps the window open only if something would be
// undone.
func TestClosingWithoutAnAnswer(t *testing.T) {
	for _, test := range []struct {
		query  api.QueryView
		closes bool
	}{{finished, true}, {withTransaction, false}} {
		// Set up: a page that listens and then says nothing.
		bridge := NewBridge(&busyCore{query: test.query}, Info{})
		bridge.Events(context.Background(), 0, time.Millisecond)
		closed := make(chan struct{})
		bridge.closeNow = func() { close(closed) }

		bridge.mayClose(false)

		select {
		case <-closed:
			if !test.closes {
				t.Error("it closed over an open transaction")
			}
		case <-time.After(savesWithin + time.Second):
			if test.closes {
				t.Error("the window stays open")
			}
		}
	}
}

// A page that asks the user something keeps the window open as long as it takes.
func TestClosingWaitsForAQuestion(t *testing.T) {
	bridge := NewBridge(&busyCore{query: finished}, Info{})
	bridge.Events(context.Background(), 0, time.Millisecond)
	closed := make(chan struct{})
	bridge.closeNow = func() { close(closed) }

	bridge.mayClose(false)
	if reply := bridge.Invoke(context.Background(), "holdWindow", nil); reply.Error != "" {
		t.Fatal(reply.Error)
	}

	select {
	case <-closed:
		t.Fatal("it closed under the question")
	case <-time.After(savesWithin + 500*time.Millisecond):
	}
}

// A change of a table's structure that is being made counts as unfinished.
func TestClosingWaitsForAChangeOfStructure(t *testing.T) {
	core := &busyCore{query: finished, change: make(chan struct{})}
	bridge := NewBridge(core, Info{})
	ended := make(chan struct{})
	go func() {
		bridge.Invoke(context.Background(), "runPlan", json.RawMessage(`{"plan":"p1"}`))
		close(ended)
	}()
	for deadline := time.Now().Add(3 * time.Second); !bridge.hasUnfinishedWork(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the window would close without a question")
		}
	}
	close(core.change)
	<-ended
	if bridge.hasUnfinishedWork() {
		t.Fatal("it still counts after its end")
	}
}
