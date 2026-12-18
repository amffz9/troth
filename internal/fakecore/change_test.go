package fakecore

import (
	"context"
	"strings"
	"testing"

	"troth/internal/api"
	"troth/internal/change"
	m "troth/internal/model"
)

// The demo plans with the real dialect and pretends to run: the change shows
// in the demo's structure, as it would after a real run.

const billingID = m.DatabaseID("p-billing/billing")

func planAndRun(t *testing.T, fake *Fake, wanted change.Change) (api.PlanView, api.PlanOutcome) {
	t.Helper()
	ctx := context.Background()
	plan, err := fake.PlanChange(ctx, "p-billing", billingID, wanted)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.CanRun || plan.ID == "" {
		t.Fatalf("the plan cannot run: %+v", plan)
	}
	outcome, err := fake.RunPlan(ctx, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	return plan, outcome
}

func columnNames(view api.ObjectView) string {
	var names []string
	for _, column := range view.Detail.Columns {
		names = append(names, column.Name)
	}
	return strings.Join(names, ",")
}

func TestDemoChangesItsStructure(t *testing.T) {
	fake := newFake()
	ctx := context.Background()
	customers := keyOf(t, fake, "p-billing", billingID, "Customers")

	options, err := fake.ChangeOptions(ctx, "p-billing", billingID)
	if err != nil || options.Refused != "" || len(options.Tables) == 0 || len(options.Types) == 0 {
		t.Fatalf("options %+v, %v", options, err)
	}

	_, outcome := planAndRun(t, fake, change.Change{Kind: change.AddColumn, Table: &customers, AddColumn: &change.Column{Name: "Phone", Type: "varchar(30)", Nullable: true}})
	if outcome.State != api.OutcomeCommitted {
		t.Fatalf("outcome %+v", outcome)
	}
	view, _ := fake.Object(ctx, "p-billing", customers)
	if got := columnNames(view); got != "Id,Name,Email,RegionId,Phone" {
		t.Errorf("columns after adding: %s", got)
	}

	planAndRun(t, fake, change.Change{Kind: change.RenameColumn, Table: &customers, RenameColumn: &change.ColumnRename{Column: "Phone", NewName: "Mobile"}})
	planAndRun(t, fake, change.Change{Kind: change.CreateIndex, Table: &customers, CreateIndex: &change.Index{Columns: []change.IndexColumn{{Name: "Mobile"}}}})
	view, _ = fake.Object(ctx, "p-billing", customers)
	if got := columnNames(view); !strings.Contains(got, "Mobile") || view.Detail.Indexes[len(view.Detail.Indexes)-1].Name != "IX_Customers_Mobile" {
		t.Errorf("after rename and index: %s, %+v", got, view.Detail.Indexes)
	}

	_, outcome = planAndRun(t, fake, change.Change{Kind: change.CreateTable, CreateTable: &change.NewTable{Schema: "dbo", Name: "Notes",
		Columns: []change.Column{{Name: "Id", Type: "int", Identity: &change.Identity{}}, {Name: "CustomerId", Type: "int"}}, PrimaryKey: []string{"Id"}}})
	if outcome.State != api.OutcomeCommitted {
		t.Fatalf("create: %+v", outcome)
	}
	notes := keyOf(t, fake, "p-billing", billingID, "Notes")
	planAndRun(t, fake, change.Change{Kind: change.AddForeignKey, Table: &notes, AddForeignKey: &change.ForeignKey{Columns: []string{"CustomerId"}, RefSchema: "dbo", RefTable: "Customers", RefColumns: []string{"Id"}}})
	view, _ = fake.Object(ctx, "p-billing", notes)
	if len(view.ForeignKeys) != 1 || view.ForeignKeys[0].To.Name != "Customers" {
		t.Errorf("foreign keys of Notes: %+v", view.ForeignKeys)
	}

	planAndRun(t, fake, change.Change{Kind: change.DropTable, Table: &notes})
	names, _ := fake.Names(ctx, "p-billing", billingID)
	for _, row := range names.Objects {
		if row.Object.Name == "Notes" {
			t.Errorf("Notes is still listed")
		}
	}
}

// The demo refuses as the real core does: a plan runs once, a table changed
// since its plan is refused, and a read-only database plans without Run.
func TestDemoRefusals(t *testing.T) {
	fake := newFake()
	ctx := context.Background()
	customers := keyOf(t, fake, "p-billing", billingID, "Customers")
	wanted := change.Change{Kind: change.AddColumn, Table: &customers, AddColumn: &change.Column{Name: "Phone", Type: "varchar(30)", Nullable: true}}

	first, _ := fake.PlanChange(ctx, "p-billing", billingID, wanted)
	other := change.Change{Kind: change.AddColumn, Table: &customers, AddColumn: &change.Column{Name: "Fax", Type: "varchar(30)", Nullable: true}}
	planAndRun(t, fake, other)
	outcome, _ := fake.RunPlan(ctx, first.ID)
	if outcome.State != api.OutcomeRefused || !outcome.Replan || !strings.Contains(outcome.Summary, "has changed") {
		t.Errorf("a plan for a changed table: %+v", outcome)
	}
	if again, _ := fake.RunPlan(ctx, first.ID); again.State != api.OutcomeRefused {
		t.Errorf("a plan ran twice: %+v", again)
	}

	live := liveDatabase(t, fake)
	key := keyOf(t, fake, "p-live", live, firstTable(t, fake, "p-live", live))
	plan, err := fake.PlanChange(ctx, "p-live", live, change.Change{Kind: change.AddColumn, Table: &key, AddColumn: &change.Column{Name: "X", Type: "int", Nullable: true}})
	if err != nil {
		t.Fatal(err)
	}
	if plan.CanRun || plan.ID != "" || !strings.Contains(plan.NoRun, "read-only") || plan.Script == "" {
		t.Errorf("a plan on a read-only database: %+v", plan)
	}
}

func liveDatabase(t *testing.T, fake *Fake) m.DatabaseID {
	t.Helper()
	for _, conn := range fake.Connections(context.Background()) {
		if conn.Profile.ID == "p-live" {
			for _, db := range conn.Databases {
				if db.Names.State == api.UnitRead {
					return db.ID
				}
			}
		}
	}
	t.Fatal("no read database on p-live")
	return ""
}

func firstTable(t *testing.T, fake *Fake, profile m.ProfileID, db m.DatabaseID) string {
	t.Helper()
	names, _ := fake.Names(context.Background(), profile, db)
	for _, row := range names.Objects {
		if row.Object.Key.Class == m.ClassTable {
			return row.Object.Name
		}
	}
	t.Fatal("no table")
	return ""
}
