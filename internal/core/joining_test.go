package core

import (
	"strings"
	"testing"

	"troth/internal/api"
	m "troth/internal/model"
)

// Evidence that arrives by a side road: with a failed read, in Verify, or as a
// narrower view of the catalog. Whatever brings it, nothing held may go on
// looking current. These were found by reviewing how the parts join.

// replaceBilling puts another, empty database behind the approved name and
// leaves the core to find out.
func (f *fixture) replaceBilling() {
	f.billing.Recreate("6f1d0000-0000-0000-0000-0000000000ff", "2026-12-15T08:00:00.000")
}

func requireNothingLooksCurrent(t *testing.T, f *fixture, customers m.ObjectKey) {
	t.Helper()
	if mark := f.heldNames(f.profileID, f.billingID).Database.Names.Mark; mark.Kind == api.MarkRead {
		t.Errorf("the names still look current: %+v", mark)
	}
	if mark := f.heldObject(f.profileID, customers).Unit.Mark; mark.Kind == api.MarkRead {
		t.Errorf("a table read earlier still looks current: %+v", mark)
	}
}

func TestFailedReadStillShowsWhichDatabaseAnswered(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	orders, customers := f.keyOf(f.profileID, f.billingID, "dbo", "Orders"), f.keyOf(f.profileID, f.billingID, "dbo", "Customers")
	f.openObject(f.profileID, customers)
	f.replaceBilling()

	f.openObject(f.profileID, orders) // not found, by the other database

	if identity := f.databaseView(f.profileID, f.billingID).Identity; identity != api.Changed {
		t.Errorf("identity %s, want changed", identity)
	}
	requireNothingLooksCurrent(t, f, customers)
}

func TestVerifyThatFindsAnotherDatabaseActsOnIt(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	customers := f.keyOf(f.profileID, f.billingID, "dbo", "Customers")
	f.openObject(f.profileID, customers)
	f.replaceBilling()

	view, err := f.core.Verify(f.ctx, f.profileID, f.billingID)

	if err != nil || view.Checks[checkV6].Outcome != outDiffers {
		t.Fatalf("V6 must differ: %+v, %v", view.Checks[checkV6], err)
	}
	if identity := f.databaseView(f.profileID, f.billingID).Identity; identity != api.Changed {
		t.Errorf("identity %s, want changed", identity)
	}
	requireNothingLooksCurrent(t, f, customers)
}

func TestVerifyThatMeetsAnotherCertificateActsOnIt(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	customers := f.keyOf(f.profileID, f.billingID, "dbo", "Customers")
	f.openObject(f.profileID, customers)
	f.catalog.SetCert("another-certificate")

	if _, err := f.core.Verify(f.ctx, f.profileID, f.billingID); err != nil {
		t.Fatal(err)
	}

	requireNothingLooksCurrent(t, f, customers)
}

func TestNarrowerVisibilityMakesEarlierReadsStale(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	customers := f.keyOf(f.profileID, f.billingID, "dbo", "Customers")
	f.openObject(f.profileID, customers)
	f.catalog.SetSysadmin(false)
	f.billing.SetCoverage(m.CoverageUnproven)

	if _, err := f.core.RefreshServer(f.ctx, f.profileID); err != nil {
		t.Fatal(err)
	}

	requireNothingLooksCurrent(t, f, customers)
	if reasons := reasonsText(f.heldObject(f.profileID, customers).Unit.Mark); !strings.Contains(reasons, "see less") {
		t.Errorf("the reason does not say why: %s", reasons)
	}
}

// The window shows the source the core holds, so what the core learns about the
// database applies to the source as it does to the structure.
func TestHeldSourceFollowsItsDatabase(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	view := f.billing.AddObject(m.ClassView, "dbo", "V")
	f.catalog.SetDefinition(view, m.Definition{State: m.DefPresent, Text: "CREATE VIEW dbo.V AS SELECT 1 AS a"})
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "V")
	f.openObject(f.profileID, key)
	if held := f.heldObject(f.profileID, key).Source; held != nil {
		t.Fatalf("a source that was never read is held: %+v", held)
	}

	if _, err := f.core.Source(f.ctx, f.profileID, key); err != nil {
		t.Fatal(err)
	}
	held := f.heldObject(f.profileID, key).Source
	if held == nil || held.Unit.Mark.Kind != api.MarkRead || !strings.Contains(held.Definition.Text, "CREATE VIEW") {
		t.Fatalf("the source just read: %+v", held)
	}

	f.replaceBilling()
	if _, err := f.core.RefreshServer(f.ctx, f.profileID); err != nil {
		t.Fatal(err)
	}
	if held := f.heldObject(f.profileID, key).Source; held == nil || held.Unit.Mark.Kind != api.MarkStale {
		t.Fatalf("the source of the replaced database must be stale: %+v", held)
	}

	f.approve(f.profileID, m.EnvDev, "Billing")
	if held := f.heldObject(f.profileID, key).Source; held != nil {
		t.Fatalf("the replaced database's source is shown under the new approval: %+v", held)
	}
}

// DDL is generated from the detail, so it is there as soon as the detail is.
func TestHeldSourceOfATableIsItsGeneratedDDL(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	if view := f.openObject(f.profileID, key); view.Source == nil || !view.Source.Generated || !strings.Contains(view.Source.Definition.Text, "CREATE TABLE") {
		t.Fatalf("no generated DDL with the detail: %+v", view.Source)
	}
	if err := f.core.Disconnect(f.ctx, f.profileID); err != nil {
		t.Fatal(err)
	}
	if source := f.heldObject(f.profileID, key).Source; source == nil || source.Unit.Mark.Kind != api.MarkStale {
		t.Fatalf("DDL of a disconnected database must be stale: %+v", source)
	}
}

// The window shows the held view, not the reply to the read, so whatever the
// user must know about a failed read has to be held too.
func TestHeldViewSaysWhyAReadGaveNothing(t *testing.T) {
	t.Run("the object moved on a live database", func(t *testing.T) {
		f := newFixture(t, m.EnvLive)
		f.loadNames(f.profileID, f.billingID)
		key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
		f.catalog.Move(f.orders, "sales")
		f.openObject(f.profileID, key)
		if held := f.heldObject(f.profileID, key).Unit.Error; !strings.Contains(held, "not re-read automatically") {
			t.Errorf("the held view does not say that the names were left alone: %q", held)
		}
	})
	t.Run("the object is not listed", func(t *testing.T) {
		f := newFixture(t, m.EnvLive)
		f.loadNames(f.profileID, f.billingID)
		key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
		key.ID = "999999"
		if held := f.heldObject(f.profileID, key).Unit.Error; held != notInNameList {
			t.Errorf("the held view gives no reason: %q", held)
		}
	})
}
