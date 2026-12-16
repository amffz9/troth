package core

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

func columnNames(view api.ObjectView) []string {
	var out []string
	if view.Detail != nil {
		for _, column := range view.Detail.Columns {
			out = append(out, column.Name)
		}
	}
	return out
}

// C1: dbo.Orders with different columns in two databases on one server.
func TestC1_SameNameInTwoDatabases(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	f.loadNames(f.profileID, f.archiveID)
	billingOrders := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	archiveOrders := f.keyOf(f.profileID, f.archiveID, "dbo", "Orders")

	billing := f.openObject(f.profileID, billingOrders)
	archive := f.openObject(f.profileID, archiveOrders)

	if billingOrders.DB != f.billingID || archiveOrders.DB != f.archiveID {
		t.Fatalf("each key is under its own database: %v %v", billingOrders, archiveOrders)
	}
	if strings.Join(columnNames(billing), ",") != "Id,CustomerId,Total" || strings.Join(columnNames(archive), ",") != "ArchivedId" {
		t.Fatalf("each has its own columns: %v / %v", columnNames(billing), columnNames(archive))
	}
}

// C2: dbo.Orders and sales.Orders in one database.
func TestC2_SameNameInTwoSchemas(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.billing.AddTable("sales", "Orders", fake.Col{Name: "SaleId", Type: "int"})

	view := f.loadNames(f.profileID, f.billingID)
	dbo := f.openObject(f.profileID, f.keyOf(f.profileID, f.billingID, "dbo", "Orders"))
	sales := f.openObject(f.profileID, f.keyOf(f.profileID, f.billingID, "sales", "Orders"))

	if occurrences(currentRows(view), "dbo.Orders") != 1 || occurrences(currentRows(view), "sales.Orders") != 1 {
		t.Fatalf("two nodes: %v", currentRows(view))
	}
	if columnNames(dbo)[0] != "Id" || strings.Join(columnNames(sales), ",") != "SaleId" {
		t.Fatalf("each has its own detail: %v / %v", columnNames(dbo), columnNames(sales))
	}
}

// C3: a case-sensitive database with Orders and orders; V3 passes.
func TestC3_CaseSensitiveNames(t *testing.T) {
	e := newHarness(t)
	server := e.server("srvCS")
	database := server.AddDB("CaseDB", "c5c50000-0000-0000-0000-000000000003", "2026-12-01T10:00:00.000")
	database.SetCaseSensitive(true)
	database.AddTable("dbo", "Orders", fake.Col{Name: "Upper", Type: "int"})
	database.AddTable("dbo", "orders", fake.Col{Name: "Lower", Type: "int"})
	profileID := e.profile("case", server)
	e.connect(profileID)
	e.approve(profileID, m.EnvDev)
	databaseID := e.databaseID(profileID, "CaseDB")

	view := e.loadNames(profileID, databaseID)
	upper := e.openObject(profileID, e.keyOf(profileID, databaseID, "dbo", "Orders"))
	lower := e.openObject(profileID, e.keyOf(profileID, databaseID, "dbo", "orders"))
	verify, _ := e.core.Verify(e.ctx, profileID, databaseID)

	if len(currentRows(view)) != 2 {
		t.Fatalf("two nodes: %v", currentRows(view))
	}
	if columnNames(upper)[0] != "Upper" || columnNames(lower)[0] != "Lower" {
		t.Fatalf("each has its own detail: %v / %v", columnNames(upper), columnNames(lower))
	}
	for _, check := range verify.Checks[1:3] {
		if check.Outcome != outAgrees {
			t.Fatalf("%s must agree under a case-sensitive collation: %+v", check.ID, check)
		}
	}
}

// C4: drop and recreate a table with the same name: new key; old detail gone.
func TestC4_DropAndRecreateGivesNewKey(t *testing.T) {
	f := newFixture(t, m.EnvLive)
	f.loadNames(f.profileID, f.billingID)
	old := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	f.openObject(f.profileID, old)
	f.catalog.Drop(f.orders)
	f.billing.AddTable("dbo", "Orders", fake.Col{Name: "NewId", Type: "int"})
	view := f.loadNames(f.profileID, f.billingID)
	newKey := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	if newKey == old {
		t.Fatal("a recreated table must have a new key")
	}
	if occurrences(currentRows(view), "dbo.Orders") != 1 {
		t.Fatalf("one current node expected: %v", currentRows(view))
	}
	if goneRows(view)["dbo.Orders"] != api.UnitDropped {
		t.Fatalf("full coverage in both reads: the old one is dropped, got %v", goneRows(view))
	}
	objectView := f.heldObject(f.profileID, old)
	if objectView.Unit.State != api.UnitDropped || objectView.Unit.Mark.Kind != api.MarkStale {
		t.Fatalf("the displayed old detail must be marked dropped and stale: %+v", objectView.Unit)
	}
	f.core.CloseObject(f.ctx, f.profileID, old)
	if view := f.heldObject(f.profileID, old); view.Detail != nil {
		t.Fatal("the old detail must be gone once closed")
	}
	if newView := f.openObject(f.profileID, newKey); newView.Detail == nil || newView.Detail.Columns[0].Name != "NewId" {
		t.Fatalf("new table detail: %+v", newView.Unit)
	}
}

// C5: move dbo.Orders to sales, then refresh: one node, under sales.
func TestC5_MoveThenRefreshGivesOneNodeUnderSales(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	f.openObject(f.profileID, key)
	f.catalog.Move(f.orders, "sales")
	// Hold the re-read of the displayed object so the state right after the names publish is visible.
	paused := f.catalog.Pause("detail:after-header")
	loading := inBackground(func() api.NamesView { return f.loadNames(f.profileID, f.billingID) })
	waitReached(t, paused)
	view := f.heldNames(f.profileID, f.billingID)
	r := currentRows(view)
	if contains(r, "dbo.Orders") || occurrences(r, "sales.Orders") != 1 {
		t.Fatalf("one node under sales expected: %v", r)
	}
	if objectView := f.heldObject(f.profileID, key); !strings.Contains(strings.Join(objectView.Unit.Mark.Reasons, " "), "now sales.Orders") {
		t.Fatalf("the displayed detail must say it moved: %+v", objectView.Unit)
	}
	paused.Release()
	receive(t, loading)
	if objectView := f.heldObject(f.profileID, key); objectView.Detail == nil || objectView.Detail.Object.Schema != "sales" || objectView.Unit.Mark.Kind != api.MarkRead {
		t.Fatalf("dev: the displayed object is re-read with the names: %+v", objectView.Unit)
	}
}

// C6: rename a table: one node, same key, new name.
func TestC6_RenameKeepsKey(t *testing.T) {
	f := newFixture(t, m.EnvLive)
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	f.catalog.Rename(f.orders, "Purchases")
	view := f.loadNames(f.profileID, f.billingID)
	if contains(currentRows(view), "dbo.Orders") || f.keyOf(f.profileID, f.billingID, "dbo", "Purchases") != key {
		t.Fatalf("same key, new name expected: %v", currentRows(view))
	}
	if len(goneRows(view)) != 0 {
		t.Fatalf("a rename is not a removal: %v", goneRows(view))
	}
}

// C7a: change a table between the two passes: discarded and retried, visibly;
// nothing mixed is shown.
func TestC7a_ChangeBetweenPassesIsRetried(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	var once atomic.Bool
	var pausePointer atomic.Pointer[fake.Pause]
	remove := f.catalog.Hook("names:between-passes", func() {
		if once.CompareAndSwap(false, true) {
			f.catalog.Rename(f.orders, "Changed")
			pausePointer.Store(f.catalog.Pause("names:after-header")) // catches the second attempt
		}
	})
	defer remove()
	loading := inBackground(func() api.NamesView { return f.loadNames(f.profileID, f.billingID) })
	for pausePointer.Load() == nil {
		time.Sleep(time.Millisecond)
	}
	paused := pausePointer.Load()
	waitReached(t, paused)
	databaseView := f.databaseView(f.profileID, f.billingID)
	if databaseView.Names.Attempt != 2 || !strings.Contains(databaseView.Names.Error, "catalog changing, retrying") {
		t.Fatalf("the retry must be visible: %+v", databaseView.Names)
	}
	if contains(currentRows(f.heldNames(f.profileID, f.billingID)), "dbo.Changed") {
		t.Fatal("the mismatched read was shown")
	}
	paused.Release()
	view := receive(t, loading)
	if !contains(currentRows(view), "dbo.Changed") || contains(currentRows(view), "dbo.Orders") || view.Database.Names.Mark.Kind != api.MarkRead {
		t.Fatalf("the retry should publish the consistent state: %v %+v", currentRows(view), view.Database.Names.Mark)
	}
}

// C7b: an uncommitted ALTER makes catalog reads wait: either the state before
// or a visible timeout within the limit, never a hang. Here the lock timeout
// and the deadline are simulated; whether SQL Server's lock timeout covers
// catalog reads is for the live-server suite.
func TestC7b_LockTimeoutAndDeadlineAreVisible(t *testing.T) {
	t.Run("lock-timeout", func(t *testing.T) {
		f := newFixture(t, m.EnvDev)
		f.loadNames(f.profileID, f.billingID)
		f.catalog.FailNext("names", &m.Error{Kind: m.ErrLockTimeout, Code: 1222, Message: "Lock request time out period exceeded."})
		view := f.loadNames(f.profileID, f.billingID)
		databaseView := view.Database
		if databaseView.Availability != api.AvailBlocked || !strings.Contains(databaseView.Read.Reason, "timed out waiting for a lock") || !databaseView.Read.Allow {
			t.Fatalf("blocked with retry allowed expected: %+v", databaseView)
		}
		if databaseView.Names.Mark.Kind != api.MarkStale || len(currentRows(view)) == 0 {
			t.Fatalf("held names stay, marked stale: %+v", databaseView.Names)
		}
		// Retry: probe then read.
		view = f.loadNames(f.profileID, f.billingID)
		if view.Database.Availability != api.AvailOnline || view.Database.Names.Mark.Kind != api.MarkRead {
			t.Fatalf("retry should recover: %+v", view.Database)
		}
	})
	t.Run("deadline", func(t *testing.T) {
		e := newHarness(t)
		e.limits.CallTimeout = 80 * time.Millisecond
		e.restart()
		server := e.server("s")
		database := server.AddDB("Billing", "g1", "c1")
		database.AddTable("dbo", "T", fake.Col{Name: "a", Type: "int"})
		profileID := e.profile("p", server)
		e.connect(profileID)
		e.approve(profileID, m.EnvDev)
		databaseID := e.databaseID(profileID, "Billing")
		server.Pause("names:between-passes") // never released: a hang
		start := time.Now()
		view := e.loadNames(profileID, databaseID)
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("the read did not end within its limit: %s", elapsed)
		}
		if view.Database.Names.State != api.UnitFailed || !strings.Contains(view.Database.Names.Error, "no answer within") {
			t.Fatalf("a visible timeout expected: %+v", view.Database.Names)
		}
	})
}

// C7c: change and revert between the passes: may be accepted; shows read, never
// consistent; the details panel states the limit.
func TestC7c_ChangeAndRevertMayBeAcceptedWithStatedLimit(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	remove := f.catalog.Hook("names:between-passes", func() {
		f.catalog.Rename(f.orders, "Temp")
		f.catalog.Rename(f.orders, "Orders")
	})
	defer remove()
	view := f.loadNames(f.profileID, f.billingID)
	if view.Database.Names.Mark.Kind != api.MarkRead {
		t.Fatalf("expected the read mark (never a consistent mark): %+v", view.Database.Names.Mark)
	}
	details, err := f.core.Details(f.ctx, f.profileID, f.billingID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(details.Limits, " "), "unless a change was made and undone between the passes") {
		t.Fatalf("the limit must be stated: %v", details.Limits)
	}
}

// C7d: content changes between the passes while modify_date is equal: found.
func TestC7d_ContentChangeWithEqualModifyDateIsFound(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	var once atomic.Bool
	remove := f.catalog.Hook("detail:between-passes", func() {
		if once.CompareAndSwap(false, true) {
			// The fake never moves the modification hint for a column change.
			f.catalog.SetColumns(f.orders, fake.Col{Name: "Id", Type: "bigint"}, fake.Col{Name: "Added", Type: "int"})
		}
	})
	defer remove()
	before := countCalls(f.catalog, "detail")
	view := f.openObject(f.profileID, key)
	if countCalls(f.catalog, "detail")-before != 2 {
		t.Fatal("the difference between passes should have caused one retry")
	}
	if view.Detail == nil || len(view.Detail.Columns) != 2 || view.Detail.Columns[1].Name != "Added" {
		t.Fatalf("the consistent state should be shown: %+v", view.Detail)
	}
}

// C7e: change continuously: failed after three attempts; the previous unit
// stays, marked stale. Without a previous unit the read is failed and inconsistent.
func TestC7e_ContinuousChangeFailsAfterThreeAttempts(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	count := 0
	remove := f.catalog.Hook("names:between-passes", func() {
		count++
		f.catalog.Rename(f.orders, "Orders"+string(rune('A'+count)))
	})
	before := countCalls(f.catalog, "names")
	view := f.loadNames(f.profileID, f.billingID)
	if got := countCalls(f.catalog, "names") - before; got != 3 {
		t.Fatalf("three attempts expected, got %d", got)
	}
	if !contains(currentRows(view), "dbo.Orders") || view.Database.Names.State != api.UnitStale || view.Database.Names.Mark.Kind != api.MarkStale ||
		!strings.Contains(view.Database.Names.Error, "catalog changing, 3 attempts failed") {
		t.Fatalf("previous unit should stay, stale, with the reason: %v %+v", currentRows(view), view.Database.Names)
	}
	// Without a previous unit: Archive has never been read.
	remove()
	k := 0
	remove2 := f.catalog.Hook("names:between-passes@Archive", func() { k++; f.archive.AddTable("dbo", fmt.Sprintf("T%d", k)) })
	defer remove2()
	view = f.loadNames(f.profileID, f.archiveID)
	if view.Database.Names.State != api.UnitFailed || view.Database.Names.Mark.Kind != api.MarkInconsistent || len(view.Objects) != 0 {
		t.Fatalf("failed and inconsistent expected with nothing shown: %+v", view.Database.Names)
	}
}

// C9: a table with many indexes, keys, checks and foreign keys shows no
// repeated column or part.
func TestC9_ManyIndexesKeysChecksAndForeignKeys(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	var columns []fake.Col
	for i := 1; i <= 12; i++ {
		columns = append(columns, fake.Col{Name: fmt.Sprintf("C%d", i), Type: "int"})
	}
	wide := f.billing.AddTable("dbo", "Wide", columns...)
	f.catalog.AddIndex(wide, "PK_Wide", "CLUSTERED", true, true, []string{"C1"}, nil)
	for i := 2; i <= 10; i++ {
		f.catalog.AddIndex(wide, fmt.Sprintf("IX_Wide_%d", i), "NONCLUSTERED", false, false, []string{fmt.Sprintf("C%d", i), "C1"}, []string{fmt.Sprintf("C%d", i+1)})
	}
	for i := 1; i <= 5; i++ {
		f.catalog.AddCheck(wide, fmt.Sprintf("CK_Wide_%d", i), m.Definition{State: m.DefPresent, Text: fmt.Sprintf("([C%d]>(0))", i)})
		f.billing.AddFK(fmt.Sprintf("FK_Wide_%d", i), wide, []string{fmt.Sprintf("C%d", i)}, f.customers, []string{"Id"})
	}
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "Wide")

	view := f.openObject(f.profileID, key)
	sourceView, _ := f.core.Source(f.ctx, f.profileID, key)

	if view.Detail == nil || len(view.Detail.Indexes) != 10 || len(view.Detail.Checks) != 5 || len(view.ForeignKeys) != 5 {
		t.Fatalf("everything is read: %+v", view.Unit)
	}
	if strings.Join(columnNames(view), ",") != "C1,C2,C3,C4,C5,C6,C7,C8,C9,C10,C11,C12" {
		t.Fatalf("no repeated column: %v", columnNames(view))
	}
	for _, index := range view.Detail.Indexes {
		seen := map[string]bool{}
		for _, part := range index.Parts {
			if seen[part.Text] {
				t.Fatalf("index %s repeats part %s", index.Name, part.Text)
			}
			seen[part.Text] = true
		}
		if strings.Count(sourceView.Definition.Text, "["+index.Name+"]") != 1 {
			t.Fatalf("index %s appears once in the generated text:\n%s", index.Name, sourceView.Definition.Text)
		}
	}
}

// C13: trigger-only, default-only, index-only and foreign-key-only edits each
// appear after a refresh.
func TestC13_SmallEditsAppearAfterRefresh(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	orders := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	f.openObject(f.profileID, orders)

	f.catalog.AddTrigger(f.orders, "TR_Orders_Audit", "INSERT")
	if view := f.openObject(f.profileID, orders); len(view.Detail.Triggers) != 1 {
		t.Fatalf("a trigger-only edit appears: %+v", view.Detail.Triggers)
	}
	f.catalog.SetDefault(f.orders, "Total", m.Definition{State: m.DefPresent, Text: "((0))"})
	if view := f.openObject(f.profileID, orders); view.Detail.Columns[2].Default.Text != "((0))" {
		t.Fatalf("a default-only edit appears: %+v", view.Detail.Columns[2])
	}
	f.catalog.AddIndex(f.orders, "IX_Orders_Total", "NONCLUSTERED", false, false, []string{"Total"}, nil)
	if view := f.openObject(f.profileID, orders); len(view.Detail.Indexes) != 1 {
		t.Fatalf("an index-only edit appears: %+v", view.Detail.Indexes)
	}
	f.billing.DropFK(f.ordersToCustomers)
	f.loadNames(f.profileID, f.billingID)
	if view := f.heldObject(f.profileID, orders); len(view.ForeignKeys) != 0 {
		t.Fatalf("a foreign-key-only edit appears: %+v", view.ForeignKeys)
	}
}

// C14: a table listed with zero columns returned: failed read, never an empty table.
func TestC14_ZeroColumnsIsAFailedRead(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	f.catalog.SetZeroColumns(f.orders, true)
	view := f.openObject(f.profileID, key)
	if view.Detail != nil || view.Unit.State != api.UnitFailed || !strings.Contains(view.Unit.Error, "no columns") {
		t.Fatalf("failed read expected: %+v detail=%v", view.Unit, view.Detail)
	}
}

// C15: repeated index numbers on different tables, and a synonym, view and
// routine with similar names, do not collide.
func TestC15_RepeatedEngineIDsDoNotCollide(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.catalog.AddIndex(f.orders, "IX_Orders", "NONCLUSTERED", false, false, []string{"Total"}, nil)
	f.catalog.AddIndex(f.customers, "IX_Customers", "NONCLUSTERED", false, false, []string{"Id"}, nil)
	f.billing.AddObject(m.ClassView, "dbo", "OrdersView", fake.Col{Name: "Id", Type: "int"})
	f.billing.AddObject(m.ClassProcedure, "dbo", "OrdersProc")
	f.billing.AddObject(m.ClassSynonym, "dbo", "OrdersSyn")
	f.loadNames(f.profileID, f.billingID)

	orders := f.openObject(f.profileID, f.keyOf(f.profileID, f.billingID, "dbo", "Orders"))
	customers := f.openObject(f.profileID, f.keyOf(f.profileID, f.billingID, "dbo", "Customers"))

	a, b := orders.Detail.Indexes[0], customers.Detail.Indexes[0]
	if a.Key.ID != b.Key.ID || a.Key == b.Key || a.Name == b.Name {
		t.Fatalf("index 1 on two tables: same number, different keys and contents: %+v / %+v", a.Key, b.Key)
	}
	keys := map[m.ObjectKey]string{}
	for _, name := range []string{"Orders", "OrdersView", "OrdersProc", "OrdersSyn"} {
		key := f.keyOf(f.profileID, f.billingID, "dbo", name)
		if other, taken := keys[key]; taken {
			t.Fatalf("%s and %s share a key", name, other)
		}
		keys[key] = name
		if view := f.openObject(f.profileID, key); view.Detail == nil || view.Detail.Object.Name != name {
			t.Fatalf("%s opens as itself: %+v", name, view.Unit)
		}
	}
}
