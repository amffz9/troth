package core

import (
	"strings"
	"testing"

	"troth/internal/api"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

// Tests named TestReviewN follow the sequence of events of finding N in the
// independent review of these packages.

// heldSource is the source view as held, without I/O.
func heldSource(t *testing.T, c *Core, profileID m.ProfileID, key m.ObjectKey) api.SourceView {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	profile, database, err := c.dbLocked(profileID, key.DB)
	if err != nil {
		t.Fatal(err)
	}
	return c.sourceViewLocked(profile, database, key)
}

// C19: restricted login; a visible table with a foreign key to a hidden one.
func TestC19_ForeignKeyToHiddenTable(t *testing.T) {
	f := newFixture(t, writable)
	f.billing.SetCoverage(m.CoverageUnproven)
	f.catalog.Hide(f.customers, true)
	f.connect(f.profileID)
	before := countCalls(f.catalog, "names")
	view := f.loadNames(f.profileID, f.billingID)
	if countCalls(f.catalog, "names")-before != 1 || strings.Contains(view.Database.Names.Error, "catalog changing") {
		t.Fatalf("the list loads on the first attempt: %+v", view.Database.Names)
	}
	if contains(listedNames(view), "dbo.Customers") {
		t.Fatal("hidden table listed")
	}
	key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	objectView := f.openObject(f.profileID, key)
	if len(objectView.ForeignKeys) != 1 || objectView.ForeignKeys[0].To.State != m.EndNotAccessible {
		t.Fatalf("end should be not accessible: %+v", objectView.ForeignKeys)
	}
	if objectView.Unit.Mark.Kind != api.MarkPartial || !strings.Contains(strings.Join(objectView.Unit.Mark.Reasons, " "), "a table this login cannot see") {
		t.Fatalf("partial with the reason expected: %+v", objectView.Unit.Mark)
	}
	if !strings.Contains(view.Database.Counts, "visible to this login") {
		t.Fatalf("counts must not claim totals: %q", view.Database.Counts)
	}
}

// With full coverage an end missing from the list means the read was
// inconsistent: it is read again (section 4.3).
func TestC19_FullCoverageMissingEndIsReadAgain(t *testing.T) {
	f := newFixture(t, writable)
	f.catalog.Hide(f.customers, true) // coverage stays full: impossible on a real server
	before := countCalls(f.catalog, "names")
	view := f.loadNames(f.profileID, f.billingID)
	if countCalls(f.catalog, "names")-before != 3 || view.Database.Names.Mark.Kind != api.MarkInconsistent {
		t.Fatalf("expected three attempts and an inconsistent failure: %+v", view.Database.Names)
	}
}

// C20: restricted login; revoke access to one referencing table, then refresh.
func TestC20_RevokedTableIsNoLongerListedNeverDropped(t *testing.T) {
	f := newFixture(t, writable)
	f.billing.SetCoverage(m.CoverageUnproven)
	f.connect(f.profileID)
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	if reason := f.openObject(f.profileID, key).ReferencedByWording; reason != "1 visible to this login" {
		t.Fatalf("wording: %q", reason)
	}
	lines := f.keyOf(f.profileID, f.billingID, "dbo", "OrderLines")
	f.openObject(f.profileID, lines)
	f.catalog.Hide(f.orderLines, true)
	view := f.loadNames(f.profileID, f.billingID)
	if rows := listedNames(view); contains(rows, "dbo.OrderLines") {
		t.Fatalf("the list still has the revoked table: %v", rows)
	}
	if state := f.heldObject(f.profileID, lines).Unit.State; state != api.UnitNoLongerListed {
		t.Fatalf("the open table is no longer listed, never dropped without full coverage; got %q", state)
	}
	if reason := f.heldObject(f.profileID, key).ReferencedByWording; reason != "0 visible to this login" {
		t.Fatalf("referenced by must claim only what is visible: %q", reason)
	}
}

// "Dropped" needs full coverage in both reads.
func TestDroppedNeedsFullCoverageInBothReads(t *testing.T) {
	f := newFixture(t, writable)
	f.billing.SetCoverage(m.CoverageUnproven)
	f.connect(f.profileID)
	f.loadNames(f.profileID, f.billingID) // unproven
	lines, customers := f.keyOf(f.profileID, f.billingID, "dbo", "OrderLines"), f.keyOf(f.profileID, f.billingID, "dbo", "Customers")
	f.openObject(f.profileID, lines)
	f.openObject(f.profileID, customers)
	f.billing.SetCoverage(m.CoverageFull)
	f.catalog.Drop(f.orderLines)
	f.loadNames(f.profileID, f.billingID) // full
	if state := f.heldObject(f.profileID, lines).Unit.State; state != api.UnitNoLongerListed {
		t.Fatalf("first read was not full: must be no longer listed, got %q", state)
	}
	f.catalog.Drop(f.customers)
	f.loadNames(f.profileID, f.billingID)
	if state := f.heldObject(f.profileID, customers).Unit.State; state != api.UnitDropped {
		t.Fatalf("both reads full: dropped expected, got %q", state)
	}
}

// Review 3 and 36: Under full coverage in both reads the object is dropped; its
// content may stay, marked dropped, and stays so on the next identical refresh.
func TestDroppedEvidenceSurvivesRefresh(t *testing.T) {
	f := newFixture(t, readOnly)
	f.loadNames(f.profileID, f.billingID)
	orders := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	f.openObject(f.profileID, orders)

	f.catalog.Drop(f.orders)
	f.loadNames(f.profileID, f.billingID)
	f.billing.SetCoverage(m.CoverageUnproven) // what is known already stays known
	second := f.loadNames(f.profileID, f.billingID)

	view := f.heldObject(f.profileID, orders)
	if view.Unit.State != api.UnitDropped || view.Detail == nil {
		t.Fatalf("dropped content stays, marked dropped: %+v detail=%v", view.Unit, view.Detail != nil)
	}
	if !strings.Contains(reasonsText(view.Unit.Mark), "Dropped") {
		t.Fatalf("the mark says dropped: %+v", view.Unit.Mark)
	}
	if rows := listedNames(second); contains(rows, "dbo.Orders") {
		t.Fatalf("the list still has the dropped table: %v", rows)
	}
}

// Review 3: A read that says "not found or not visible" withholds the held detail.
func TestNotFoundWithholdsHeldDetail(t *testing.T) {
	f := newFixture(t, readOnly)
	f.loadNames(f.profileID, f.billingID)
	orders := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	if view := f.openObject(f.profileID, orders); view.Detail == nil {
		t.Fatal("setup: the detail should be read")
	}

	f.catalog.Hide(f.orders, true)
	view := f.openObject(f.profileID, orders)

	if view.Detail != nil {
		t.Fatalf("held detail shown after the server said not found: %+v", view.Detail.Columns)
	}
	if view.Unit.State != api.UnitNoLongerListed || !strings.Contains(reasonsText(view.Unit.Mark), "Not found or not visible") {
		t.Fatalf("only the state and the reason are shown: %+v", view.Unit)
	}
}

// Review 3: A names refresh that no longer lists a shown object withholds its detail.
func TestNoLongerListedWithholdsHeldDetail(t *testing.T) {
	f := newFixture(t, readOnly)
	f.billing.SetCoverage(m.CoverageUnproven)
	f.loadNames(f.profileID, f.billingID)
	orders := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	f.openObject(f.profileID, orders)

	f.catalog.Hide(f.orders, true)
	f.loadNames(f.profileID, f.billingID)

	view := f.heldObject(f.profileID, orders)
	if view.Detail != nil || view.Unit.State != api.UnitNoLongerListed {
		t.Fatalf("no longer listed: content withheld, state shown: %+v detail=%v", view.Unit, view.Detail != nil)
	}
}

// Review 4: A source read without a detail is still checked against a new name list.
func TestSourceOnlyUnitFollowsNamesRefresh(t *testing.T) {
	f := newFixture(t, readOnly)
	view := f.billing.AddObject(m.ClassView, "dbo", "OpenOrders", fake.Col{Name: "Id", Type: "int"})
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "OpenOrders")
	if sourceView, err := f.core.Source(f.ctx, f.profileID, key); err != nil || sourceView.Unit.Mark.Kind != api.MarkRead {
		t.Fatalf("setup: source read: %v %+v", err, sourceView.Unit)
	}

	f.catalog.Rename(view, "ClosedOrders")
	f.loadNames(f.profileID, f.billingID)

	if mark := heldSource(t, f.core, f.profileID, key).Unit.Mark; mark.Kind == api.MarkRead {
		t.Fatalf("a renamed object's held source still reads as current: %+v", mark)
	}
}

// Review 5: An object view built on a stale name list says so, even when its detail is fresh.
func TestObjectViewCarriesStaleForeignKeys(t *testing.T) {
	f := newFixture(t, readOnly)
	f.loadNames(f.profileID, f.billingID)
	orders := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	f.openObject(f.profileID, orders)
	f.catalog.FailNext("names", &m.Error{Kind: m.ErrDeadline, Message: "no answer"})
	f.loadNames(f.profileID, f.billingID)

	view := f.openObject(f.profileID, orders)

	if view.Unit.Mark.Kind != api.MarkStale || !strings.Contains(reasonsText(view.Unit.Mark), "Names and foreign keys") {
		t.Fatalf("fresh detail with foreign keys from a failed refresh must be stale: %+v", view.Unit.Mark)
	}
}

// Review 31: What a name list is known to miss reaches the names view and search.
func TestPartialReasonsReachNamesAndSearch(t *testing.T) {
	f := newFixture(t, writable)
	f.billing.SetCoverage(m.CoverageUnproven)
	f.catalog.Hide(f.customers, true)

	view := f.loadNames(f.profileID, f.billingID)

	if view.Database.Names.Mark.Kind != api.MarkPartial || !strings.Contains(reasonsText(view.Database.Names.Mark), "not accessible") {
		t.Fatalf("an inaccessible foreign key target makes the names partial: %+v", view.Database.Names.Mark)
	}
	search := f.core.Search(f.ctx, "Orders", 0)
	if len(search.Hits) == 0 || search.Hits[0].Mark.Kind != api.MarkPartial || !strings.Contains(search.Coverage, "incomplete in: Billing") {
		t.Fatalf("search carries the same reasons: %+v", search)
	}
}

// Review 32: A tree row with a loaded detail still shows the name list's warning.
func TestRowMarkCarriesNamesWarning(t *testing.T) {
	f := newFixture(t, readOnly)
	f.loadNames(f.profileID, f.billingID)
	f.openObject(f.profileID, f.keyOf(f.profileID, f.billingID, "dbo", "Orders"))
	f.catalog.FailNext("names", &m.Error{Kind: m.ErrDeadline, Message: "no answer"})

	view := f.loadNames(f.profileID, f.billingID)

	for _, row := range view.Objects {
		if row.Object.Name == "Orders" && row.Mark.Kind != api.MarkStale {
			t.Fatalf("the row must carry the name list's warning: %+v", row.Mark)
		}
	}
}

// Review 35: Detail and source units together stay within the memory limit.
func TestEvictionCoversSources(t *testing.T) {
	f := newFixture(t, writable)
	for _, name := range []string{"V1", "V2", "V3"} {
		f.billing.AddObject(m.ClassView, "dbo", name, fake.Col{Name: "Id", Type: "int"})
	}
	f.loadNames(f.profileID, f.billingID)
	f.core.limits.MaxHeldUnits = 2

	for _, name := range []string{"V1", "V2", "V3"} {
		f.core.Source(f.ctx, f.profileID, f.keyOf(f.profileID, f.billingID, "dbo", name))
	}

	f.core.mu.Lock()
	held := 0
	for _, database := range f.core.profiles[f.profileID].databases {
		held += len(database.details) + len(database.sources)
	}
	f.core.mu.Unlock()
	if held > 2 {
		t.Fatalf("%d units held, limit 2", held)
	}
}

// A server that does not understand Troth's own read is mostly one of a
// version Troth is not written for, and the reason says so with the version.
func TestReadTheServerDoesNotUnderstandSaysSo(t *testing.T) {
	f := newFixture(t, readOnly)
	f.catalog.FailNext("names", &m.Error{Kind: m.ErrOther, Code: 207, Message: "Invalid column name 'is_sparse'."})

	failed := f.loadNames(f.profileID, f.billingID)

	reason := reasonsText(failed.Database.Names.Mark)
	for _, want := range []string{"Invalid column name", "did not understand a read that Troth wrote", "version 16.00.1000"} {
		if !strings.Contains(reason, want) {
			t.Errorf("the reason lacks %q: %s", want, reason)
		}
	}

	f.catalog.FailNext("names", &m.Error{Kind: m.ErrOther, Code: 229, Message: "The SELECT permission was denied."})
	if reason := reasonsText(f.loadNames(f.profileID, f.billingID).Database.Names.Mark); strings.Contains(reason, "did not understand") {
		t.Errorf("a denied permission is not a version problem: %s", reason)
	}
}
