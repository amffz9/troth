package core

import (
	"strings"
	"testing"

	"troth/internal/api"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

// openQuery opens a query tab for a database given by name.
func (e *harness) openQuery(profileID m.ProfileID, database string) api.QueryView {
	e.t.Helper()
	view, err := e.core.OpenQuery(e.ctx, profileID, e.databaseID(profileID, database))
	if err != nil {
		e.t.Fatal(err)
	}
	return view
}

// waitQuery waits for a view of a query tab that satisfies a condition.
func (e *harness) waitQuery(id api.QueryID, what string, ok func(api.QueryView) bool) api.QueryView {
	e.t.Helper()
	var last api.QueryView
	waitUntil(e.t, what, func() bool {
		view, err := e.core.Query(e.ctx, id)
		if err != nil {
			e.t.Fatal(err)
		}
		last = view
		return ok(view)
	})
	return last
}

func (e *harness) runQuery(id api.QueryID, text string) api.QueryView {
	e.t.Helper()
	if _, err := e.core.RunQuery(e.ctx, id, api.QueryInput{Text: text}); err != nil {
		e.t.Fatal(err)
	}
	return e.waitQuery(id, "the run ends", func(view api.QueryView) bool { return view.Run.State != api.RunRunning })
}

// userSQL returns the batches of the user that reached a server.
func userSQL(calls []string) []string {
	var sent []string
	for _, call := range calls {
		text, isQuery := strings.CutPrefix(call, "query: ")
		if isQuery && !contains([]string{"place", "rights", "begin", "commit", "rollback", "use"}, text) {
			sent = append(sent, text)
		}
	}
	return sent
}

// Design X2: another server takes the address after the structure was read. It
// is never sent a word of what the user wrote.
func TestReplacedServerReceivesNoUserSQL(t *testing.T) {
	e := newHarness(t)
	first := e.server("one")
	database := first.AddDB("Sales", "guid-1", "2026-01-01T00:00:00.000")
	id := e.profile("dev", first)
	e.connect(id)
	e.setAccess(id, writable)
	tab := e.openQuery(id, "Sales").ID
	if view := e.runQuery(tab, "SELECT 1"); view.Run.State != api.RunDone {
		t.Fatalf("the first run: %+v", view.Run)
	}

	// The same server now has another database under the name.
	first.ResetCalls()
	database.Recreate("guid-2", "2026-02-02T00:00:00.000")
	second := e.openQuery(id, "Sales").ID
	view := e.runQuery(second, "DELETE dbo.Orders")
	if view.Run.State != api.RunFailed || len(userSQL(first.Calls())) != 0 {
		t.Errorf("run %+v, sent %q", view.Run, userSQL(first.Calls()))
	}
	// And the tree learns of it.
	waitUntil(t, "the database shows as changed", func() bool {
		return e.databaseView(id, e.databaseID(id, "Sales")).Identity == api.Changed
	})
	if view, _ := e.core.Query(e.ctx, second); view.Right.Allow || !strings.Contains(view.Right.Reason, "Different database") {
		t.Errorf("right: %+v", view.Right)
	}
}

func TestQueryAccess(t *testing.T) {
	e := newHarness(t)
	server := e.server("one")
	for _, name := range []string{"Sales", "Prod"} {
		server.AddDB(name, "guid-"+name, "2026-01-01T00:00:00.000")
	}
	id := e.profile("box", server)
	e.connect(id)

	// A new connection is read-only.
	tab := e.openQuery(id, "Sales").ID
	view := e.waitQuery(tab, "the rights are known", func(view api.QueryView) bool { return view.Right.Allow })
	if !view.Right.ReadOnly {
		t.Errorf("a new connection is not read-only: %+v", view.Right)
	}
	if view = e.runQuery(tab, "DELETE dbo.Orders"); !view.Run.Messages[0].Refused {
		t.Errorf("run: %+v", view.Run)
	}
	if sent := userSQL(server.Calls()); len(sent) != 0 {
		t.Errorf("sent %q", sent)
	}

	// Sales alone allows changes. Reading Prod from it is the server's to
	// allow; changing something in a text that names Prod is not sent.
	e.setAccess(id, writable, "Sales")
	if view = e.runQuery(tab, "DELETE Prod.dbo.Orders"); !view.Run.Messages[0].Refused {
		t.Errorf("a read-only database was changed from another one: %+v", view.Run)
	}
	if view = e.runQuery(tab, "SELECT * FROM Prod.dbo.Orders"); view.Run.State != api.RunDone {
		t.Errorf("reading a read-only database from another one: %+v", view.Run)
	}
	e.setAccess(id, writable, "Prod")
	if view = e.runQuery(tab, "DELETE Prod.dbo.Orders"); view.Run.Messages[0].Refused {
		t.Errorf("run: %+v", view.Run)
	}
}

func TestDisconnectEndsQueries(t *testing.T) {
	e := newHarness(t)
	server := e.server("one")
	server.AddDB("Sales", "guid-1", "2026-01-01T00:00:00.000")
	id := e.profile("dev", server)
	e.connect(id)
	e.setAccess(id, writable)
	tab := e.openQuery(id, "Sales").ID
	if view := e.runQuery(tab, "DELETE dbo.Orders"); !view.Transaction.Open {
		t.Fatalf("no transaction: %+v", view)
	}
	told := make(chan api.QueryID, 100)
	defer e.core.Subscribe(func(event api.Event) {
		if event.Query != "" {
			told <- event.Query
		}
	})()
	if err := e.core.Disconnect(e.ctx, id); err != nil {
		t.Fatal(err)
	}
	if got := <-told; got != tab {
		t.Errorf("told of %s", got)
	}
	view, err := e.core.Query(e.ctx, tab)
	if err != nil || view.Transaction.Open || view.Notice == nil || view.Right.Allow {
		t.Errorf("after disconnecting: %+v, %v", view, err)
	}
	e.connect(id)
	if view = e.runQuery(tab, "SELECT 1"); view.Run.State != api.RunDone {
		t.Errorf("after connecting again: %+v", view.Run)
	}
}

// A query session that dies makes the core ask the server: if that does not
// answer either, the connection is lost.
func TestLostQuerySessionFindsLostServer(t *testing.T) {
	e := newHarness(t)
	server := e.server("one")
	server.AddDB("Sales", "guid-1", "2026-01-01T00:00:00.000")
	id := e.profile("dev", server)
	e.connect(id)
	e.setAccess(id, writable)
	tab := e.openQuery(id, "Sales").ID
	e.runQuery(tab, "SELECT 1")
	server.SetOpenError(&m.Error{Kind: m.ErrUnreachable, Message: "refused"})
	server.Cut()
	if view := e.runQuery(tab, "SELECT 2"); view.Run.State != api.RunUnknown && view.Run.State != api.RunFailed {
		t.Errorf("run: %+v", view.Run)
	}
	waitUntil(t, "the connection is lost", func() bool { return e.connectionView(id).Transport != api.Connected })
}

// Completion uses the held names of every database of the connection, and
// nothing of one that has become another database.
func TestCompletionUsesWhatIsHeld(t *testing.T) {
	e := newHarness(t)
	server := e.server("one")
	server.AddDB("Sales", "guid-1", "2026-01-01T00:00:00.000").AddTable("dbo", "Orders", fake.Col{Name: "Id", Type: "int"})
	audit := server.AddDB("Audit", "guid-2", "2026-01-01T00:00:00.000")
	audit.AddTable("dbo", "Entries", fake.Col{Name: "Id", Type: "int"})
	id := e.profile("dev", server)
	e.connect(id)
	e.setAccess(id, writable)
	tab := e.openQuery(id, "Sales").ID
	offered := func(text string) (names []string, notes string) {
		completion, err := e.core.CompleteQuery(e.ctx, tab, api.CompletionWanted{Text: text, At: len(text)})
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range completion.Items {
			names = append(names, item.Insert)
		}
		return names, strings.Join(completion.Notes, " ")
	}
	for _, name := range []string{"Sales", "Audit"} {
		e.loadNames(id, e.databaseID(id, name))
	}
	if names, _ := offered("SELECT * FROM "); !contains(names, "dbo.Orders") || !contains(names, "Audit.") {
		t.Errorf("in Sales: %q", names)
	}
	if names, _ := offered("SELECT * FROM Audit.dbo."); !contains(names, "Entries") {
		t.Errorf("in Audit: %q", names)
	}

	audit.Recreate("guid-3", "2026-02-02T00:00:00.000")
	e.refresh(id)
	waitUntil(t, "the database shows as changed", func() bool {
		return e.databaseView(id, e.databaseID(id, "Audit")).Identity == api.Changed
	})
	if names, notes := offered("SELECT * FROM Audit.dbo."); contains(names, "Entries") || notes == "" {
		t.Errorf("in the replaced Audit: %q, notes %q", names, notes)
	}
}
