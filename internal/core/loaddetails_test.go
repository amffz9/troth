package core

import (
	"fmt"
	"strings"
	"testing"

	"troth/internal/api"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

// "Read all details" (loaddetails.go). The fixture's Billing database has three
// tables; the tests add a view, which has a source of its own.

// newLoadFixture is a fixture with one view more and its names read.
func newLoadFixture(t *testing.T) *fixture {
	f := newFixture(t, readOnly)
	f.billing.AddObject(m.ClassView, "dbo", "OpenOrders", fake.Col{Name: "Id", Type: "int"})
	f.loadNames(f.profileID, f.billingID)
	return f
}

// loadDetails reads all details of Billing, as the menu does.
func (f *fixture) loadDetails() api.DetailsLoaded {
	f.t.Helper()
	loaded, err := f.core.LoadDetails(f.ctx, f.profileID, f.billingID)
	if err != nil {
		f.t.Error(err)
	}
	return loaded
}

// detailState is the state of the detail of one of Billing's objects.
func (f *fixture) detailState(name string) api.UnitState {
	f.t.Helper()
	return f.heldObject(f.profileID, f.keyOf(f.profileID, f.billingID, "dbo", name)).Unit.State
}

func (f *fixture) expectLoaded(got, want api.DetailsLoaded) {
	f.t.Helper()
	if got != want {
		f.t.Errorf("came to %+v, want %+v", got, want)
	}
}

func TestLoadDetailsReadsEveryDetailAndSource(t *testing.T) {
	f := newLoadFixture(t)

	loaded := f.loadDetails()

	f.expectLoaded(loaded, api.DetailsLoaded{Listed: 4, Read: 4})
	for _, name := range []string{"Orders", "Customers", "OrderLines", "OpenOrders"} {
		if state := f.detailState(name); state != api.UnitRead {
			t.Errorf("the detail of %s is %s", name, state)
		}
	}
	view := f.heldObject(f.profileID, f.keyOf(f.profileID, f.billingID, "dbo", "OpenOrders"))
	if view.Source == nil || view.Source.Unit.State != api.UnitRead {
		t.Errorf("the source of the view is not held: %+v", view.Source)
	}
	if sources := countCalls(f.catalog, "source"); sources != 1 {
		t.Errorf("%d sources were read; only the view has one of its own", sources)
	}
	if f.databaseView(f.profileID, f.billingID).DetailsLoad != nil {
		t.Error("the database still says that its details are being read")
	}
}

func TestLoadDetailsReadsTheNamesFirst(t *testing.T) {
	f := newFixture(t, readOnly)

	loaded := f.loadDetails()

	f.expectLoaded(loaded, api.DetailsLoaded{Listed: 3, Read: 3})
}

func TestLoadDetailsSkipsWhatIsHeldAndCurrent(t *testing.T) {
	f := newLoadFixture(t)
	f.openObject(f.profileID, f.keyOf(f.profileID, f.billingID, "dbo", "Orders"))
	f.catalog.ResetCalls()

	f.expectLoaded(f.loadDetails(), api.DetailsLoaded{Listed: 4, Read: 3, AlreadyHeld: 1})
	if details := countCalls(f.catalog, "detail"); details != 3 {
		t.Errorf("%d details were read, want 3", details)
	}

	f.catalog.ResetCalls()
	f.expectLoaded(f.loadDetails(), api.DetailsLoaded{Listed: 4, AlreadyHeld: 4})
	if calls := f.catalog.Calls(); len(calls) != 0 {
		t.Errorf("all was held, yet the server was asked: %v", calls)
	}
}

func TestLoadDetailsGoesOnAfterAFailure(t *testing.T) {
	f := newLoadFixture(t)
	f.catalog.FailNext("detail", &m.Error{Kind: m.ErrDeadline, Message: "no answer"})

	f.expectLoaded(f.loadDetails(), api.DetailsLoaded{Listed: 4, Read: 3, Failed: 1})
}

// A lock makes everything held of its database stale. The objects read before
// it are then read again, and the locked one is not tried twice.
func TestLoadDetailsReadsAgainWhatALockMadeStale(t *testing.T) {
	f := newLoadFixture(t)
	reads := 0
	f.catalog.Hook("detail:at-end", func() {
		reads++
		if reads == 2 {
			f.catalog.FailNext("detail", &m.Error{Kind: m.ErrLockTimeout, Message: "lock"})
		}
	})

	f.expectLoaded(f.loadDetails(), api.DetailsLoaded{Listed: 4, Read: 3, Failed: 1})

	current := 0
	for _, name := range []string{"Orders", "Customers", "OrderLines", "OpenOrders"} {
		if f.detailState(name) == api.UnitRead {
			current++
		}
	}
	if current != 3 {
		t.Errorf("%d details are current, want the 3 that could be read", current)
	}
}

func TestLoadDetailsCanBeStopped(t *testing.T) {
	f := newLoadFixture(t)
	f.openObject(f.profileID, f.keyOf(f.profileID, f.billingID, "dbo", "Orders"))
	paused := f.catalog.Pause("detail:at-end")
	finished := inBackground(f.loadDetails)
	waitReached(t, paused)

	// Meanwhile: the database says how far it is, and a second load is refused.
	progress := f.databaseView(f.profileID, f.billingID).DetailsLoad
	if progress == nil || progress.Listed != 4 || progress.Done > 1 {
		t.Errorf("the progress is %+v", progress)
	}
	if _, err := f.core.LoadDetails(f.ctx, f.profileID, f.billingID); err == nil || !strings.Contains(err.Error(), "already") {
		t.Errorf("a second load was answered with %v", err)
	}

	if err := f.core.StopLoadingDetails(f.ctx, f.profileID, f.billingID); err != nil {
		t.Fatal(err)
	}

	loaded := receive(t, finished)
	if !loaded.Stopped || loaded.Read != 0 || loaded.Failed != 0 || loaded.Reason != "" {
		t.Errorf("came to %+v", loaded)
	}
	if state := f.detailState("Orders"); state != api.UnitRead {
		t.Errorf("what was held before is %s", state)
	}
	// Expect: it can be started again, and a stop without a load does nothing.
	f.expectLoaded(f.loadDetails(), api.DetailsLoaded{Listed: 4, Read: 3, AlreadyHeld: 1})
	if err := f.core.StopLoadingDetails(f.ctx, f.profileID, f.billingID); err != nil {
		t.Error(err)
	}
}

func TestLoadDetailsReadsNothingWhereItMayNot(t *testing.T) {
	f := newLoadFixture(t)
	if err := f.core.Disconnect(f.ctx, f.profileID); err != nil {
		t.Fatal(err)
	}
	f.catalog.ResetCalls()

	loaded := f.loadDetails()

	if loaded.Read != 0 || loaded.Stopped || !strings.Contains(loaded.Reason, "Not connected") {
		t.Errorf("came to %+v", loaded)
	}
	if calls := f.catalog.Calls(); len(calls) != 0 {
		t.Errorf("the server was asked: %v", calls)
	}
}

func TestLoadDetailsEndsWhenTheConnectionDoes(t *testing.T) {
	f := newLoadFixture(t)
	paused := f.catalog.Pause("detail:at-end")
	finished := inBackground(f.loadDetails)
	waitReached(t, paused)

	if err := f.core.Disconnect(f.ctx, f.profileID); err != nil {
		t.Fatal(err)
	}
	paused.Release()

	loaded := receive(t, finished)
	if loaded.Read != 0 || loaded.Stopped || !strings.Contains(loaded.Reason, "Not connected") {
		t.Errorf("came to %+v", loaded)
	}
}

// The memory limit is for what was opened one by one. What the user had read
// all together stays, also when other objects are opened afterwards.
func TestLoadedDetailsAreNotEvicted(t *testing.T) {
	f := newLoadFixture(t)
	for i := range 3 {
		f.archive.AddTable("dbo", fmt.Sprintf("Old%d", i), fake.Col{Name: "Id", Type: "int"})
	}
	f.loadNames(f.profileID, f.archiveID)
	f.core.limits.MaxHeldUnits = 2

	f.expectLoaded(f.loadDetails(), api.DetailsLoaded{Listed: 4, Read: 4})
	for _, name := range []string{"Orders", "Old0", "Old1", "Old2"} {
		key := f.keyOf(f.profileID, f.archiveID, "dbo", name)
		f.openObject(f.profileID, key)
		f.core.CloseObject(f.ctx, f.profileID, key)
	}

	f.expectLoaded(f.loadDetails(), api.DetailsLoaded{Listed: 4, AlreadyHeld: 4})
	f.core.mu.Lock()
	defer f.core.mu.Unlock()
	if held := f.core.boundedUnitsLocked(); held > 2 {
		t.Errorf("%d units of the other database are held, limit 2", held)
	}
}
