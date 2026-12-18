package endtoend

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/change"
	"troth/internal/model"
	"troth/internal/testkit"
)

// Changes of structure on SQL Server 2022, through the core as the window
// uses it: a plan from the table as it is, then one run.

// scalar asks the server, as sa, for one value.
func scalar(t *testing.T, server *testkit.Container, database, query string) string {
	t.Helper()
	pool, err := server.Admin(database)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var value sql.NullString
	if err := pool.QueryRowContext(ctx, query).Scan(&value); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	if !value.Valid {
		return "NULL"
	}
	return value.String
}

// changeTool is a tool connected to one database whose changes are allowed.
type changeTool struct {
	*tool
	server  *testkit.Container
	profile model.ProfileID
	dbName  string
}

func startChanges(t *testing.T, database string, statements ...string) *changeTool {
	server := shared(t)
	makeDatabase(t, server, database, statements...)
	troth := startTool(t)
	profile := troth.addConnection("Change", server.Port, "sa", server.Password)
	troth.connect(profile)
	troth.setAccess(profile, database, model.AccessWritable)
	return &changeTool{tool: troth, server: server, profile: profile, dbName: database}
}

// key is the key of a table, from names read now.
func (c *changeTool) key(qualified string) *model.ObjectKey {
	c.t.Helper()
	key := objectIn(c.t, c.readNames(c.profile, c.dbName), qualified).Object.Key
	return &key
}

func (c *changeTool) plan(wanted change.Change) api.PlanView {
	c.t.Helper()
	plan, err := c.core.PlanChange(testContext(c.t), c.profile, c.databaseID(), wanted)
	if err != nil {
		c.t.Fatalf("%s: %v", wanted.Kind, err)
	}
	return plan
}

func (c *changeTool) databaseID() model.DatabaseID { return c.tool.database(c.profile, c.dbName).ID }

// apply plans a change, runs it, and fails the test unless it was committed.
func (c *changeTool) apply(wanted change.Change) api.PlanOutcome {
	c.t.Helper()
	plan := c.plan(wanted)
	if !plan.CanRun || plan.ID == "" {
		c.t.Fatalf("%s cannot run: %s %+v\n%s", wanted.Kind, plan.NoRun, plan.Problems, plan.Script)
	}
	outcome, err := c.core.RunPlan(testContext(c.t), plan.ID)
	if err != nil {
		c.t.Fatalf("%s: %v", wanted.Kind, err)
	}
	if outcome.State != api.OutcomeCommitted {
		c.t.Fatalf("%s: %s, %s %+v\n%s", wanted.Kind, outcome.State, outcome.Summary, outcome.Steps, plan.Script)
	}
	return outcome
}

func (c *changeTool) ask(query string) string {
	c.t.Helper()
	return scalar(c.t, c.server, c.dbName, query)
}

// Every operation once, each read back from the server.
func TestChangeEveryOperation(t *testing.T) {
	c := startChanges(t, "E2E_Change_All",
		"CREATE TABLE dbo.Customers (Id int NOT NULL CONSTRAINT PK_Customers PRIMARY KEY, Name nvarchar(50) NOT NULL, Code varchar(10) NULL)",
		"CREATE TABLE dbo.Orders (Id int IDENTITY CONSTRAINT PK_Orders PRIMARY KEY, CustomerId int NULL, Note nvarchar(20) NULL, Total decimal(10,2) NOT NULL CONSTRAINT DF_Orders_Total DEFAULT 0)",
		"INSERT dbo.Customers VALUES (1, N'Ann', 'A'), (2, N'Bob', 'B')",
		"INSERT dbo.Orders (CustomerId, Note, Total) VALUES (1, N'first', 10), (2, NULL, 20)")
	orders := c.key("dbo.Orders")
	customers := c.key("dbo.Customers")

	c.apply(change.Change{Kind: change.CreateTable, CreateTable: &change.NewTable{Schema: "dbo", Name: "Notes", PrimaryKey: []string{"Id"},
		Columns: []change.Column{{Name: "Id", Type: "int", Identity: &change.Identity{Seed: "1", Increment: "1"}}, {Name: "Body", Type: "nvarchar(100)", Nullable: true, Default: "N''"}}}})
	if got := c.ask("SELECT CONCAT(COLUMNPROPERTY(OBJECT_ID('dbo.Notes'), 'Id', 'IsIdentity'), OBJECT_NAME((SELECT parent_object_id FROM sys.default_constraints WHERE name = 'DF_Notes_Body')))"); got != "1Notes" {
		t.Errorf("create table: %s", got)
	}

	c.apply(change.Change{Kind: change.AddColumn, Table: orders, AddColumn: &change.Column{Name: "Extra", Type: "int", Nullable: true}})
	c.apply(change.Change{Kind: change.AlterColumn, Table: orders, AlterColumn: &change.ColumnChange{Column: "Note", Type: "nvarchar(40)", Nullable: true}})
	if got := c.ask("SELECT CONCAT(TYPE_NAME(system_type_id), max_length) FROM sys.columns WHERE object_id = OBJECT_ID('dbo.Orders') AND name = 'Note'"); got != "nvarchar80" {
		t.Errorf("alter column: %s", got)
	}
	c.apply(change.Change{Kind: change.RenameColumn, Table: orders, RenameColumn: &change.ColumnRename{Column: "Extra", NewName: "Extra2"}})
	if got := c.ask("SELECT COL_LENGTH('dbo.Orders', 'Extra2')"); got != "4" {
		t.Errorf("rename column: %s", got)
	}
	c.apply(change.Change{Kind: change.DropColumn, Table: orders, DropColumn: &change.Named{Name: "Extra2"}})
	if got := c.ask("SELECT COL_LENGTH('dbo.Orders', 'Extra2')"); got != "NULL" {
		t.Errorf("drop column: %s", got)
	}

	c.apply(change.Change{Kind: change.AddUnique, Table: customers, AddKey: &change.Key{Columns: []string{"Code"}}})
	unique := c.ask("SELECT name FROM sys.key_constraints WHERE parent_object_id = OBJECT_ID('dbo.Customers') AND type = 'UQ'")
	c.apply(change.Change{Kind: change.DropUnique, Table: customers, Drop: &change.Named{Name: unique}})

	c.apply(change.Change{Kind: change.AddForeignKey, Table: orders, AddForeignKey: &change.ForeignKey{Columns: []string{"CustomerId"},
		RefSchema: "dbo", RefTable: "Customers", RefColumns: []string{"Id"}, OnDelete: "CASCADE"}})
	foreignKey := c.ask("SELECT CONCAT(name COLLATE DATABASE_DEFAULT, ' ', delete_referential_action_desc COLLATE DATABASE_DEFAULT) FROM sys.foreign_keys WHERE parent_object_id = OBJECT_ID('dbo.Orders')")
	if !strings.HasSuffix(foreignKey, " CASCADE") {
		t.Errorf("foreign key: %s", foreignKey)
	}
	c.apply(change.Change{Kind: change.DropForeignKey, Table: orders, Drop: &change.Named{Name: strings.Fields(foreignKey)[0]}})

	c.apply(change.Change{Kind: change.AddCheck, Table: orders, AddCheck: &change.Check{Name: "CK_Orders_Total", Expression: "[Total] >= 0"}})
	c.apply(change.Change{Kind: change.DropCheck, Table: orders, Drop: &change.Named{Name: "CK_Orders_Total"}})

	c.apply(change.Change{Kind: change.CreateIndex, Table: orders, CreateIndex: &change.Index{Name: "IX_Orders_Customer",
		Columns: []change.IndexColumn{{Name: "CustomerId"}, {Name: "Total", Descending: true}}, Include: []string{"Note"}, Filter: "[CustomerId] IS NOT NULL"}})
	if got := c.ask("SELECT CONCAT(has_filter, ' ', (SELECT COUNT(*) FROM sys.index_columns ic WHERE ic.object_id = i.object_id AND ic.index_id = i.index_id AND ic.is_included_column = 1)) FROM sys.indexes i WHERE name = 'IX_Orders_Customer'"); got != "1 1" {
		t.Errorf("index: %s", got)
	}
	c.apply(change.Change{Kind: change.DropIndex, Table: orders, Drop: &change.Named{Name: "IX_Orders_Customer"}})

	notes := c.key("dbo.Notes")
	c.apply(change.Change{Kind: change.DropPrimaryKey, Table: notes, Drop: &change.Named{Name: "PK_Notes"}})
	c.apply(change.Change{Kind: change.AddPrimaryKey, Table: notes, AddKey: &change.Key{Columns: []string{"Id"}}})
	c.apply(change.Change{Kind: change.RenameTable, Table: notes, RenameTable: &change.Rename{NewName: "Notes2"}})
	if got := c.ask("SELECT OBJECT_NAME(parent_object_id) FROM sys.key_constraints WHERE type = 'PK' AND OBJECT_NAME(parent_object_id) LIKE 'Notes%'"); got != "Notes2" {
		t.Errorf("rename table: %s", got)
	}
	outcome := c.apply(change.Change{Kind: change.DropTable, Table: notes})
	if got := c.ask("SELECT OBJECT_ID('dbo.Notes2')"); got != "NULL" {
		t.Errorf("drop table: %s", got)
	}
	if !strings.Contains(outcome.Refreshed, "read again") {
		t.Errorf("not read again after the change: %q", outcome.Refreshed)
	}
	// The names held now are without the table.
	for _, row := range c.readNames(c.profile, c.dbName).Objects {
		if row.Object.Name == "Notes2" {
			t.Errorf("Notes2 is still listed")
		}
	}
}

// A default constraint is dropped by its name before the column's type
// changes, and added again under that name.
func TestChangeDefaultConstraintPath(t *testing.T) {
	c := startChanges(t, "E2E_Change_Default",
		"CREATE TABLE dbo.T (Id int NOT NULL PRIMARY KEY, Code varchar(10) NOT NULL CONSTRAINT DF_T_Code DEFAULT 'zz')",
		"INSERT dbo.T (Id) VALUES (1)")
	table := c.key("dbo.T")
	plan := c.plan(change.Change{Kind: change.AlterColumn, Table: table, AlterColumn: &change.ColumnChange{Column: "Code", Type: "varchar(20)", Default: "'zz'"}})
	if !strings.Contains(plan.Script, "DROP CONSTRAINT [DF_T_Code]") || !strings.Contains(plan.Script, "ADD CONSTRAINT [DF_T_Code] DEFAULT ('zz') FOR [Code]") {
		t.Fatalf("script:\n%s", plan.Script)
	}
	outcome, err := c.core.RunPlan(testContext(t), plan.ID)
	if err != nil || outcome.State != api.OutcomeCommitted {
		t.Fatalf("outcome %+v, %v", outcome, err)
	}
	if got := c.ask("SELECT CONCAT(d.name, ' ', c.max_length) FROM sys.columns c JOIN sys.default_constraints d ON d.object_id = c.default_object_id WHERE c.object_id = OBJECT_ID('dbo.T') AND c.name = 'Code'"); got != "DF_T_Code 20" {
		t.Errorf("after the change: %s", got)
	}
}

// A step that fails takes back the steps before it: the default dropped in
// the first step is there again.
func TestChangeFailedStepRollsBack(t *testing.T) {
	c := startChanges(t, "E2E_Change_Fail",
		"CREATE TABLE dbo.T (Id int NOT NULL PRIMARY KEY, Code varchar(10) NOT NULL CONSTRAINT DF_T_Code DEFAULT 'zz')",
		"INSERT dbo.T (Id, Code) VALUES (1, 'ABCDEFG')")
	table := c.key("dbo.T")
	plan := c.plan(change.Change{Kind: change.AlterColumn, Table: table, AlterColumn: &change.ColumnChange{Column: "Code", Type: "varchar(2)", Default: "'z'"}})
	if !plan.CanRun || len(plan.Warnings) == 0 {
		t.Fatalf("plan %+v", plan)
	}
	outcome, err := c.core.RunPlan(testContext(t), plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.State != api.OutcomeRolledBack {
		t.Fatalf("outcome %s: %s %+v", outcome.State, outcome.Summary, outcome.Steps)
	}
	var states []string
	for _, step := range outcome.Steps {
		states = append(states, string(step.State))
	}
	if got := strings.Join(states, " "); !strings.Contains(got, "rolled-back failed") {
		t.Errorf("steps: %s", got)
	}
	if got := c.ask("SELECT CONCAT(d.name, ' ', c.max_length, ' ', @@TRANCOUNT) FROM sys.columns c JOIN sys.default_constraints d ON d.object_id = c.default_object_id WHERE c.object_id = OBJECT_ID('dbo.T') AND c.name = 'Code'"); got != "DF_T_Code 10 0" {
		t.Errorf("after the failure: %s", got)
	}
	if got := c.ask("SELECT Code FROM dbo.T"); got != "ABCDEFG" {
		t.Errorf("the value: %s", got)
	}
}

// Another session changes the table between the plan and the run: the run is
// refused, nothing is changed, and a new plan is the way on.
func TestChangeRefusedWhenTheTableChanged(t *testing.T) {
	c := startChanges(t, "E2E_Change_Moved",
		"CREATE TABLE dbo.T (Id int NOT NULL PRIMARY KEY)")
	table := c.key("dbo.T")
	plan := c.plan(change.Change{Kind: change.AddColumn, Table: table, AddColumn: &change.Column{Name: "Mine", Type: "int", Nullable: true}})
	time.Sleep(50 * time.Millisecond) // modify_date counts in milliseconds
	run(t, c.server, c.dbName, "ALTER TABLE dbo.T ADD Theirs int NULL")
	outcome, err := c.core.RunPlan(testContext(t), plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.State != api.OutcomeRefused || !outcome.Replan || !strings.Contains(outcome.Summary, "has changed since this plan was made") {
		t.Fatalf("outcome %+v", outcome)
	}
	if got := c.ask("SELECT COL_LENGTH('dbo.T', 'Mine')"); got != "NULL" {
		t.Errorf("the change was made: %s", got)
	}
	// Planned again from the table as it is now, it runs.
	c.apply(change.Change{Kind: change.AddColumn, Table: table, AddColumn: &change.Column{Name: "Mine", Type: "int", Nullable: true}})
}

// A database that is read-only in Troth gets a plan to read and copy, but no
// run.
func TestChangeReadOnlyRefuses(t *testing.T) {
	c := startChanges(t, "E2E_Change_ReadOnly", "CREATE TABLE dbo.T (Id int NOT NULL PRIMARY KEY)")
	c.setAccess(c.profile, c.dbName, model.AccessReadOnly)
	table := c.key("dbo.T")
	plan := c.plan(change.Change{Kind: change.AddColumn, Table: table, AddColumn: &change.Column{Name: "X", Type: "int", Nullable: true}})
	if plan.CanRun || plan.ID != "" || !strings.Contains(plan.NoRun, "read-only") || plan.Script == "" {
		t.Fatalf("plan %+v", plan)
	}
	outcome, err := c.core.RunPlan(testContext(t), "plan-from-elsewhere")
	if err != nil || outcome.State != api.OutcomeRefused {
		t.Errorf("outcome %+v, %v", outcome, err)
	}
	if got := c.ask("SELECT COL_LENGTH('dbo.T', 'X')"); got != "NULL" {
		t.Errorf("the change was made: %s", got)
	}
}
