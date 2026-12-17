package core

import (
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

// One read brings the names of a database with the outline of every object.
// Nothing else is read until somebody opens an object.

func (f *fixture) billingKey(name string) m.ObjectKey {
	return f.keyOf(f.profileID, f.billingID, "dbo", name)
}

// outline returns what the name list says of an object of Billing.
func (f *fixture) outline(name string) m.Outline {
	key := f.billingKey(name)
	f.core.mu.Lock()
	defer f.core.mu.Unlock()
	return f.core.profiles[f.profileID].databases[f.billingID].names.names.Outlines[key]
}

func TestNamesBringEveryOutlineInOneRead(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.catalog.ResetCalls()

	f.loadNames(f.profileID, f.billingID)
	waitIdle(t, f.core)

	if columns := f.outline("Orders").Columns; len(columns) != 3 || columns[0].Name != "Id" {
		t.Errorf("columns of Orders: %+v", columns)
	}
	if calls := f.catalog.Calls(); len(calls) != 1 {
		t.Errorf("calls %v, want the one names read", calls)
	}
}

func TestOutlineOfAnUnlistedObjectIsRefused(t *testing.T) {
	ref := m.DatabaseRef{ID: "d1", Name: "HR"}
	schema := m.Schema{Key: m.ObjectKey{DB: ref.ID, Class: m.ClassSchema, ID: "1"}, Name: "dbo"}
	table := m.Object{Key: m.ObjectKey{DB: ref.ID, Class: m.ClassTable, ID: "7"}, Schema: "dbo", Name: "People"}
	names := m.NamesAndEdges{Schemas: []m.Schema{schema}, Objects: []m.Object{table}}
	outline := m.Outline{Columns: []m.OutlineColumn{{Name: "Id", Type: "int"}}}

	names.Outlines = map[m.ObjectKey]m.Outline{table.Key: outline}
	if _, _, err := validateNames(names, ref, m.CoverageFull, "names"); err != nil {
		t.Fatalf("the table's own outline was refused: %v", err)
	}
	// The same id, in another database.
	elsewhere := table.Key
	elsewhere.DB = "d2"
	names.Outlines = map[m.ObjectKey]m.Outline{elsewhere: outline}
	if _, _, err := validateNames(names, ref, m.CoverageFull, "names"); err == nil {
		t.Error("columns of another database's table were accepted")
	}
}

// Until a modified object is read again, its held content does not look current.
func TestModifiedObjectLooksOld(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.catalog.SetModified(f.orders, beforeChange)
	f.loadNames(f.profileID, f.billingID)
	f.openObject(f.profileID, f.billingKey("Orders"))
	f.catalog.SetModified(f.orders, afterChange)

	f.core.loadNames(f.ctx, f.profileID, f.billingID, automatic, false, false)

	mark := f.heldObject(f.profileID, f.billingKey("Orders")).Unit.Mark
	if mark.Kind != api.MarkStale || !contains(mark.Reasons, modifiedSinceReason) {
		t.Errorf("mark %+v", mark)
	}
}

func TestSearchFindsColumnsAfterNames(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.billing.AddTable("dbo", "CustomerIdMap", fake.Col{Name: "Id", Type: "int"})
	f.loadNames(f.profileID, f.billingID)

	hits := f.core.Search(f.ctx, "customerid", 10).Hits

	if len(hits) != 2 || hits[0].Object.Name != "CustomerIdMap" || hits[0].Column != nil {
		t.Fatalf("hits %+v", hits)
	}
	if hits[1].Object.Name != "Orders" || hits[1].Column == nil || hits[1].Column.Name != "CustomerId" {
		t.Errorf("the column: %+v", hits[1])
	}
}

// The best match comes first and is never cut off by the limit, whichever
// database it is in.
func TestSearchPutsTheBestMatchFirst(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.billing.AddTable("dbo", "AllOrders", fake.Col{Name: "Id", Type: "int"})
	f.billing.AddTable("dbo", "OrdersOld", fake.Col{Name: "Orders", Type: "int"})
	f.loadNames(f.profileID, f.billingID)

	names := func(query string, limit int) (found []string) {
		for _, hit := range f.core.Search(f.ctx, query, limit).Hits {
			name := hit.Object.Name
			if hit.Column != nil {
				name += "." + hit.Column.Name
			}
			found = append(found, name)
		}
		return found
	}
	if got := strings.Join(names("orders", 0), " "); got != "Orders OrdersOld AllOrders OrdersOld.Orders" {
		t.Errorf("order: %s", got)
	}
	if got := strings.Join(names("dbo.orders", 1), " "); got != "Orders" {
		t.Errorf("with a limit of one: %s", got)
	}
}

// Verify compares the columns of every table, also of those nobody opened.
func TestVerifyChecksTheColumnsOfUnopenedTables(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	f.catalog.SetColumns(f.orders, fake.Col{Name: "Changed", Type: "int"})

	view, err := f.core.Verify(f.ctx, f.profileID, f.billingID)
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range []int{checkV4, checkV5} {
		if result := view.Checks[check]; result.Outcome != outDiffers || !strings.Contains(strings.Join(result.Findings, " "), "dbo.Orders") {
			t.Errorf("check %d: %+v", check, result)
		}
	}
	if mark := f.heldNames(f.profileID, f.billingID).Database.Names.Mark; mark.Kind == api.MarkRead {
		t.Errorf("the list still looks current: %+v", mark)
	}
}

// A procedure that lost its last parameter, or a table its last index, is still
// listed, but no longer has that part of its outline, or none at all.
func TestDiffNamesNoticesAnOutlineThatIsGone(t *testing.T) {
	procedure := m.Object{Key: m.ObjectKey{Class: m.ClassProcedure, ID: "1"}, Schema: "dbo", Name: "Recalculate"}
	table := m.Object{Key: m.ObjectKey{Class: m.ClassTable, ID: "2"}, Schema: "dbo", Name: "Orders"}
	columns := []m.OutlineColumn{{Name: "Id", Type: "int"}}
	held := m.NamesAndEdges{Objects: []m.Object{procedure, table}, Outlines: map[m.ObjectKey]m.Outline{
		procedure.Key: {Parameters: []m.Parameter{{Name: "@From", Type: "date"}}},
		table.Key:     {Columns: columns, Keys: []m.OutlineKey{{Name: "IX_Id", Columns: []string{"Id"}}}},
	}}
	fresh := m.NamesAndEdges{Objects: held.Objects, Outlines: map[m.ObjectKey]m.Outline{table.Key: {Columns: columns}}}

	differences := diffNames(held, fresh)

	if len(differences) != 2 || !strings.Contains(differences[0], "dbo.Orders") || !strings.Contains(differences[1], "dbo.Recalculate") {
		t.Errorf("want the procedure and the table: %q", differences)
	}

	// An object that is gone is reported as gone, and not a second time.
	fresh.Objects = []m.Object{table}
	if differences := diffNames(held, fresh); len(differences) != 2 {
		t.Errorf("want one difference for each: %q", differences)
	}
}

func TestVerifyReadsHeldObjectsTogether(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	for _, name := range []string{"Orders", "Customers"} {
		f.openObject(f.profileID, f.billingKey(name))
	}
	f.catalog.ResetCalls()
	if _, err := f.core.Verify(f.ctx, f.profileID, f.billingID); err != nil {
		t.Fatal(err)
	}
	if details := countCalls(f.catalog, "detail"); details != 1 {
		t.Errorf("%d detail reads for two tables, want one", details)
	}
}

// waitUntil waits for something that happens on another goroutine.
func waitUntil(t *testing.T, what string, happened func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if happened() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}
