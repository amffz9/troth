package core

import (
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// What is held of one object comes from several reads, made at different
// moments. These tests change the server between them: whatever was read before
// the change must not look current afterwards.

const (
	beforeChange = "2026-12-01T10:00:00.000"
	afterChange  = "2026-12-16T15:00:00.000"
)

// withProcedure adds dbo.CloseOrder to Billing and reads its detail and source.
func withProcedure(t *testing.T) (*fixture, int, m.ObjectKey) {
	t.Helper()
	f := newFixture(t, m.EnvDev)
	procedure := f.billing.AddObject(m.ClassProcedure, "dbo", "CloseOrder")
	f.catalog.SetDefinition(procedure, m.Definition{State: m.DefPresent, Text: "CREATE PROCEDURE dbo.CloseOrder AS SELECT 1"})
	f.catalog.SetModified(procedure, beforeChange)
	f.loadNames(f.profileID, f.billingID)
	key := f.billingKey("CloseOrder")
	f.openObject(f.profileID, key)
	if _, err := f.core.Source(f.ctx, f.profileID, key); err != nil {
		t.Fatal(err)
	}
	if mark := f.heldObject(f.profileID, key).Source.Unit.Mark; mark.Kind != api.MarkRead {
		t.Fatalf("the source must start out current: %+v", mark)
	}
	return f, procedure, key
}

func TestNewDetailMakesAnOlderSourceOld(t *testing.T) {
	f, procedure, key := withProcedure(t)
	f.catalog.SetModified(procedure, afterChange)

	f.openObject(f.profileID, key)

	held := f.heldObject(f.profileID, key)
	if held.Unit.Mark.Kind != api.MarkRead {
		t.Errorf("the detail just read: %+v", held.Unit.Mark)
	}
	if mark := held.Source.Unit.Mark; mark.Kind != api.MarkStale || !contains(mark.Reasons, modifiedSinceReason) {
		t.Errorf("the source of before the change: %+v", mark)
	}
}

func TestMissingObjectTakesItsSourceWithIt(t *testing.T) {
	f, procedure, key := withProcedure(t)
	f.catalog.Drop(procedure)

	f.openObject(f.profileID, key)

	if source := f.heldObject(f.profileID, key).Source; source != nil && source.Definition.Text != "" {
		t.Errorf("the source of a dropped procedure is still shown: %+v", source)
	}
}

// A detail can be read before a name list and published after it.
func TestDetailOvertakenByTheNamesIsNotCurrent(t *testing.T) {
	f, _, key := withProcedure(t)
	f.core.mu.Lock()
	defer f.core.mu.Unlock()
	profile := f.core.profiles[f.profileID]
	database := profile.databases[f.billingID]
	names, unit := database.names, database.details[key]
	names.names.Objects[names.index[key]].ModifiedHint = afterChange
	read := payload{evidence: unit.evidence, detail: unit.detail}
	start := names.readStart.Add(-time.Second)

	f.core.publishLocked(profile, database, unit, read, start, start)

	if unit.state != api.UnitStale || !contains(unit.stale, modifiedSinceReason) {
		t.Errorf("state %s, reasons %v", unit.state, unit.stale)
	}
}

func TestForeignKeyDroppedSinceTheNamesIsNotGenerated(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	f.billing.DropFK(f.ordersToCustomers)
	f.billing.AddFK("FK_Orders_Other", f.orders, []string{"CustomerId"}, f.customers, []string{"Id"})

	view := f.openObject(f.profileID, f.billingKey("Orders"))

	if strings.Contains(view.Source.Definition.Text, "FK_Orders_Customers") {
		t.Errorf("a dropped foreign key was generated:\n%s", view.Source.Definition.Text)
	}
	notes := strings.Join(view.Source.Incomplete, "\n")
	for _, name := range []string{"FK_Orders_Customers", "FK_Orders_Other"} {
		if !strings.Contains(notes, "["+name+"] is not included") {
			t.Errorf("nothing is said about %s: %s", name, notes)
		}
	}
	if mark := f.heldNames(f.profileID, f.billingID).Database.Names.Mark; mark.Kind != api.MarkStale {
		t.Errorf("the name list with the old foreign key: %+v", mark)
	}
}

// One call reads many objects. If it fails, all of them were meant to be
// refreshed and none was.
func TestFailedBatchLeavesNoObjectCurrent(t *testing.T) {
	f := newIntrospected(t, m.EnvDev)
	f.introspected(t)
	f.catalog.FailNext("details", &m.Error{Kind: m.ErrOther, Message: "planted"})

	f.introspected(t)

	for _, name := range []string{"Orders", "Customers", "OrderLines", "vOrders"} {
		if mark := f.heldObject(f.profileID, f.billingKey(name)).Unit.Mark; mark.Kind != api.MarkStale {
			t.Errorf("%s: %+v", name, mark)
		}
	}
}

func TestDatabaseTriggerBelongsToNoSchema(t *testing.T) {
	ref := m.DatabaseRef{ID: "d1", Name: "HR"}
	trigger := m.Object{Key: m.ObjectKey{DB: ref.ID, Class: m.ClassDBTrigger, ID: "7"}, Name: "NoDrops"}
	if _, err := checkObjects([]m.Object{trigger}, map[string]bool{"dbo": true}, ref, "names"); err != nil {
		t.Errorf("a database-level trigger was refused: %v", err)
	}
	trigger.Schema = "dbo"
	if _, err := checkObjects([]m.Object{trigger}, map[string]bool{"dbo": true}, ref, "names"); err == nil {
		t.Error("a database-level trigger in a schema was accepted")
	}
}

// A profile that is pointed at another host or login must not send it the old
// password, nor show the old server's objects.
func TestAnotherAddressTakesNothingAlong(t *testing.T) {
	cases := []struct {
		change       string
		edit         func(*m.Profile)
		keepPassword bool
	}{
		{"host", func(p *m.Profile) { p.Host = "db.example.test" }, false},
		{"login", func(p *m.Profile) { p.User = "reader" }, false},
		{"port", func(p *m.Profile) { p.Port++ }, true},
	}
	for _, c := range cases {
		t.Run(c.change, func(t *testing.T) {
			f := newFixture(t, m.EnvDev)
			f.loadNames(f.profileID, f.billingID)
			edited := f.connectionView(f.profileID).Profile
			c.edit(&edited)

			if _, err := f.core.SaveConnection(f.ctx, api.ProfileInput{Profile: edited}); err != nil {
				t.Fatal(err)
			}

			if _, stored, _ := f.creds.Get(f.profileID); stored != c.keepPassword {
				t.Errorf("password still stored: %v, want %v", stored, c.keepPassword)
			}
			if hits := f.core.Search(f.ctx, "Orders", 10).Hits; len(hits) != 0 {
				t.Errorf("search still finds the old server's objects: %+v", hits)
			}
		})
	}
}

func TestVerifyNamesTheDatabaseItChecked(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	view, err := f.core.Verify(f.ctx, f.profileID, f.billingID)
	if err != nil || view.Database != "Billing" {
		t.Errorf("database %q, error %v", view.Database, err)
	}
}
