package core

import (
	"strings"
	"testing"

	"troth/internal/api"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

// An object is listed once, in the database it is in, and a list says nothing
// about objects it does not have.

func TestRecreatedTableIsListedOnce(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	table := f.orders

	for range 3 {
		f.catalog.Drop(table)
		table = f.billing.AddTable("dbo", "Orders", fake.Col{Name: "Id", Type: "int"})
		view := f.loadNames(f.profileID, f.billingID)

		if rows := listedNames(view); occurrences(rows, "dbo.Orders") != 1 {
			t.Fatalf("dbo.Orders must be listed once: %v", rows)
		}
	}
}

// A table that was hidden for a while, and was then dropped, says nothing about
// a list read since with full access.
func TestListIsCompleteAgainOnceAccessIsBack(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	f.billing.SetCoverage(m.CoverageUnproven)
	f.catalog.Hide(f.orderLines, true)
	f.loadNames(f.profileID, f.billingID)
	f.catalog.Drop(f.orderLines)
	f.billing.SetCoverage(m.CoverageFull)

	view := f.loadNames(f.profileID, f.billingID)

	if mark := view.Database.Names.Mark; mark.Kind != api.MarkRead {
		t.Errorf("a complete list is still marked %s: %v", mark.Kind, mark.Reasons)
	}
}

func TestTwoObjectsWithOneNameAreRefused(t *testing.T) {
	ref := m.DatabaseRef{ID: "d1", Name: "HR"}
	schema := m.Schema{Key: m.ObjectKey{DB: ref.ID, Class: m.ClassSchema, ID: "1"}, Name: "dbo"}
	object := func(class m.Class, id, parent, name string) m.Object {
		return m.Object{Key: m.ObjectKey{DB: ref.ID, Class: class, ID: id, Parent: parent}, Schema: "dbo", Name: name}
	}
	check := func(objects ...m.Object) error {
		_, _, err := validateNames(m.NamesAndEdges{Schemas: []m.Schema{schema}, Objects: objects}, ref, m.CoverageFull, "names")
		return err
	}

	if err := check(object(m.ClassTable, "7", "", "People"), object(m.ClassTable, "8", "", "People")); err == nil {
		t.Error("two tables named dbo.People were accepted")
	}
	// Some servers decide by case, and some name constraints per table.
	if err := check(object(m.ClassTable, "7", "", "People"), object(m.ClassTable, "8", "", "PEOPLE")); err != nil {
		t.Errorf("names that differ in case: %v", err)
	}
	if err := check(object(m.ClassConstraint, "9", "7", "CK"), object(m.ClassConstraint, "10", "8", "CK")); err != nil {
		t.Errorf("constraints of two tables: %v", err)
	}
}

// Not every change moves an object's modification date. A list that shows other
// columns than an open table does is proof enough that the table's page is old.
func TestChangedColumnsMakeAnOpenTableLookOld(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	f.openObject(f.profileID, f.billingKey("Orders"))
	f.loadNames(f.profileID, f.billingID)
	if mark := f.heldObject(f.profileID, f.billingKey("Orders")).Unit.Mark; mark.Kind != api.MarkRead {
		t.Fatalf("setup: nothing changed, but the table is marked %+v", mark)
	}
	f.catalog.SetColumns(f.orders, fake.Col{Name: "Id", Type: "bigint"})

	f.core.loadNames(f.ctx, f.profileID, f.billingID, automatic, false, false)

	if mark := f.heldObject(f.profileID, f.billingKey("Orders")).Unit.Mark; mark.Kind != api.MarkStale {
		t.Errorf("the open table still looks current: %+v", mark)
	}
}

// The dot in [a.b].[c] is part of the schema's name, in [a].[b.c] of the object's.
func TestDiffNamesTellsDotsInNamesApart(t *testing.T) {
	key := m.ObjectKey{Class: m.ClassTable, ID: "1"}
	held := m.NamesAndEdges{Objects: []m.Object{{Key: key, Schema: "a.b", Name: "c"}}}
	fresh := m.NamesAndEdges{Objects: []m.Object{{Key: key, Schema: "a", Name: "b.c"}}}

	if differences := diffNames(held, fresh); len(differences) != 1 || !strings.Contains(differences[0], "[a.b].[c]") {
		t.Errorf("the rename was not reported: %q", differences)
	}
}

// The window fetches the connection list and the name lists one by one. The
// generation tells it that a list it still holds is of an earlier database.
func TestAReplacedDatabaseHasAnotherGeneration(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	before := f.loadNames(f.profileID, f.billingID)
	if again := f.loadNames(f.profileID, f.billingID); again.Database.Generation != before.Database.Generation {
		t.Fatal("setup: a refresh of the same database is the same generation")
	}
	f.billing.Recreate("another-guid", "2026-12-16T09:00:00.000")
	f.refresh(f.profileID)
	f.accept(f.profileID, "Billing")

	if listed := f.databaseView(f.profileID, f.billingID); listed.Generation == before.Database.Generation {
		t.Error("the list read from the earlier database cannot be told from one of the new")
	}
}
