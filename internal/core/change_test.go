package core

import (
	"strings"
	"testing"

	"troth/internal/api"
	"troth/internal/change"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

// Structure changes through the core: a plan is written from the table as
// it is read now, runs once through the query engine, and the names and the
// table are read again after it.

func changeWorld(t *testing.T) (*harness, *fake.Server, m.ProfileID, m.DatabaseID, m.ObjectKey) {
	e := newHarness(t)
	server := e.server("one")
	sales := server.AddDB("Sales", "guid-1", "2026-01-01T00:00:00.000")
	server.AddDB("Prod", "guid-2", "2026-01-01T00:00:00.000")
	sales.AddTable("dbo", "Orders", fake.Col{Name: "Id", Type: "int"}, fake.Col{Name: "Note", Type: "nvarchar(50)", Nullable: true})
	sales.AddTable("dbo", "Customers", fake.Col{Name: "Id", Type: "int"})
	id := e.profile("box", server)
	e.connect(id)
	db := e.databaseID(id, "Sales")
	e.loadNames(id, db)
	return e, server, id, db, e.keyOf(id, db, "dbo", "Orders")
}

func addNumber(key m.ObjectKey) change.Change {
	return change.Change{Kind: change.AddColumn, Table: &key, AddColumn: &change.Column{Name: "Number", Type: "int", Nullable: true}}
}

func TestPlanAndRunAChange(t *testing.T) {
	e, server, id, db, key := changeWorld(t)
	e.setAccess(id, writable, "Sales")

	options, err := e.core.ChangeOptions(e.ctx, id, db)
	if err != nil {
		t.Fatal(err)
	}
	if options.Refused != "" || !options.Runs || len(options.Types) == 0 || len(options.Tables) != 2 || options.Tables[1].Name != "Orders" {
		t.Fatalf("options %+v", options)
	}
	if strings.Join(options.Tables[1].Columns, ",") != "Id,Note" {
		t.Errorf("columns of Orders: %q", options.Tables[1].Columns)
	}

	server.ResetCalls()
	plan, err := e.core.PlanChange(e.ctx, id, db, addNumber(key))
	if err != nil {
		t.Fatal(err)
	}
	if plan.ID == "" || !plan.CanRun || plan.Database != "Sales" || plan.Connection == "" || len(plan.Problems) != 0 {
		t.Fatalf("plan %+v", plan)
	}
	if !strings.Contains(plan.Script, "ALTER TABLE [dbo].[Orders] ADD [Number] int NULL;") || !strings.Contains(plan.Script, "THROW 50001") {
		t.Errorf("script:\n%s", plan.Script)
	}
	if sent := userSQL(server.Calls()); len(sent) != 0 {
		t.Errorf("planning sent %q", sent)
	}

	outcome, err := e.core.RunPlan(e.ctx, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.State != api.OutcomeCommitted || outcome.Refreshed == "" {
		t.Fatalf("outcome %+v", outcome)
	}
	sent := strings.Join(userSQL(server.Calls()), "\n")
	for _, part := range []string{"SET XACT_ABORT ON;", "ADD [Number] int NULL;", "COMMIT TRANSACTION;"} {
		if !strings.Contains(sent, part) {
			t.Errorf("sent lacks %q:\n%s", part, sent)
		}
	}
	// A plan runs once.
	again, err := e.core.RunPlan(e.ctx, plan.ID)
	if err != nil || again.State != api.OutcomeRefused || !again.Replan {
		t.Errorf("second run: %+v, %v", again, err)
	}
}

// On a read-only database a plan can be read and copied, but not run.
func TestReadOnlyDatabasePlansWithoutRun(t *testing.T) {
	e, server, id, db, key := changeWorld(t)
	options, _ := e.core.ChangeOptions(e.ctx, id, db)
	if !strings.Contains(options.Refused, "read-only") {
		t.Errorf("refused %q", options.Refused)
	}
	plan, err := e.core.PlanChange(e.ctx, id, db, addNumber(key))
	if err != nil {
		t.Fatal(err)
	}
	if plan.ID != "" || plan.CanRun || !strings.Contains(plan.NoRun, "read-only") || plan.Script == "" {
		t.Fatalf("plan %+v", plan)
	}
	server.ResetCalls()
	outcome, _ := e.core.RunPlan(e.ctx, "plan-made-up")
	if outcome.State != api.OutcomeRefused || len(userSQL(server.Calls())) != 0 {
		t.Errorf("outcome %+v", outcome)
	}
}

// Inputs that cannot be used come back as problems, and nothing is kept.
func TestPlanProblems(t *testing.T) {
	e, _, id, db, key := changeWorld(t)
	e.setAccess(id, writable, "Sales")
	plan, err := e.core.PlanChange(e.ctx, id, db, change.Change{Kind: change.AddColumn, Table: &key, AddColumn: &change.Column{Name: "note", Type: "int"}})
	if err != nil {
		t.Fatal(err)
	}
	if plan.ID != "" || plan.CanRun || len(plan.Problems) == 0 || plan.Problems[0].Field != "name" {
		t.Errorf("plan %+v", plan)
	}
}

// A plan is written from the table as it is now: a column added by someone
// else since the names were read is known to it.
func TestPlanReadsTheTableAgain(t *testing.T) {
	e, server, id, db, key := changeWorld(t)
	e.setAccess(id, writable, "Sales")
	tableID := 0
	for _, part := range strings.Split(key.ID, "") {
		tableID = tableID*10 + int(part[0]-'0')
	}
	server.SetColumns(tableID, fake.Col{Name: "Id", Type: "int"}, fake.Col{Name: "Note", Type: "nvarchar(50)", Nullable: true}, fake.Col{Name: "Number", Type: "int", Nullable: true})
	plan, err := e.core.PlanChange(e.ctx, id, db, addNumber(key))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Problems) == 0 || plan.Problems[0].Field != "name" {
		t.Errorf("the plan did not see the new column: %+v", plan)
	}
}
