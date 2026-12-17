package core

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

// newIntrospected is the usual fixture, with a view, on a core that reads every
// object after the names. Billing then has three tables and a view.
func newIntrospected(t *testing.T, environment m.Environment) *fixture {
	f := newFixture(t, environment)
	f.billing.AddObject(m.ClassView, "dbo", "vOrders", fake.Col{Name: "Id", Type: "bigint"})
	f.catalog.SetModified(f.orders, "2026-12-01T10:00:00.000")
	f.introspects, f.core.introspects = true, true
	return f
}

// progress is what the window is told about Billing.
func (f *fixture) progress() api.Introspection {
	return f.databaseView(f.profileID, f.billingID).Introspection
}

// introspected loads Billing's names and waits until everything was read.
func (f *fixture) introspected(t *testing.T) {
	t.Helper()
	f.loadNames(f.profileID, f.billingID)
	waitIdle(t, f.core)
}

// focusLater brings the window back to the front after an hour, and waits for
// whatever that reads.
func (f *fixture) focusLater() {
	f.clock.Advance(time.Hour)
	f.core.FocusGained(f.ctx)
	f.core.wg.Wait()
}

func requireProgress(t *testing.T, f *fixture, current, total, failed int) {
	t.Helper()
	if got := f.progress(); got.Running || got.Current != current || got.Total != total || got.Failed != failed {
		t.Fatalf("progress %+v, want %d of %d read and %d failed", got, current, total, failed)
	}
}

func (f *fixture) billingKey(name string) m.ObjectKey {
	return f.keyOf(f.profileID, f.billingID, "dbo", name)
}

func TestNamesAreFollowedByEveryObject(t *testing.T) {
	f := newIntrospected(t, m.EnvDev)

	view := f.loadNames(f.profileID, f.billingID)
	if !view.Database.Introspection.Running || view.Database.Introspection.Total != 4 {
		t.Errorf("the reply must say that the rest is being read: %+v", view.Database.Introspection)
	}
	waitIdle(t, f.core)

	requireProgress(t, f, 4, 4, 0)
	if details, sources := countCalls(f.catalog, "details"), countCalls(f.catalog, "sources"); details != 1 || sources != 1 {
		t.Errorf("%d detail reads and %d source reads, want one of each", details, sources)
	}
	orders := f.heldObject(f.profileID, f.billingKey("Orders"))
	if orders.Unit.Mark.Kind != api.MarkRead || len(orders.Detail.Columns) != 3 {
		t.Errorf("Orders: %+v", orders.Unit)
	}
	if source := f.heldObject(f.profileID, f.billingKey("vOrders")).Source; source == nil || source.Definition.State != m.DefPresent {
		t.Errorf("the view's source: %+v", source)
	}
}

func TestLargeDatabaseIsReadInBatches(t *testing.T) {
	f := newIntrospected(t, m.EnvDev)
	for i := 0; i < 2*m.MaxObjectsPerRead; i++ {
		f.billing.AddTable("dbo", fmt.Sprintf("T%d", i), fake.Col{Name: "Id", Type: "int"})
	}
	f.introspected(t)
	total := 2*m.MaxObjectsPerRead + 4
	requireProgress(t, f, total, total, 0)
	if details := countCalls(f.catalog, "details"); details != 3 {
		t.Errorf("%d detail reads, want 3", details)
	}
}

func TestLiveDatabaseIsIntrospectedOnlyForTheUser(t *testing.T) {
	f := newIntrospected(t, m.EnvLive)
	f.introspected(t)
	requireProgress(t, f, 4, 4, 0)

	f.catalog.ResetCalls()
	f.focusLater()
	if calls := f.catalog.Calls(); len(calls) != 0 {
		t.Errorf("a live database was read without being asked: %v", calls)
	}
}

// A user's refresh reads everything again. An automatic one reads what is
// missing, old, or modified since.
func TestWhatARefreshReadsAgain(t *testing.T) {
	f := newIntrospected(t, m.EnvDev)
	f.introspected(t)
	customersReadAt := *f.heldObject(f.profileID, f.billingKey("Customers")).Unit.Mark.At
	f.catalog.SetModified(f.orders, "2026-12-16T15:00:00.000")
	f.catalog.SetColumns(f.orders, fake.Col{Name: "Id", Type: "int"})

	f.focusLater()
	requireProgress(t, f, 4, 4, 0)
	if columns := f.heldObject(f.profileID, f.billingKey("Orders")).Detail.Columns; len(columns) != 1 {
		t.Errorf("a modified table was not read again: %d columns", len(columns))
	}
	if at := *f.heldObject(f.profileID, f.billingKey("Customers")).Unit.Mark.At; !at.Equal(customersReadAt) {
		t.Error("an automatic refresh read a table again that nothing suggests has changed")
	}

	f.introspected(t)
	if at := *f.heldObject(f.profileID, f.billingKey("Customers")).Unit.Mark.At; !at.After(customersReadAt) {
		t.Error("the user's refresh did not read everything again")
	}
}

// Until a modified object is read again, its held content does not look current.
func TestModifiedObjectLooksOld(t *testing.T) {
	f := newIntrospected(t, m.EnvDev)
	f.introspected(t)
	f.core.introspects = false
	f.catalog.SetModified(f.orders, "2026-12-16T15:00:00.000")
	f.core.loadNames(f.ctx, f.profileID, f.billingID, automatic, false, false)

	mark := f.heldObject(f.profileID, f.billingKey("Orders")).Unit.Mark
	if mark.Kind != api.MarkStale || !contains(mark.Reasons, modifiedSinceReason) {
		t.Errorf("mark %+v", mark)
	}
	requireProgress(t, f, 3, 4, 0)
}

func TestObjectThatChangesDuringABatchIsReadAgainAlone(t *testing.T) {
	f := newIntrospected(t, m.EnvDev)
	once := false
	remove := f.catalog.Hook("details:between-passes", func() {
		if !once {
			once = true
			f.catalog.SetColumns(f.orders, fake.Col{Name: "OnlyOne", Type: "int"})
		}
	})
	defer remove()
	f.introspected(t)

	requireProgress(t, f, 4, 4, 0)
	if alone := countCalls(f.catalog, "detail Billing"); alone != 1 {
		t.Errorf("%d single reads, want 1", alone)
	}
	if columns := f.heldObject(f.profileID, f.billingKey("Orders")).Detail.Columns; len(columns) != 1 || columns[0].Name != "OnlyOne" {
		t.Errorf("Orders has columns %+v", columns)
	}
}

func TestLockedObjectDoesNotKeepTheOthers(t *testing.T) {
	f := newIntrospected(t, m.EnvDev)
	f.catalog.SetLocked(f.orders, true)
	f.introspected(t)

	requireProgress(t, f, 3, 4, 1)
	orders := f.heldObject(f.profileID, f.billingKey("Orders"))
	if orders.Unit.State != api.UnitFailed || !strings.Contains(orders.Unit.Error, "Lock request time out") {
		t.Errorf("the locked table: %+v", orders.Unit)
	}
	if availability := f.databaseView(f.profileID, f.billingID).Availability; availability != api.AvailOnline {
		t.Errorf("one locked table made the database %s", availability)
	}

	f.catalog.SetLocked(f.orders, false)
	if err := f.core.Introspect(f.ctx, f.profileID, f.billingID); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, f.core)
	requireProgress(t, f, 4, 4, 0)
}

func TestDatabaseFullOfLocksIsGivenUp(t *testing.T) {
	f := newIntrospected(t, m.EnvDev)
	for i := 0; i < 2*m.MaxObjectsPerRead; i++ {
		f.catalog.SetLocked(f.billing.AddTable("dbo", fmt.Sprintf("T%d", i)), true)
	}
	f.introspected(t)
	if reads := countCalls(f.catalog, "details"); reads > 2*timeoutsPerIntrospection+2 {
		t.Errorf("%d reads before giving up", reads)
	}
	if got := f.progress(); got.Current == got.Total || !strings.Contains(got.Note, "timed out") {
		t.Errorf("progress %+v", got)
	}
}

func TestStoppingAndGoingOn(t *testing.T) {
	f := newIntrospected(t, m.EnvDev)
	paused := f.catalog.Pause("details:after-header")
	f.loadNames(f.profileID, f.billingID)
	waitReached(t, paused)
	if err := f.core.StopIntrospection(f.ctx, f.profileID, f.billingID); err != nil {
		t.Fatal(err)
	}
	if got := f.progress(); !got.Running || !got.Stopping {
		t.Errorf("while the last batch is read: %+v", got)
	}
	paused.Release()
	waitIdle(t, f.core)

	// The details of the batch stay; the view's source was not read.
	requireProgress(t, f, 3, 4, 0)
	if note := f.progress().Note; note != "Stopped." {
		t.Errorf("note %q", note)
	}
	f.focusLater()
	requireProgress(t, f, 3, 4, 0) // an automatic refresh respects the stop

	f.catalog.ResetCalls()
	if err := f.core.Introspect(f.ctx, f.profileID, f.billingID); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, f.core)
	requireProgress(t, f, 4, 4, 0)
	if details := countCalls(f.catalog, "detail"); details != 0 {
		t.Error("going on read again what was held")
	}
}

func TestOpeningAnObjectJoinsItsBatch(t *testing.T) {
	f := newIntrospected(t, m.EnvDev)
	paused := f.catalog.Pause("details:between-passes")
	f.loadNames(f.profileID, f.billingID)
	waitReached(t, paused)
	orders := f.billingKey("Orders")
	opening := inBackground(func() api.ObjectView { return f.openObject(f.profileID, orders) })
	waitUntil(t, "the window shows the object as loading", func() bool {
		return f.heldObject(f.profileID, orders).Unit.State == api.UnitLoading
	})
	paused.Release()

	if view := receive(t, opening); view.Unit.Mark.Kind != api.MarkRead || len(view.Detail.Columns) != 3 {
		t.Errorf("opened: %+v", view.Unit)
	}
	waitIdle(t, f.core)
	if alone := countCalls(f.catalog, "detail Billing"); alone != 0 {
		t.Error("the object was read a second time on its own")
	}
}

func TestClosingAnObjectDoesNotLeaveAHole(t *testing.T) {
	f := newIntrospected(t, m.EnvDev)
	paused := f.catalog.Pause("details:between-passes")
	f.loadNames(f.profileID, f.billingID)
	waitReached(t, paused)
	f.core.CloseObject(f.ctx, f.profileID, f.billingKey("Orders"))
	paused.Release()
	waitIdle(t, f.core)
	requireProgress(t, f, 4, 4, 0)
}

func TestConnectionLostDuringABatch(t *testing.T) {
	f := newIntrospected(t, m.EnvDev)
	paused := f.catalog.Pause("details:between-passes")
	f.loadNames(f.profileID, f.billingID)
	waitReached(t, paused)
	f.catalog.SetOpenError(&m.Error{Kind: m.ErrUnreachable, Message: "connection refused"})
	f.catalog.Cut()
	waitIdle(t, f.core)

	got := f.progress()
	if got.Running || got.Current != 0 || got.Note == "" {
		t.Errorf("progress %+v", got)
	}
	if mark := f.heldNames(f.profileID, f.billingID).Database.Names.Mark; mark.Kind == api.MarkRead {
		t.Errorf("the names still look current: %+v", mark)
	}
}

func TestDisconnectingEndsTheRun(t *testing.T) {
	f := newIntrospected(t, m.EnvDev)
	paused := f.catalog.Pause("details:between-passes")
	f.loadNames(f.profileID, f.billingID)
	waitReached(t, paused)
	if err := f.core.Disconnect(f.ctx, f.profileID); err != nil {
		t.Fatal(err)
	}
	f.connect(f.profileID)
	waitIdle(t, f.core)
	if got := f.progress(); got.Running || got.Current != 0 {
		t.Errorf("a run went on over another connection: %+v", got)
	}
}

// Another database appears behind the name while a batch is being read.
func TestReplacedDatabaseAttachesNothing(t *testing.T) {
	f := newIntrospected(t, m.EnvDev)
	paused := f.catalog.Pause("details:between-passes")
	f.loadNames(f.profileID, f.billingID)
	waitReached(t, paused)
	f.replaceBilling()
	paused.Release()
	waitIdle(t, f.core)

	if identity := f.databaseView(f.profileID, f.billingID).Identity; identity != api.Changed {
		t.Errorf("identity %s, want changed", identity)
	}
	f.core.mu.Lock()
	defer f.core.mu.Unlock()
	for key, unit := range f.core.profiles[f.profileID].databases[f.billingID].details {
		if unit.hasData {
			t.Errorf("a detail of the other database was attached to %v", key)
		}
	}
}

// Objects moved or dropped after the names were read are not shown as read.
func TestObjectsThatMovedSinceTheNames(t *testing.T) {
	f := newIntrospected(t, m.EnvDev)
	paused := f.catalog.Pause("details:after-header")
	f.loadNames(f.profileID, f.billingID)
	waitReached(t, paused)
	orders, customers := f.billingKey("Orders"), f.billingKey("Customers")
	f.catalog.Move(f.orders, "sales")
	f.catalog.Drop(f.customers)
	paused.Release()
	waitIdle(t, f.core)

	if unit := f.heldObject(f.profileID, orders).Unit; unit.Mark.Kind == api.MarkRead || !strings.Contains(unit.Error, "Moved or renamed") {
		t.Errorf("the moved table: %+v", unit)
	}
	if unit := f.heldObject(f.profileID, customers).Unit; unit.State != api.UnitNoLongerListed {
		t.Errorf("the dropped table: %+v", unit)
	}
	if got := f.progress(); got.Current != 2 {
		t.Errorf("progress %+v, want the two others", got)
	}
}

func TestMemoryLimitIsSaid(t *testing.T) {
	f := newIntrospected(t, m.EnvDev)
	f.core.limits.MaxHeldUnits = 2
	f.introspected(t)
	if got := f.progress(); got.Current != 2 || !strings.Contains(got.Note, "at most 2") {
		t.Errorf("progress %+v", got)
	}
}

// A second refresh takes over from the run in progress and finishes the job.
func TestRefreshDuringARun(t *testing.T) {
	f := newIntrospected(t, m.EnvDev)
	paused := f.catalog.Pause("details:between-passes")
	f.loadNames(f.profileID, f.billingID)
	waitReached(t, paused)
	f.billing.AddTable("dbo", "Added", fake.Col{Name: "Id", Type: "int"})
	f.loadNames(f.profileID, f.billingID)
	paused.Release()
	waitIdle(t, f.core)
	requireProgress(t, f, 5, 5, 0)
}

func TestVerifyReadsHeldObjectsTogether(t *testing.T) {
	f := newIntrospected(t, m.EnvDev)
	f.introspected(t)
	f.catalog.SetColumns(f.orders, fake.Col{Name: "Changed", Type: "int"})
	f.catalog.ResetCalls()
	view, err := f.core.Verify(f.ctx, f.profileID, f.billingID)
	if err != nil || view.Checks[checkV5].Outcome != outDiffers {
		t.Fatalf("V5: %+v, %v", view.Checks[checkV5], err)
	}
	if details, sources := countCalls(f.catalog, "detail"), countCalls(f.catalog, "source"); details != 1 || sources != 1 {
		t.Errorf("%d detail reads and %d source reads, want one of each", details, sources)
	}
	requireProgress(t, f, 3, 4, 0) // what Verify found different no longer counts as read
}

// The window hears about a batch once, not once per object.
func TestABatchSendsOneEvent(t *testing.T) {
	f := newIntrospected(t, m.EnvDev)
	for i := 0; i < 100; i++ {
		f.billing.AddTable("dbo", fmt.Sprintf("T%d", i))
	}
	events := make(chan api.Event, 1000)
	defer f.core.Subscribe(func(event api.Event) { events <- event })()
	f.introspected(t)
	if count := len(events); count > 10 {
		t.Errorf("%d events for 104 objects", count)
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
