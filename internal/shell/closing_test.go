package shell

import (
	"context"
	"testing"
	"time"

	"troth/internal/api"
)

// busyCore has one query, in a state the test chooses.
type busyCore struct {
	recorder
	query api.QueryView
}

func (c *busyCore) Queries(context.Context) []api.QueryView { return []api.QueryView{c.query} }

var (
	withTransaction = api.QueryView{Transaction: api.TransactionView{Open: true}}
	withStatement   = api.QueryView{Run: &api.QueryRun{State: api.RunRunning}}
	finished        = api.QueryView{Run: &api.QueryRun{State: api.RunDone}}
)

// The window may close at once unless something would be undone, and then only
// after the page has been asked and has answered.
func TestClosingAsksOnlyWhenSomethingWouldBeUndone(t *testing.T) {
	for _, test := range []struct {
		name     string
		query    api.QueryView
		isPage   bool
		mayClose bool
	}{
		{"nothing open", finished, true, true},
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
			if got := bridge.mayClose(); got != test.mayClose {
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
			if !bridge.mayClose() {
				t.Fatal("the window must close after the answer")
			}
		})
	}
}
