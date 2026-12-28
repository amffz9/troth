package query

import (
	"context"
	"slices"
	"strings"
	"testing"

	"troth/internal/api"
	m "troth/internal/model"
)

// probed runs a text on PostgreSQL, where the session says whether its
// transaction wrote, and returns the view and what was sent for the run.
func probed(t *testing.T, wrote bool, text string) (api.QueryView, []string) {
	t.Helper()
	w, _, id := salesWorld(t)
	w.set(func() { w.kind, w.wrote = m.EnginePostgres, wrote })
	before := len(w.sentCopy())
	view := w.run(id, text)
	return view, w.sentCopy()[before:]
}

func (w *world) sentCopy() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.sent)
}

// A SELECT that calls a function is sent in a transaction, because the
// function can write. Nothing was written: the transaction ends by itself
// and the user sees nothing of it.
func TestFunctionThatOnlyReads(t *testing.T) {
	view, sent := probed(t, false, "SELECT count(*) FROM dbo.Orders")

	if want := []string{"begin", "SELECT count(*) FROM dbo.Orders", "wrote?", "commit"}; !slices.Equal(sent[:min(len(sent), 4)], want) {
		t.Errorf("sent %q, want it to begin with %q", sent, want)
	}
	if view.Transaction.Open {
		t.Errorf("a transaction is shown: %+v", view.Transaction)
	}
	for _, message := range view.Run.Messages {
		if strings.Contains(message.Text, "transaction") {
			t.Errorf("the user is told of it: %s", message.Text)
		}
	}
}

// The function wrote: the transaction stays open and the user decides.
func TestFunctionThatWrites(t *testing.T) {
	view, sent := probed(t, true, "SELECT archive_old_orders()")

	if slices.Contains(sent, "commit") || slices.Contains(sent, "rollback") {
		t.Errorf("the change was ended without the user: %q", sent)
	}
	if !view.Transaction.Open {
		t.Fatal("no transaction is open")
	}
	told := false
	for _, message := range view.Run.Messages {
		told = told || strings.Contains(message.Text, "Nothing is kept until you commit")
	}
	if !told {
		t.Errorf("the user is not told: %+v", view.Run.Messages)
	}
}

// The text ran, but the server could not be asked whether it wrote. What it
// may have written is rolled back, and the user is told so.
func TestFunctionWhoseWritingIsNotKnown(t *testing.T) {
	w, _, id := salesWorld(t)
	w.set(func() {
		w.kind, w.wrote = m.EnginePostgres, true
		w.before = func(_ context.Context, text string) error {
			if text == "wrote?" {
				return &m.Error{Kind: m.ErrDeadline, Message: "no answer"}
			}
			return nil
		}
	})
	view := w.run(id, "SELECT archive_old_orders()")

	if sent := w.sentCopy(); !slices.Contains(sent, "rollback") || slices.Contains(sent, "commit") {
		t.Errorf("sent %q, want a rollback and no commit", sent)
	}
	told := false
	for _, message := range view.Run.Messages {
		told = told || strings.Contains(message.Text, "could not find out whether this text changed data")
	}
	if !told || view.Transaction.Open {
		t.Errorf("told %v, transaction open %v: %+v", told, view.Transaction.Open, view.Run.Messages)
	}
}

// Only a text that looks like a read and calls something is sent this way.
func TestWhatIsNotProbed(t *testing.T) {
	for _, text := range []string{
		"SELECT Id FROM dbo.Orders",   // calls nothing
		"VACUUM (ANALYZE) dbo.Orders", // cannot run in a transaction
		"SHOW search_path",
	} {
		if _, sent := probed(t, true, text); slices.Contains(sent, "wrote?") {
			t.Errorf("%s: probed: %q", text, sent)
		}
	}
}

// SQL Server cannot be asked, and is sent what it was sent before.
func TestOtherEnginesAreNotProbed(t *testing.T) {
	w, _, id := salesWorld(t)
	w.set(func() { w.wrote = true })
	w.run(id, "SELECT COUNT(*) FROM dbo.Orders")
	if sent := w.sentCopy(); slices.Contains(sent, "begin") || slices.Contains(sent, "wrote?") {
		t.Errorf("sent %q", sent)
	}
}
