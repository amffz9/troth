package endtoend

import (
	"slices"
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/model"
)

// What a query changes of structure shows without a refresh: on the open
// table's page, in the tree and in completion, once others can see it.

// waitObject waits until the held page of an object satisfies a condition.
func (troth *tool) waitObject(profile model.ProfileID, key model.ObjectKey, what string, ok func(api.ObjectView) bool) api.ObjectView {
	troth.t.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		view, err := troth.core.Object(testContext(troth.t), profile, key)
		if err != nil {
			troth.t.Fatal(err)
		}
		if ok(view) {
			return view
		}
		if time.Now().After(deadline) {
			troth.t.Fatalf("%s never happened: %+v, columns %s", what, view.Unit, columns(view))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func hasColumn(name string) func(api.ObjectView) bool {
	return func(view api.ObjectView) bool {
		return view.Detail != nil && slices.ContainsFunc(view.Detail.Columns, func(column model.Column) bool { return column.Name == name })
	}
}

// offers says whether completion offers a word.
func (troth *tool) offers(tab api.QueryID, text, word string) bool {
	troth.t.Helper()
	completion, err := troth.core.CompleteQuery(testContext(troth.t), tab, api.CompletionWanted{Text: text, At: len(text)})
	if err != nil {
		troth.t.Fatal(err)
	}
	return slices.ContainsFunc(completion.Items, func(item api.Suggestion) bool { return item.Label == word })
}

func TestStructureFollowsQueriesOnSQLServer(t *testing.T) {
	server := shared(t)
	makeDatabase(t, server, "E2E_Follow", "CREATE TABLE dbo.Orders (Id int PRIMARY KEY, Total int NOT NULL)", "CREATE TABLE dbo.Customers (Id int PRIMARY KEY)")
	troth := startTool(t)
	profile := troth.addConnection("Follow", server.Port, "sa", server.Password)
	troth.connect(profile)
	troth.setAccess(profile, "E2E_Follow", model.AccessWritable)
	names := troth.readNames(profile, "E2E_Follow")
	orders := objectIn(t, names, "dbo.Orders").Object.Key
	if _, err := troth.core.OpenObject(testContext(t), profile, orders); err != nil {
		t.Fatal(err)
	}
	tab := troth.openQuery(profile, names)

	// In a transaction: the page shows the column once it is committed.
	if view := troth.runText(tab.ID, "ALTER TABLE dbo.Orders ADD Note nvarchar(50) NULL"); !view.Transaction.Open {
		t.Fatalf("no transaction: %s %s", view.Run.State, messages(view))
	}
	if hasColumn("Note")(troth.readObjectHeld(profile, orders)) {
		t.Error("the page shows the column before the commit")
	}
	if _, err := troth.core.EndTransaction(testContext(t), tab.ID, true); err != nil {
		t.Fatal(err)
	}
	troth.waitObject(profile, orders, "the new column on the page", hasColumn("Note"))
	if !troth.offers(tab.ID, "SELECT * FROM dbo.Orders AS o WHERE o.", "Note") {
		t.Error("completion does not offer the new column")
	}

	// Each change at once: sp_rename, and a new table in the tree.
	if _, err := troth.core.SetTransactionMode(testContext(t), tab.ID, api.KeepAtOnce); err != nil {
		t.Fatal(err)
	}
	view := troth.runText(tab.ID, "EXEC sp_rename 'dbo.Orders.Note', 'Remark', 'COLUMN';\nCREATE TABLE dbo.Lines (Id int)")
	if view.Run.State != api.RunDone {
		t.Fatalf("%s: %s", view.Run.State, messages(view))
	}
	troth.waitObject(profile, orders, "the renamed column on the page", hasColumn("Remark"))
	deadline := time.Now().Add(time.Minute)
	for !slices.ContainsFunc(troth.heldNames(profile, "E2E_Follow").Objects, func(row api.ObjectRow) bool { return row.Object.Name == "Lines" }) {
		if time.Now().After(deadline) {
			t.Fatal("the new table is not in the tree")
		}
		time.Sleep(50 * time.Millisecond)
	}

	// A dropped table's page says so.
	troth.runText(tab.ID, "DROP TABLE dbo.Orders")
	troth.waitObject(profile, orders, "the page says the table was dropped", func(view api.ObjectView) bool { return view.Unit.State == api.UnitDropped })
}

func TestStructureFollowsQueriesOnPostgres(t *testing.T) {
	server := postgresDatabase(t, "e2e_follow")
	server.exec(t, "CREATE TABLE customers (id integer PRIMARY KEY, name text)")
	troth := startTool(t)
	profile := troth.addProfile(server)
	troth.connect(profile)
	troth.setAccess(profile, server.database, model.AccessWritable)
	names := troth.readNames(profile, server.database)
	customers := find(t, names, "public", "customers").Key
	if _, err := troth.core.OpenObject(testContext(t), profile, customers); err != nil {
		t.Fatal(err)
	}
	tab := troth.openQuery(profile, names)
	// Without quotes the name is folded, as the server does.
	if view := troth.runText(tab.ID, "ALTER TABLE Customers ADD COLUMN note text"); !view.Transaction.Open {
		t.Fatalf("no transaction: %s %s", view.Run.State, messages(view))
	}
	if _, err := troth.core.EndTransaction(testContext(t), tab.ID, true); err != nil {
		t.Fatal(err)
	}
	troth.waitObject(profile, customers, "the new column on the page", hasColumn("note"))
	if !troth.offers(tab.ID, "SELECT * FROM customers AS c WHERE c.", "note") {
		t.Error("completion does not offer the new column")
	}

	// A failed statement in a batch undoes the batch: nothing to read.
	view := troth.runText(tab.ID, "ALTER TABLE customers ADD COLUMN gone int; SELECT 1/0")
	if view.Run.State != api.RunFailed {
		t.Fatalf("%s: %s", view.Run.State, messages(view))
	}
	if strings.Contains(columns(troth.readObjectHeld(profile, customers)), "gone") {
		t.Error("a column of a failed batch is shown")
	}
}

// readObjectHeld is the held page of an object, without reading.
func (troth *tool) readObjectHeld(profile model.ProfileID, key model.ObjectKey) api.ObjectView {
	troth.t.Helper()
	view, err := troth.core.Object(testContext(troth.t), profile, key)
	if err != nil {
		troth.t.Fatal(err)
	}
	return view
}

// heldNames is the held tree of a database, without reading.
func (troth *tool) heldNames(profile model.ProfileID, database string) api.NamesView {
	troth.t.Helper()
	view, err := troth.core.Names(testContext(troth.t), profile, troth.database(profile, database).ID)
	if err != nil {
		troth.t.Fatal(err)
	}
	return view
}
