package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

// P1: two refreshes; the older finishes last and changes nothing.
func TestP1_OlderRefreshFinishingLastChangesNothing(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)

	paused := f.catalog.Pause("names:before-trailer")
	older := inBackground(func() api.NamesView { return f.loadNames(f.profileID, f.billingID) })
	waitReached(t, paused) // the older read has both passes: it saw dbo.Orders
	f.catalog.Rename(f.orders, "Orders2")
	newer := f.loadNames(f.profileID, f.billingID)
	if !contains(currentRows(newer), "dbo.Orders2") {
		t.Fatalf("newer refresh should show Orders2: %v", currentRows(newer))
	}
	paused.Release()
	receive(t, older)
	view := f.heldNames(f.profileID, f.billingID)
	if contains(currentRows(view), "dbo.Orders") || !contains(currentRows(view), "dbo.Orders2") {
		t.Fatalf("the older read changed what is shown: %v", currentRows(view))
	}
	if view.Database.Names.Mark.Kind != api.MarkRead {
		t.Fatalf("mark changed by a discarded read: %+v", view.Database.Names.Mark)
	}
}

// P2: an old read fails after a newer one succeeded: no error, no stale mark.
func TestP2_OldFailureAfterNewerSuccessHasNoEffect(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	paused := f.catalog.Pause("names:after-header")
	older := inBackground(func() api.NamesView { return f.loadNames(f.profileID, f.billingID) })
	waitReached(t, paused)
	f.loadNames(f.profileID, f.billingID) // newer succeeds
	f.catalog.FailAt("names:between-passes", &m.Error{Kind: m.ErrLockTimeout, Message: "Lock request time out period exceeded."})
	paused.Release()
	receive(t, older)
	databaseView := f.databaseView(f.profileID, f.billingID)
	if databaseView.Availability != api.AvailOnline {
		t.Fatalf("a discarded failure changed availability to %s", databaseView.Availability)
	}
	if databaseView.Names.State != api.UnitRead || databaseView.Names.Error != "" || databaseView.Names.Mark.Kind != api.MarkRead {
		t.Fatalf("a discarded failure left a mark: %+v", databaseView.Names)
	}
}

// The older-success-after-newer-failure case of rule 2 (section 5.3), at the
// API: a newer read that failed is not overtaken by an older one finishing later.
func TestOlderSuccessAfterNewerFailureIsDiscarded(t *testing.T) {
	f := newFixture(t, m.EnvLive)
	f.loadNames(f.profileID, f.billingID)
	f.billing.AddTable("dbo", "Fresh", fake.Col{Name: "Id", Type: "int"})
	olderRead := f.catalog.Pause("names:between-passes@Billing")
	older := inBackground(func() api.NamesView { view, _ := f.core.LoadNames(f.ctx, f.profileID, f.billingID); return view })
	waitReached(t, olderRead)

	f.catalog.FailNext("names@Billing", &m.Error{Kind: m.ErrDeadline, Message: "no answer"})
	newer := f.loadNames(f.profileID, f.billingID)
	olderRead.Release()
	receive(t, older)

	if newer.Database.Names.Mark.Kind != api.MarkStale {
		t.Fatalf("setup: the newer read failed: %+v", newer.Database.Names.Mark)
	}
	view := f.heldNames(f.profileID, f.billingID)
	if contains(currentRows(view), "dbo.Fresh") || view.Database.Names.Mark.Kind != api.MarkStale {
		t.Fatalf("an older success overtook a newer failure: %v %+v", currentRows(view), view.Database.Names.Mark)
	}
}

// P3: pause a detail read, move the table to sales without refreshing names,
// release: nothing attaches under dbo; "moved or renamed" is shown.
func TestP3_DetailReadWhileTableMoves(t *testing.T) {
	for _, environment := range []m.Environment{m.EnvDev, m.EnvUnset} {
		t.Run(string("env="+environment), func(t *testing.T) {
			f := newFixture(t, environment)
			f.loadNames(f.profileID, f.billingID)
			key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
			paused := f.catalog.Pause("detail:after-header")
			opening := inBackground(func() api.ObjectView { return f.openObject(f.profileID, key) })
			waitReached(t, paused)
			namesCalls := countCalls(f.catalog, "names")
			f.catalog.Move(f.orders, "sales")
			paused.Release()
			view := receive(t, opening)
			if view.Detail != nil && view.Detail.Object.Schema == "dbo" {
				t.Fatal("detail attached under dbo")
			}
			if !strings.Contains(view.Unit.Error, "Moved or renamed since the names were read") {
				t.Fatalf("expected moved or renamed, got %+v", view.Unit)
			}
			after := countCalls(f.catalog, "names")
			names := f.heldNames(f.profileID, f.billingID)
			if environment == m.EnvDev {
				if after != namesCalls+1 {
					t.Fatalf("dev: names should be re-read once, calls %d -> %d", namesCalls, after)
				}
				if !contains(currentRows(names), "sales.Orders") || contains(currentRows(names), "dbo.Orders") {
					t.Fatalf("dev: after the re-read Orders must be under sales only: %v", currentRows(names))
				}
			} else {
				if after != namesCalls {
					t.Fatal("unset environment is live: the names must not be re-read automatically")
				}
				if !strings.Contains(view.Unit.Error, "refresh them") {
					t.Fatalf("live: the re-read must be offered: %q", view.Unit.Error)
				}
			}
			for _, row := range names.Objects {
				if row.Object.Key == key && row.Object.Schema == "dbo" && row.State == api.UnitRead {
					t.Fatal("a read detail is attached to dbo.Orders")
				}
			}
		})
	}
}

// P4: pause a read, reconnect, release: discarded.
func TestP4_ReconnectDuringReadDiscards(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	paused := f.catalog.Pause("names:before-trailer")
	f.catalog.Rename(f.orders, "Renamed")
	loading := inBackground(func() api.NamesView { return f.loadNames(f.profileID, f.billingID) })
	waitReached(t, paused)
	f.connect(f.profileID)
	paused.Release()
	receive(t, loading)
	view := f.heldNames(f.profileID, f.billingID)
	if contains(currentRows(view), "dbo.Renamed") {
		t.Fatalf("a read from the replaced session was published: %v", currentRows(view))
	}
	if view.Database.Names.Mark.Kind != api.MarkStale {
		t.Fatalf("held names should be stale after a reconnect, got %+v", view.Database.Names.Mark)
	}
	// The old read ended with a lost connection; being discarded, it must not
	// touch the new connection.
	if connection := f.connectionView(f.profileID); connection.Transport != api.Connected {
		t.Fatalf("a discarded failure changed the new connection: %s %s", connection.Transport, connection.Message)
	}
	if f.databaseView(f.profileID, f.billingID).Availability != api.AvailOnline {
		t.Fatal("a discarded failure changed availability")
	}
}

// P5: pause a read, change approval or principal, release: discarded.
func TestP5_ApprovalOrPrincipalChangeDuringReadDiscards(t *testing.T) {
	t.Run("approval", func(t *testing.T) {
		f := newFixture(t, m.EnvDev)
		f.loadNames(f.profileID, f.billingID)
		paused := f.catalog.Pause("names:before-trailer")
		f.catalog.Rename(f.orders, "Renamed")
		loading := inBackground(func() api.NamesView { return f.loadNames(f.profileID, f.billingID) })
		waitReached(t, paused)
		if err := f.core.SetEnvironment(f.ctx, f.profileID, f.billingID, m.EnvStaging); err != nil {
			t.Fatal(err)
		}
		paused.Release()
		receive(t, loading)
		if contains(currentRows(f.heldNames(f.profileID, f.billingID)), "dbo.Renamed") {
			t.Fatal("a read from before the approval change was published")
		}
	})
	t.Run("principal-on-refresh", func(t *testing.T) {
		f := newFixture(t, m.EnvDev)
		f.loadNames(f.profileID, f.billingID)
		paused := f.catalog.Pause("names:after-header")
		f.catalog.Rename(f.orders, "Renamed")
		loading := inBackground(func() api.NamesView { return f.loadNames(f.profileID, f.billingID) })
		waitReached(t, paused)
		f.catalog.SetPrincipal("other")
		if _, err := f.core.RefreshServer(f.ctx, f.profileID); err != nil {
			t.Fatal(err)
		}
		paused.Release()
		receive(t, loading)
		if contains(currentRows(f.heldNames(f.profileID, f.billingID)), "dbo.Renamed") {
			t.Fatal("a read made under the previous principal was published")
		}
		if !f.connectionView(f.profileID).NeedsReview {
			t.Fatal("a different principal must be shown")
		}
	})
	t.Run("principal-mid-read", func(t *testing.T) {
		f := newFixture(t, m.EnvDev)
		f.loadNames(f.profileID, f.billingID)
		paused := f.catalog.Pause("names:between-passes")
		f.catalog.Rename(f.orders, "Renamed")
		loading := inBackground(func() api.NamesView { return f.loadNames(f.profileID, f.billingID) })
		waitReached(t, paused)
		f.catalog.SetPrincipal("other") // the trailer will differ from the header
		paused.Release()
		receive(t, loading)
		view := f.heldNames(f.profileID, f.billingID)
		if contains(currentRows(view), "dbo.Renamed") {
			t.Fatal("a read whose principal changed mid-read was published")
		}
		if view.Database.Availability == api.AvailOnline {
			t.Fatal("visibility must be probed again after a principal change")
		}
	})
}

// Review 12: A read paused while a certificate change is found must not publish,
// even after the certificate is approved through another database.
func TestCertificateChangeDuringReadDiscardsIt(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	orders := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	reading := f.catalog.Pause("detail:between-passes@Billing")
	opened := inBackground(func() api.ObjectView { view, _ := f.core.OpenObject(f.ctx, f.profileID, orders); return view })
	waitReached(t, reading)

	f.catalog.SetCert("c0ffee-replaced")
	if _, err := f.core.RefreshServer(f.ctx, f.profileID); err != nil {
		t.Fatal(err)
	}
	reading.Release()
	receive(t, opened)
	f.approve(f.profileID, m.EnvDev, "Archive")

	view := f.heldObject(f.profileID, orders)
	if view.Detail != nil {
		t.Fatalf("a detail read across a certificate change was published: %+v", view.Unit)
	}
}

// P6: close the object during its read: discarded, memory released.
func TestP6_CloseObjectDuringReadDiscards(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	paused := f.catalog.Pause("detail:before-trailer")
	opening := inBackground(func() api.ObjectView { return f.openObject(f.profileID, key) })
	waitReached(t, paused)
	f.core.CloseObject(f.ctx, f.profileID, key)
	paused.Release()
	receive(t, opening)
	view := f.heldObject(f.profileID, key)
	if view.Detail != nil || view.Unit.State != api.UnitNotLoaded {
		t.Fatalf("a read of a closed object was kept: %+v", view.Unit)
	}
	f.core.mu.Lock()
	_, held := f.core.profiles[f.profileID].databases[f.billingID].details[key]
	f.core.mu.Unlock()
	if held {
		t.Fatal("the unit of a closed object is still in memory")
	}
}

// Review 28: A caller that gives up while its read is in flight gets the state as
// it is, read under the lock, and the read it left does not publish later.
// (Without the race detector, the unlocked access itself is not proven
// absent; the change makes wait return the verdict it read under the lock.)
func TestCancelledOpenObject(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	orders := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	reading := f.catalog.Pause("detail:between-passes@Billing")
	callerCtx, giveUp := context.WithCancel(f.ctx)
	opened := inBackground(func() api.ObjectView { view, _ := f.core.OpenObject(callerCtx, f.profileID, orders); return view })
	waitReached(t, reading)

	giveUp()
	view := receive(t, opened)
	reading.Release()

	if view.Detail != nil || view.Unit.Mark.Kind == api.MarkRead {
		t.Fatalf("a read the caller gave up on is not shown as read: %+v", view.Unit)
	}
	if again := f.openObject(f.profileID, orders); again.Detail == nil || again.Unit.Mark.Kind != api.MarkRead {
		t.Fatalf("the next open reads normally: %+v", again.Unit)
	}
}

// P7: change only a foreign key, then refresh: both directions update together.
func TestP7_ForeignKeyOnlyChangeUpdatesBothDirections(t *testing.T) {
	f := newFixture(t, m.EnvLive)
	f.loadNames(f.profileID, f.billingID)
	ordersKey := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	linesKey := f.keyOf(f.profileID, f.billingID, "dbo", "OrderLines")
	f.openObject(f.profileID, ordersKey)
	f.openObject(f.profileID, linesKey)
	if count := len(f.heldObject(f.profileID, ordersKey).ReferencedBy); count != 1 {
		t.Fatalf("Orders referenced by %d, want 1", count)
	}
	f.billing.DropFK(f.orderLinesToOrders)
	f.loadNames(f.profileID, f.billingID)
	view, linesView := f.heldObject(f.profileID, ordersKey), f.heldObject(f.profileID, linesKey)
	if len(view.ReferencedBy) != 0 || len(linesView.ForeignKeys) != 0 {
		t.Fatalf("directions disagree: in=%d out=%d", len(view.ReferencedBy), len(linesView.ForeignKeys))
	}
	if view.EdgesReadAt == nil || linesView.EdgesReadAt == nil || !view.EdgesReadAt.Equal(*linesView.EdgesReadAt) {
		t.Fatal("both directions must come from the same read")
	}
	f.billing.AddFK("FK_New", f.orderLines, []string{"OrderId"}, f.orders, []string{"Id"})
	f.loadNames(f.profileID, f.billingID)
	view, linesView = f.heldObject(f.profileID, ordersKey), f.heldObject(f.profileID, linesKey)
	if len(view.ReferencedBy) != 1 || len(linesView.ForeignKeys) != 1 || view.ReferencedBy[0].Name != "FK_New" || linesView.ForeignKeys[0].Name != "FK_New" {
		t.Fatalf("new key not in both directions: %+v / %+v", view.ReferencedBy, linesView.ForeignKeys)
	}
	if view.ReferencedByWording != "1" {
		t.Fatalf("full coverage wording: %q", view.ReferencedByWording)
	}
}

// P8: cut the connection at many points in a batch: nothing partial is shown.
func TestP8_CutAtEveryPointShowsNothingPartial(t *testing.T) {
	points := []string{"after-header", "between-passes", "before-trailer"}
	for _, op := range []string{"names", "detail"} {
		for _, point := range points {
			t.Run(op+":"+point, func(t *testing.T) {
				f := newFixture(t, m.EnvDev)
				f.loadNames(f.profileID, f.billingID)
				key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
				f.openObject(f.profileID, key)
				before := currentRows(f.heldNames(f.profileID, f.billingID))
				beforeCols := len(f.heldObject(f.profileID, key).Detail.Columns)
				f.catalog.Rename(f.orders, "Renamed")
				f.catalog.SetColumns(f.orders)
				remove := f.catalog.Hook(op+":"+point, func() { f.catalog.Cut() })
				if op == "names" {
					f.core.LoadNames(f.ctx, f.profileID, f.billingID)
				} else {
					f.core.OpenObject(f.ctx, f.profileID, key)
				}
				remove()
				view := f.heldNames(f.profileID, f.billingID)
				if strings.Join(currentRows(view), ",") != strings.Join(before, ",") {
					t.Fatalf("names changed by a cut read: %v -> %v", before, currentRows(view))
				}
				objectView := f.heldObject(f.profileID, key)
				if objectView.Detail == nil || len(objectView.Detail.Columns) != beforeCols {
					t.Fatal("the held detail was replaced by a cut read")
				}
				if objectView.Unit.Mark.Kind != api.MarkStale || view.Database.Names.Mark.Kind != api.MarkStale {
					t.Fatalf("held units must be stale after the connection was lost: %+v %+v", objectView.Unit.Mark, view.Database.Names.Mark)
				}
				if connection := f.connectionView(f.profileID); connection.Transport == api.Connected {
					t.Fatal("the connection should be shown as lost")
				}
			})
		}
	}
}

// Equivalent requests share one read, cancelled only when nobody waits.
func TestRequestSharing(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	paused := f.catalog.Pause("detail:after-header")
	before := countCalls(f.catalog, "detail")
	ctx1, cancel1 := context.WithCancel(context.Background())
	firstOpen := inBackground(func() api.ObjectView { view, _ := f.core.OpenObject(ctx1, f.profileID, key); return view })
	waitReached(t, paused)
	secondOpen := inBackground(func() api.ObjectView { view, _ := f.core.OpenObject(f.ctx, f.profileID, key); return view })
	time.Sleep(20 * time.Millisecond)
	cancel1() // one waiter leaves; the other still waits
	receive(t, firstOpen)
	paused.Release()
	billingView := receive(t, secondOpen)
	if countCalls(f.catalog, "detail")-before != 1 {
		t.Fatalf("one shared read expected, got %d", countCalls(f.catalog, "detail")-before)
	}
	if billingView.Detail == nil || billingView.Unit.Mark.Kind != api.MarkRead {
		t.Fatalf("the remaining waiter gets the read: %+v", billingView.Unit)
	}
	// Nobody waits: the read is cancelled and has no effect.
	f.core.CloseObject(f.ctx, f.profileID, key)
	otherKey := f.keyOf(f.profileID, f.billingID, "dbo", "Customers")
	secondPause := f.catalog.Pause("detail:after-header")
	ctx2, cancel2 := context.WithCancel(context.Background())
	thirdOpen := inBackground(func() api.ObjectView { view, _ := f.core.OpenObject(ctx2, f.profileID, otherKey); return view })
	waitReached(t, secondPause)
	cancel2()
	receive(t, thirdOpen)
	f.core.CloseObject(f.ctx, f.profileID, otherKey)
	waitIdle(t, f.core)
	if view := f.heldObject(f.profileID, otherKey); view.Detail != nil || view.Unit.State != api.UnitNotLoaded {
		t.Fatalf("a read nobody waited for changed state: %+v", view.Unit)
	}
}
