package core

import (
	"strings"
	"testing"

	"troth/internal/api"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

// Section 6.2, one test per row, asserted on the API.

func TestDecisionRow1_IdentityChanged(t *testing.T) {
	f := newFixture(t, writable)
	f.loadNames(f.profileID, f.billingID)
	f.billing.Recreate("other-guid", "2026-12-16T00:00:00.000")
	f.connect(f.profileID)
	databaseView := f.databaseView(f.profileID, f.billingID)
	if databaseView.Show.Allow || databaseView.Read.Allow || databaseView.Search.Allow {
		t.Fatalf("row 1 refuses all three: %+v", databaseView)
	}
	if !strings.Contains(databaseView.Show.Reason, "history view") || !strings.Contains(databaseView.Read.Reason, "until you accept it") || !strings.Contains(databaseView.Search.Reason, "Excluded") {
		t.Fatalf("row 1 reasons: %+v", databaseView)
	}
	if view := f.heldNames(f.profileID, f.billingID); !view.History {
		t.Fatal("row 1: earlier data only in a labelled history view")
	}
}

func TestDecisionRow2_Unknown(t *testing.T) {
	e := newHarness(t)
	server := e.server("srv")
	database := server.AddDB("Shop", "g", "") // without a creation date its evidence is incomplete
	database.AddTable("dbo", "Secret", fake.Col{Name: "a", Type: "int"})
	profileID := e.profile("p", server)
	e.connect(profileID)
	databaseID := e.databaseID(profileID, "Shop")
	view := e.databaseView(profileID, databaseID)
	if view.Show.Allow || view.Read.Allow || view.Search.Allow || !strings.Contains(view.Show.Reason, "incomplete evidence") || !strings.Contains(view.Search.Reason, "Excluded") {
		t.Fatalf("row 2: %+v", view)
	}
	if names := e.loadNames(profileID, databaseID); len(names.Objects) != 0 || countCalls(server, "names") != 0 {
		t.Fatalf("nothing may be read from it: %+v", names.Objects)
	}
	if search := e.core.Search(e.ctx, "Secret", 0); len(search.Hits) != 0 || !strings.Contains(search.Coverage, "Shop (not known yet)") {
		t.Fatalf("search must leave it out and say so: %+v", search)
	}
}

func TestDecisionRow3_NotConnected(t *testing.T) {
	f := newFixture(t, writable)
	f.loadNames(f.profileID, f.billingID)
	if err := f.core.Disconnect(f.ctx, f.profileID); err != nil {
		t.Fatal(err)
	}
	databaseView := f.databaseView(f.profileID, f.billingID)
	if !databaseView.Show.Allow || databaseView.Read.Allow || !databaseView.Search.Allow || !strings.Contains(databaseView.Read.Reason, "Connect") {
		t.Fatalf("row 3: %+v", databaseView)
	}
	before := countCalls(f.catalog, "names")
	view := f.loadNames(f.profileID, f.billingID)
	if countCalls(f.catalog, "names") != before {
		t.Fatal("row 3: reading is refused")
	}
	if len(listedNames(view)) == 0 || view.Database.Names.Mark.Kind != api.MarkStale {
		t.Fatalf("row 3: held units, marked stale: %+v", view.Database.Names)
	}
	search := f.core.Search(f.ctx, "Orders", 0)
	if len(search.Hits) != 1 || search.Hits[0].Mark.Kind != api.MarkStale || !strings.Contains(search.Coverage, "stale") {
		t.Fatalf("row 3: held names, marked stale: %+v", search)
	}
}

func TestDecisionRow4_NotReady(t *testing.T) {
	f := newFixture(t, writable)
	legacy := f.catalog.AddDB("Legacy", "", "2026-11-01T00:00:00.000")
	legacy.AddTable("dbo", "Old", fake.Col{Name: "a", Type: "int"})
	f.refresh(f.profileID)
	lID := f.databaseID(f.profileID, "Legacy")
	f.loadNames(f.profileID, lID)
	legacy.SetState("RECOVERING")
	f.refresh(f.profileID)
	databaseView := f.databaseView(f.profileID, lID)
	if databaseView.Identity != api.Matching || databaseView.Availability != api.AvailNotReady || databaseView.EngineState != "RECOVERING" {
		t.Fatalf("row 4 state: %+v", databaseView)
	}
	if !databaseView.Show.Allow || !databaseView.Read.Allow || !strings.HasPrefix(databaseView.Read.Reason, "Retry only") || !strings.Contains(databaseView.Read.Reason, "RECOVERING") || !databaseView.Search.Allow {
		t.Fatalf("row 4 decisions: %+v", databaseView)
	}
	if f.databaseView(f.profileID, f.billingID).Availability != api.AvailOnline {
		t.Fatal("siblings keep working (F3)")
	}
	before := countCalls(f.catalog, "names")
	view := f.loadNames(f.profileID, lID) // the retry
	if countCalls(f.catalog, "names") != before || view.Database.Names.Mark.Kind != api.MarkStale || len(listedNames(view)) == 0 {
		t.Fatalf("still not ready: no read, held names stale: %+v", view.Database)
	}
	if !strings.Contains(view.Database.Read.Reason, "cannot be opened") {
		t.Fatalf("the retry shows the engine's message: %q", view.Database.Read.Reason)
	}
	legacy.SetState("ONLINE")
	view = f.loadNames(f.profileID, lID)
	if view.Database.Availability != api.AvailOnline || view.Database.Names.Mark.Kind != api.MarkRead {
		t.Fatalf("retry after recovery reads: %+v", view.Database)
	}
}

func TestDecisionRow5_CatalogBlocked(t *testing.T) {
	f := newFixture(t, writable)
	f.loadNames(f.profileID, f.billingID)
	f.catalog.FailNext("names", &m.Error{Kind: m.ErrLockTimeout, Message: "Lock request time out period exceeded.", Blocker: "57"})
	f.loadNames(f.profileID, f.billingID)
	databaseView := f.databaseView(f.profileID, f.billingID)
	if databaseView.Availability != api.AvailBlocked || !databaseView.Show.Allow || !databaseView.Read.Allow || !strings.HasPrefix(databaseView.Read.Reason, "Retry allowed") || !databaseView.Search.Allow {
		t.Fatalf("row 5: %+v", databaseView)
	}
	if !strings.Contains(databaseView.Read.Reason, "timed out waiting for a lock") || !strings.Contains(databaseView.Read.Reason, "session 57") {
		t.Fatalf("row 5 wording names the blocker only when reported: %q", databaseView.Read.Reason)
	}
}

func TestDecisionRow6_ConnectedAndOnline(t *testing.T) {
	f := newFixture(t, writable)
	f.loadNames(f.profileID, f.billingID)
	databaseView := f.databaseView(f.profileID, f.billingID)
	if !databaseView.Show.Allow || !databaseView.Read.Allow || !databaseView.Search.Allow || databaseView.Search.Reason == "" {
		t.Fatalf("row 6: %+v", databaseView)
	}
}

// The GUID is NULL while a database is not online. Its name and creation date
// still match, so what is wrong is the engine's state, in the engine's word.
func TestNotOnlineWithAKnownGUID(t *testing.T) {
	f := newFixture(t, writable)
	f.billing.SetState("RESTORING")
	f.refresh(f.profileID)
	databaseView := f.databaseView(f.profileID, f.billingID)
	if databaseView.Identity != api.Matching || databaseView.Availability != api.AvailNotReady || databaseView.EngineState != "RESTORING" || !strings.Contains(databaseView.Read.Reason, "RESTORING") {
		t.Fatalf("%+v", databaseView)
	}
}

// F9: blocked catalog and changed identity at once: identity wins on every screen.
func TestF9_BlockedAndChangedIdentityIdentityWins(t *testing.T) {
	f := newFixture(t, writable)
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	f.openObject(f.profileID, key)
	f.catalog.FailNext("names", &m.Error{Kind: m.ErrLockTimeout, Message: "Lock request time out period exceeded."})
	f.loadNames(f.profileID, f.billingID)
	if databaseView := f.databaseView(f.profileID, f.billingID); databaseView.Availability != api.AvailBlocked {
		t.Fatalf("setup: blocked expected, got %s", databaseView.Availability)
	}
	f.billing.Recreate("6f1d-new", "2026-12-16T00:00:00.000")
	f.refresh(f.profileID)
	databaseView := f.databaseView(f.profileID, f.billingID)
	if databaseView.Identity != api.Changed || databaseView.Availability != api.AvailBlocked {
		t.Fatalf("both facts are kept: %+v", databaseView)
	}
	for _, decision := range []api.Decision{databaseView.Show, databaseView.Read, databaseView.Search} {
		if decision.Allow || !strings.Contains(decision.Reason, "Different database") {
			t.Fatalf("identity must win: %+v", decision)
		}
	}
	if !f.connectionView(f.profileID).NeedsReview {
		t.Fatal("connection must ask for review")
	}
	if view := f.heldNames(f.profileID, f.billingID); !view.History || !strings.Contains(view.Database.Show.Reason, "Different database") {
		t.Fatal("names: history only, identity reason")
	}
	if objectView := f.heldObject(f.profileID, key); !objectView.History || objectView.Unit.Mark.Kind != api.MarkStale || !strings.Contains(strings.Join(objectView.Unit.Mark.Reasons, " "), "Different database") {
		t.Fatalf("object: history only with the identity reason: %+v", objectView.Unit)
	}
	search := f.core.Search(f.ctx, "Orders", 0)
	if len(search.Hits) != 0 || !strings.Contains(search.Coverage, "Billing (a different database)") {
		t.Fatalf("search: excluded and said so: %+v", search)
	}
	if view, _ := f.core.Source(f.ctx, f.profileID, key); view.Unit.Mark.Kind != api.MarkStale && view.Definition.State == m.DefPresent {
		t.Fatalf("source must not appear current: %+v", view)
	}
	if verifyView, _ := f.core.Verify(f.ctx, f.profileID, f.billingID); verifyView.Checks[0].Outcome != outNot {
		t.Fatal("verify must not run against a changed identity")
	}
}
