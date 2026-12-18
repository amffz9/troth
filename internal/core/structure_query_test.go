package core

import (
	"fmt"
	"slices"
	"testing"

	"troth/internal/api"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

// calls counts the adapter calls that are exactly this.
func calls(server *fake.Server, call string) int {
	return len(slices.DeleteFunc(server.Calls(), func(made string) bool { return made != call }))
}

// waitReread waits until what statements changed has been read again.
func (e *harness) waitReread() {
	e.t.Helper()
	waitUntil(e.t, "nothing waits to be read again", func() bool {
		e.core.mu.Lock()
		defer e.core.mu.Unlock()
		return len(e.core.structure) == 0
	})
	waitIdle(e.t, e.core)
}

func (e *harness) offered(tab api.QueryID, text string) []string {
	e.t.Helper()
	completion, err := e.core.CompleteQuery(e.ctx, tab, api.CompletionWanted{Text: text, At: len(text)})
	if err != nil {
		e.t.Fatal(err)
	}
	var names []string
	for _, item := range completion.Items {
		names = append(names, item.Insert)
	}
	return names
}

// A statement run in a query tab reads again the names of the database it
// changed and the held objects it names, and nothing else.
func TestStatementReadsAgainOnlyWhatItChanged(t *testing.T) {
	f := newFixture(t, writable)
	f.loadNames(f.profileID, f.billingID)
	orders := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	customers := f.keyOf(f.profileID, f.billingID, "dbo", "Customers")
	f.openObject(f.profileID, orders)
	f.openObject(f.profileID, customers)
	tab := f.openQuery(f.profileID, "Billing").ID
	if _, err := f.core.SetTransactionMode(f.ctx, tab, api.KeepAtOnce); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, f.core)

	// The made-up server answers the statements; the test changes it.
	f.catalog.SetColumns(f.orders, fake.Col{Name: "Id", Type: "bigint"}, fake.Col{Name: "CustomerId", Type: "int"},
		fake.Col{Name: "Total", Type: "decimal(12,2)"}, fake.Col{Name: "Note", Type: "nvarchar(50)", Nullable: true})
	f.catalog.ResetCalls()
	script := "ALTER TABLE dbo.Orders ADD Note nvarchar(50);\nALTER TABLE dbo.OrderLines ADD Note int;\nALTER TABLE Archive.dbo.Orders ADD Note int;\n"
	for i := range 50 { // a migration: one read all the same
		script += fmt.Sprintf("ALTER TABLE dbo.Orders ADD CONSTRAINT CK_%d CHECK (Total >= %d);\nGO\n", i, i)
	}
	view := f.runQuery(tab, script)
	if view.Run.State != api.RunDone {
		t.Fatalf("run: %+v", view.Run)
	}
	waitUntil(t, "the page shows the new column", func() bool {
		detail := f.heldObject(f.profileID, orders).Detail
		return detail != nil && slices.ContainsFunc(detail.Columns, func(column m.Column) bool { return column.Name == "Note" })
	})
	f.waitReread()
	// One read of the names, one of the open table it changed; none of the
	// other open table, of the table that is not held, or of Archive, whose
	// names were not loaded.
	if names, details := calls(f.catalog, "names Billing"), calls(f.catalog, "detail Billing"); names != 1 || details != 1 {
		t.Errorf("%d reads of the names and %d of details: %q", names, details, f.catalog.Calls())
	}
	if calls(f.catalog, "names Archive") != 0 || countCalls(f.catalog, "source") != 0 {
		t.Errorf("read more than was changed: %q", f.catalog.Calls())
	}
	if names := f.offered(tab, "SELECT * FROM dbo.Orders AS o WHERE o."); !contains(names, "Note") {
		t.Errorf("completion does not offer the new column: %q", names)
	}

	// Archive, once its names are held, is read again for a name of three parts.
	f.loadNames(f.profileID, f.archiveID)
	f.catalog.ResetCalls()
	f.runQuery(tab, "DROP TABLE IF EXISTS Archive.dbo.Orders")
	waitUntil(t, "the names of Archive are read", func() bool { return calls(f.catalog, "names Archive") > 0 })
	f.waitReread()
	if calls(f.catalog, "names Archive") != 1 || calls(f.catalog, "names Billing") != 0 {
		t.Errorf("not the names of Archive alone: %q", f.catalog.Calls())
	}
}

// Inside a transaction, the names are read once it is committed: before that
// no other session sees the change.
func TestStatementInATransactionIsReadAfterTheCommit(t *testing.T) {
	f := newFixture(t, writable)
	f.loadNames(f.profileID, f.billingID)
	tab := f.openQuery(f.profileID, "Billing").ID
	waitIdle(t, f.core)
	f.catalog.ResetCalls()
	if view := f.runQuery(tab, "CREATE TABLE dbo.Notes (Id int)"); !view.Transaction.Open {
		t.Fatalf("no transaction: %+v", view)
	}
	f.waitReread()
	if calls(f.catalog, "names Billing") != 0 {
		t.Fatalf("read before the commit: %q", f.catalog.Calls())
	}
	f.billing.AddTable("dbo", "Notes", fake.Col{Name: "Id", Type: "int"})
	if _, err := f.core.EndTransaction(f.ctx, tab, true); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the tree shows the new table", func() bool {
		return contains(listedNames(f.heldNames(f.profileID, f.billingID)), "dbo.Notes")
	})
	f.waitReread()
	if calls(f.catalog, "names Billing") != 1 {
		t.Errorf("names read %d times: %q", calls(f.catalog, "names Billing"), f.catalog.Calls())
	}
}

// The open page of a table that a statement dropped says that it was dropped.
func TestDroppedTableShowsAsDropped(t *testing.T) {
	f := newFixture(t, writable)
	f.loadNames(f.profileID, f.billingID)
	customers := f.keyOf(f.profileID, f.billingID, "dbo", "Customers")
	f.openObject(f.profileID, customers)
	tab := f.openQuery(f.profileID, "Billing").ID
	if _, err := f.core.SetTransactionMode(f.ctx, tab, api.KeepAtOnce); err != nil {
		t.Fatal(err)
	}
	f.catalog.Drop(f.customers)
	f.runQuery(tab, "DROP TABLE [dbo].[Customers]")
	waitUntil(t, "the page says the table was dropped", func() bool {
		return f.heldObject(f.profileID, customers).Unit.State == api.UnitDropped
	})
	f.waitReread()
	if view := f.heldObject(f.profileID, customers); view.Detail == nil || contains(listedNames(f.heldNames(f.profileID, f.billingID)), "dbo.Customers") {
		t.Errorf("after the drop: %+v", view.Unit)
	}
}
