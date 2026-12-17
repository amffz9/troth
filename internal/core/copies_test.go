package core

import (
	"testing"

	"troth/internal/api"
	m "troth/internal/model"
)

// Review 8: Changing a returned view changes nothing in the core.
func TestReturnedViewsShareNothing(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	profile := f.connectionView(f.profileID).Profile
	profile.NamedDatabases = []string{"Extra"}
	saved, err := f.core.SaveConnection(f.ctx, api.ProfileInput{Profile: profile})
	if err != nil {
		t.Fatal(err)
	}
	saved.Profile.NamedDatabases[0] = "tampered"
	if f.connectionView(f.profileID).Profile.NamedDatabases[0] == "tampered" {
		t.Fatal("a connection view shares the core's profile")
	}

	f.loadNames(f.profileID, f.billingID)
	orders := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	view := f.openObject(f.profileID, orders)
	view.Detail.Columns[0].Name = "tampered"
	view.ForeignKeys[0].From.Columns[0] = "tampered"
	again := f.heldObject(f.profileID, orders)
	if again.Detail.Columns[0].Name == "tampered" || again.ForeignKeys[0].From.Columns[0] == "tampered" {
		t.Fatal("an object view shares the core's structure")
	}
}

// What is offered to be accepted is a copy.
func TestReturnedDifferenceIsACopy(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.replaceBilling()
	f.refresh(f.profileID)
	shown := f.databaseView(f.profileID, f.billingID).Difference
	*shown.Before.GUID, *shown.Now.GUID = "tampered", "tampered"
	if again := f.databaseView(f.profileID, f.billingID).Difference; *again.Before.GUID == "tampered" || *again.Now.GUID == "tampered" {
		t.Fatal("a database view shares the core's evidence")
	}
}

// Returned properties and not-shown sentences are copies.
func TestReturnedPropertiesAreCopies(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.catalog.SetProperties(f.orders, m.Property{Name: "note", Value: "kept"})
	f.catalog.SetNotShown(f.orders, "kept")
	f.loadNames(f.profileID, f.billingID)
	orders := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")

	view := f.openObject(f.profileID, orders)
	view.Detail.Properties[0].Value = "tampered"
	view.Detail.NotShown[0] = "tampered"

	again := f.heldObject(f.profileID, orders)
	if again.Detail.Properties[0].Value != "kept" || again.Detail.NotShown[0] != "kept" {
		t.Fatalf("a returned view shares the core's detail: %+v", again.Detail)
	}
}

// Review 45: The fake keeps its own copies of what a test hands it.
func TestFakeCopiesInputs(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	columns := []string{"OrderId"}
	f.billing.AddFK("FK_Copy", f.orderLines, columns, f.orders, []string{"Id"})
	columns[0] = "Mutated"

	view := f.loadNames(f.profileID, f.billingID)
	orderLines := f.keyOf(f.profileID, f.billingID, "dbo", "OrderLines")
	for _, edge := range f.heldObject(f.profileID, orderLines).ForeignKeys {
		if edge.Name == "FK_Copy" && edge.From.Columns[0] != "OrderId" {
			t.Fatalf("the fake shared a caller's slice: %+v", edge.From)
		}
	}
	_ = view
}
