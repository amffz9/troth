package core

import (
	"fmt"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

// manyDatabases is a server with the given number of databases, Db0 onwards,
// and a connection to it with the given environment.
func manyDatabases(t *testing.T, count int, environment m.Access) (*harness, *fake.Server, m.ProfileID) {
	e := newHarness(t)
	server := e.server("srv")
	for i := range count {
		server.AddDB(fmt.Sprintf("Db%d", i), fmt.Sprintf("g%d", i), "c1").AddTable("dbo", "T", fake.Col{Name: "a", Type: "int"})
	}
	profileID := e.profile("p", server)
	settings := e.connectionView(profileID).Profile
	settings.AllowChanges = environment == writable
	if _, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: settings}); err != nil {
		t.Fatal(err)
	}
	return e, server, profileID
}

// Connecting loads every database's names without being asked, on live too.
func TestNamesAreLoadedAfterConnecting(t *testing.T) {
	for _, environment := range []m.Access{writable, readOnly} {
		e, server, profileID := manyDatabases(t, 5, environment)
		e.core.loadsNames = true

		e.connect(profileID)

		for _, database := range e.connectionView(profileID).Databases {
			if database.Names.Mark.Kind != api.MarkRead || len(e.heldNames(profileID, database.ID).Objects) != 1 {
				t.Errorf("%s, %s: %+v", environment, database.Name, database.Names)
			}
		}
		server.ResetCalls()
		e.refresh(profileID)
		if count := countCalls(server, "names"); count != 0 {
			t.Errorf("%s: %d current lists were read again by a server refresh", environment, count)
		}
	}
}

// Several databases are worked on together, but never more than the limit,
// whatever queries may do there.
func TestHowManyDatabasesAreOpenedAtOnce(t *testing.T) {
	for environment, limit := range map[m.Access]int{writable: databasesAtOnce, readOnly: databasesAtOnce} {
		e, server, profileID := manyDatabases(t, 6, environment)
		var probes []*fake.Pause
		for i := range 6 {
			probes = append(probes, server.Pause(fmt.Sprintf("probe:before@Db%d", i)))
		}

		if _, err := e.core.Connect(e.ctx, profileID, ""); err != nil {
			t.Fatal(err)
		}

		// Connect has returned although no database has answered yet.
		for _, probe := range probes[:limit] {
			waitReached(t, probe)
		}
		select {
		case <-probes[limit].Reached():
			t.Errorf("%q: more than %d databases at once", environment, limit)
		case <-time.After(50 * time.Millisecond):
		}
		for _, probe := range probes {
			probe.Release()
		}
		e.waitOpened(profileID)
		for _, database := range e.connectionView(profileID).Databases {
			if database.Availability != api.AvailOnline {
				t.Errorf("%q: %s was not checked: %s", environment, database.Name, database.Availability)
			}
		}
	}
}

// A database that does not answer keeps nobody waiting for the others, and
// disconnecting does not wait for it either.
func TestASlowDatabaseHoldsNothingUp(t *testing.T) {
	e, server, profileID := manyDatabases(t, 5, writable)
	e.core.loadsNames = true
	slow := server.Pause("names:after-stamp@Db0")
	defer slow.Release()

	if _, err := e.core.Connect(e.ctx, profileID, ""); err != nil {
		t.Fatal(err)
	}

	waitReached(t, slow)
	waitUntil(t, "the other databases are loaded", func() bool {
		loaded := 0
		for _, database := range e.connectionView(profileID).Databases {
			if database.Names.Mark.Kind == api.MarkRead {
				loaded++
			}
		}
		return loaded == 4
	})
	if err := receive(t, inBackground(func() error { return e.core.Disconnect(e.ctx, profileID) })); err != nil {
		t.Fatal(err)
	}
}

// A server that was just started lists a database as online before it lets
// anybody in. It is tried again without anybody pressing Retry.
func TestADatabaseThatOpensLate(t *testing.T) {
	e, server, profileID := manyDatabases(t, 2, readOnly)
	e.core.loadsNames = true
	e.core.limits.ReopenAfter = []time.Duration{time.Millisecond, time.Millisecond}
	for range 2 {
		server.FailNext("probe", &m.Error{Kind: m.ErrNotReady, Message: "Cannot open database"})
	}

	e.connect(profileID)

	waitUntil(t, "both databases are open and loaded", func() bool {
		for _, database := range e.connectionView(profileID).Databases {
			if database.Availability != api.AvailOnline || database.Names.Mark.Kind != api.MarkRead {
				return false
			}
		}
		return true
	})
}

// The same goes for an object that the user opens in that moment: it is read as
// soon as the database opens, also on live, where nothing is read unasked.
func TestAnObjectOfADatabaseThatOpensLate(t *testing.T) {
	f := newFixture(t, readOnly)
	f.loadNames(f.profileID, f.billingID)
	f.core.limits.ReopenAfter = []time.Duration{time.Millisecond, time.Millisecond}
	f.core.loadsNames = true
	closed := &m.Error{Kind: m.ErrNotReady, Message: "Cannot open database"}

	// Set up: the read itself fails, and then so does the check before the next.
	f.catalog.FailNext("detail", closed)
	f.catalog.FailNext("probe", closed)

	view := f.openObject(f.profileID, f.billingKey("Orders"))

	if view.Detail == nil || view.Unit.Mark.Kind != api.MarkRead {
		t.Errorf("not read again: %+v", view.Unit)
	}

	// One that fails for another reason is not tried again by itself.
	before := countCalls(f.catalog, "detail")
	f.catalog.FailNext("detail", &m.Error{Kind: m.ErrOther, Message: "no"})
	f.openObject(f.profileID, f.billingKey("Customers"))
	if tries := countCalls(f.catalog, "detail") - before; tries != 1 {
		t.Errorf("%d tries", tries)
	}
}

// A database that stays closed is tried only so often, and one that the server
// itself calls offline is not tried at all.
func TestADatabaseThatStaysClosed(t *testing.T) {
	e := newHarness(t)
	e.core.limits.ReopenAfter = []time.Duration{time.Millisecond, time.Millisecond}
	server := e.server("srv")
	server.AddDB("Closed", "g1", "c1")
	server.AddDB("Offline", "g2", "c2").SetState("OFFLINE")
	for range 10 {
		server.FailNext("probe", &m.Error{Kind: m.ErrNotReady, Message: "Cannot open database"})
	}

	profileID := e.profile("p", server)
	e.connect(profileID)
	e.core.wg.Wait()

	if tries := countCalls(server, "probe"); tries != 3 {
		t.Errorf("%d tries, want the first and one after each wait", tries)
	}
}

// A server that was just started lists a database as recovering. That ends
// by itself, and only the server's list says when: it is read again, and the
// database opens without anybody pressing anything.
func TestADatabaseThatWasRecovering(t *testing.T) {
	e := newHarness(t)
	e.core.loadsNames = true
	e.core.limits.ReopenAfter = []time.Duration{20 * time.Millisecond, 20 * time.Millisecond}
	server := e.server("srv")
	late := server.AddDB("Late", "g1", "c1")
	profileID := e.profile("p", server)
	e.connect(profileID)
	lateID := e.databaseID(profileID, "Late")
	e.loadNames(profileID, lateID) // it is known, as a database that was open before the restart

	late.SetState("RECOVERING")
	e.core.limits.ReopenAfter = []time.Duration{20 * time.Millisecond, 20 * time.Millisecond}
	e.refresh(profileID)
	if view := e.databaseView(profileID, lateID); view.Availability == api.AvailOnline {
		t.Fatalf("a recovering database is not open: %+v", view)
	}
	late.SetState("ONLINE")

	waitUntil(t, "the database is open again", func() bool {
		return e.databaseView(profileID, lateID).Availability == api.AvailOnline
	})
}
