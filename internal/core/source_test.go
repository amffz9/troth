package core

import (
	"strings"
	"testing"

	"troth/internal/api"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

func TestSourceGeneratedAndHiddenDefinitions(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.catalog.SetColumns(f.orders, fake.Col{Name: "Id", Type: "bigint"}, fake.Col{Name: "Total", Type: "int", Default: m.Definition{State: m.DefHidden}})
	view := f.billing.AddObject(m.ClassView, "dbo", "V", fake.Col{Name: "a", Type: "int"})
	f.catalog.SetDefinition(view, m.Definition{State: m.DefHidden})
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	sv, err := f.core.Source(f.ctx, f.profileID, key)
	if err != nil {
		t.Fatal(err)
	}
	if !sv.Generated || sv.Definition.State != m.DefPresent || !strings.Contains(sv.Definition.Text, "CREATE TABLE [dbo].[Orders]") {
		t.Fatalf("generated DDL: %+v", sv)
	}
	if !strings.Contains(strings.Join(sv.Incomplete, " "), "default of column [Total] is hidden") || sv.Unit.Mark.Kind != api.MarkPartial {
		t.Fatalf("incomplete DDL is labelled: %+v", sv)
	}
	viewKey := f.keyOf(f.profileID, f.billingID, "dbo", "V")
	vs, _ := f.core.Source(f.ctx, f.profileID, viewKey)
	if vs.Generated || vs.Definition.State != m.DefHidden || vs.Definition.Text != "" || vs.Unit.Mark.Kind != api.MarkPartial {
		t.Fatalf("a hidden definition is HIDDEN, never empty text: %+v", vs)
	}
}

// Review 6: Generated DDL does not combine a foreign key and a detail that disagree.
func TestGeneratedDDLListsDisagreement(t *testing.T) {
	f := newFixture(t, m.EnvLive)
	f.loadNames(f.profileID, f.billingID)
	orders := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	f.catalog.SetColumns(f.orders, fake.Col{Name: "Id", Type: "bigint"}, fake.Col{Name: "CustId", Type: "int"}, fake.Col{Name: "Total", Type: "decimal(12,2)"})
	f.openObject(f.profileID, orders)

	sourceView, err := f.core.Source(f.ctx, f.profileID, orders)

	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sourceView.Definition.Text, "FOREIGN KEY ([CustomerId])") {
		t.Fatalf("a foreign key on a column the detail lacks was generated:\n%s", sourceView.Definition.Text)
	}
	if !strings.Contains(strings.Join(sourceView.Incomplete, "\n"), "[FK_Orders_Customers] is not included") {
		t.Fatalf("the disagreement must be listed: %v", sourceView.Incomplete)
	}
	if sourceView.Unit.Mark.Kind == api.MarkRead {
		t.Fatalf("incomplete DDL must not be marked read: %+v", sourceView.Unit.Mark)
	}
}

// Review 7: Generated DDL under unproven coverage says some parts may be missing.
func TestGeneratedDDLStatesUnprovenCoverage(t *testing.T) {
	f := newFixture(t, m.EnvLive)
	f.billing.SetCoverage(m.CoverageUnproven)
	f.loadNames(f.profileID, f.billingID)
	orders := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	f.openObject(f.profileID, orders)

	sourceView, _ := f.core.Source(f.ctx, f.profileID, orders)

	if !strings.Contains(strings.Join(sourceView.Incomplete, "\n"), "coverage unproven") || sourceView.Unit.Mark.Kind != api.MarkPartial {
		t.Fatalf("unproven coverage must make the DDL incomplete: %v %+v", sourceView.Incomplete, sourceView.Unit.Mark)
	}
}

// A feature the read could not describe leaves the object's mark alone, and
// generated DDL lists it as missing (model.ObjectDetail.NotShown).
func TestNotShownFeaturesAreListedWithoutChangingTheMark(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.catalog.SetNotShown(f.orders, "System versioning is on, with history table dbo.OrdersHistory.")
	f.loadNames(f.profileID, f.billingID)
	orders := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")

	view := f.openObject(f.profileID, orders)
	source, _ := f.core.Source(f.ctx, f.profileID, orders)

	if view.Unit.Mark.Kind != api.MarkRead || len(view.Detail.NotShown) != 1 {
		t.Fatalf("the object is read and carries the sentence: %+v %v", view.Unit.Mark, view.Detail.NotShown)
	}
	if !strings.Contains(strings.Join(source.Incomplete, "\n"), "Not included: System versioning is on") {
		t.Fatalf("generated DDL lists the feature as missing: %v", source.Incomplete)
	}
}

// A sequence shows its properties; its DDL is not generated and says why.
func TestSequenceShowsPropertiesAndNoDDL(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	sequence := f.billing.AddObject(m.ClassSequence, "dbo", "OrderNumbers")
	f.catalog.SetProperties(sequence, m.Property{Name: "start", Value: "1000"}, m.Property{Name: "increment", Value: "1"})
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "OrderNumbers")

	view := f.openObject(f.profileID, key)
	source, err := f.core.Source(f.ctx, f.profileID, key)

	if err != nil || len(view.Detail.Properties) != 2 {
		t.Fatalf("the properties are shown: %v %+v", err, view.Detail)
	}
	if source.Definition.State != m.DefAbsent || !strings.Contains(strings.Join(source.Incomplete, " "), sequenceNotGenerated) {
		t.Fatalf("no DDL, and the reason is given: %+v %v", source.Definition, source.Incomplete)
	}
}

// Review 30: Source refuses an object that is not listed, with the reason, and
// re-reads names after a move on dev.
func TestSourceRefusalAndMove(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	view := f.billing.AddObject(m.ClassView, "dbo", "OpenOrders", fake.Col{Name: "Id", Type: "int"})
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "OpenOrders")
	f.core.Source(f.ctx, f.profileID, key)

	f.catalog.Move(view, "sales")
	f.core.Source(f.ctx, f.profileID, key)
	if !contains(listedNames(f.heldNames(f.profileID, f.billingID)), "sales.OpenOrders") {
		t.Fatalf("a move found by a source read re-reads the names on dev: %v", listedNames(f.heldNames(f.profileID, f.billingID)))
	}

	f.catalog.Drop(view)
	f.loadNames(f.profileID, f.billingID)
	sourceView, _ := f.core.Source(f.ctx, f.profileID, key)
	if !strings.Contains(sourceView.Unit.Error, "Not in the current name list") {
		t.Fatalf("the refusal says why: %+v", sourceView.Unit)
	}
}
