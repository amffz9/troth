package tsql

import (
	"os"
	"strings"
	"testing"

	"troth/internal/change"
	m "troth/internal/model"
)

// The SQL Server dialect of structure changes. Each test is: the table as
// read, one change, and what the plan must say.

func current() change.Current {
	detail := orders()
	detail.Object.ModifiedHint = "2026-12-01T10:00:00.000"
	edge := trustedKey()
	edge.From.Key = detail.Object.Key
	return change.Current{Database: "Shop", Detail: &detail, ForeignKeys: []m.Edge{edge}, Coverage: m.CoverageFull}
}

func tableKey() *m.ObjectKey {
	key := orders().Object.Key
	return &key
}

func planOf(t *testing.T, c change.Change, at change.Current) change.Plan {
	t.Helper()
	plan, problems := Changes{}.Plan(c, at)
	if len(problems) > 0 {
		t.Fatalf("%s: unexpected problems %+v", c.Kind, problems)
	}
	if os.Getenv("TROTH_SHOW_PLANS") != "" {
		t.Logf("%s\n%s\nwarnings: %q\nreverse:\n%s", plan.Title, plan.Script, plan.Warnings, plan.Reverse)
	}
	return plan
}

func mustHave(t *testing.T, what, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%s lacks %q:\n%s", what, part, text)
		}
	}
}

func mustNotHave(t *testing.T, what, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if strings.Contains(text, part) {
			t.Errorf("%s has %q:\n%s", what, part, text)
		}
	}
}

// Every operation is planned, as a direct plan in one transaction whose
// first step checks the table under a lock.
func TestEveryOperationPlans(t *testing.T) {
	cases := []struct {
		change change.Change
		has    []string
	}{
		{change.Change{Kind: change.CreateTable, CreateTable: &change.NewTable{Schema: "dbo", Name: "Notes", PrimaryKey: []string{"Id"},
			Columns: []change.Column{{Name: "Id", Type: "int", Identity: &change.Identity{}}, {Name: "Text", Type: "nvarchar(200)", Nullable: true, Default: "N''"}}}},
			[]string{"CREATE TABLE [dbo].[Notes]", "[Id] int IDENTITY(1, 1) NOT NULL", "CONSTRAINT [DF_Notes_Text] DEFAULT (N'')", "CONSTRAINT [PK_Notes] PRIMARY KEY ([Id])"}},
		{change.Change{Kind: change.RenameTable, Table: tableKey(), RenameTable: &change.Rename{NewName: "Orders2"}},
			[]string{"EXEC sp_rename N'[dbo].[Orders]', N'Orders2';"}},
		{change.Change{Kind: change.DropTable, Table: tableKey()},
			[]string{"DROP TABLE [dbo].[Orders];"}},
		{change.Change{Kind: change.AddColumn, Table: tableKey(), AddColumn: &change.Column{Name: "Note", Type: "nvarchar(50)", Nullable: true}},
			[]string{"ALTER TABLE [dbo].[Orders] ADD [Note] nvarchar(50) NULL;"}},
		{change.Change{Kind: change.AlterColumn, Table: tableKey(), AlterColumn: &change.ColumnChange{Column: "Number", Type: "nvarchar(40)", Nullable: false}},
			[]string{"ALTER TABLE [dbo].[Orders] ALTER COLUMN [Number] nvarchar(40) NOT NULL;"}},
		{change.Change{Kind: change.RenameColumn, Table: tableKey(), RenameColumn: &change.ColumnRename{Column: "Number", NewName: "OrderNumber"}},
			[]string{"EXEC sp_rename N'[dbo].[Orders].[Number]', N'OrderNumber', N'COLUMN';"}},
		{change.Change{Kind: change.DropColumn, Table: tableKey(), DropColumn: &change.Named{Name: "Number"}},
			[]string{"ALTER TABLE [dbo].[Orders] DROP COLUMN [Number];"}},
		{change.Change{Kind: change.DropPrimaryKey, Table: tableKey(), Drop: &change.Named{Name: "PK_Orders"}},
			[]string{"ALTER TABLE [dbo].[Orders] DROP CONSTRAINT [PK_Orders];"}},
		{change.Change{Kind: change.AddUnique, Table: tableKey(), AddKey: &change.Key{Columns: []string{"Number"}}},
			[]string{"ALTER TABLE [dbo].[Orders] ADD CONSTRAINT [UQ_Orders_Number] UNIQUE ([Number]);"}},
		{change.Change{Kind: change.AddForeignKey, Table: tableKey(), AddForeignKey: &change.ForeignKey{Columns: []string{"CustomerId"}, RefSchema: "dbo", RefTable: "People", RefColumns: []string{"Id"}, OnDelete: "CASCADE"}},
			[]string{"FOREIGN KEY ([CustomerId])", "REFERENCES [dbo].[People] ([Id]) ON DELETE CASCADE;"}},
		{change.Change{Kind: change.DropForeignKey, Table: tableKey(), Drop: &change.Named{Name: "FK_Orders_Customers"}},
			[]string{"ALTER TABLE [dbo].[Orders] DROP CONSTRAINT [FK_Orders_Customers];"}},
		{change.Change{Kind: change.AddCheck, Table: tableKey(), AddCheck: &change.Check{Name: "CK_Orders_Number", Expression: "LEN([Number]) > 0"}},
			[]string{"ALTER TABLE [dbo].[Orders] ADD CONSTRAINT [CK_Orders_Number] CHECK (LEN([Number]) > 0);"}},
		{change.Change{Kind: change.DropCheck, Table: tableKey(), Drop: &change.Named{Name: "CK_Orders_Total"}},
			[]string{"ALTER TABLE [dbo].[Orders] DROP CONSTRAINT [CK_Orders_Total];"}},
		{change.Change{Kind: change.CreateIndex, Table: tableKey(), CreateIndex: &change.Index{Columns: []change.IndexColumn{{Name: "Number"}, {Name: "CreatedAt", Descending: true}}, Include: []string{"Total"}, Filter: "[Number] IS NOT NULL"}},
			[]string{"CREATE NONCLUSTERED INDEX [IX_Orders_Number_CreatedAt] ON [dbo].[Orders] ([Number] ASC, [CreatedAt] DESC) INCLUDE ([Total]) WHERE [Number] IS NOT NULL;"}},
		{change.Change{Kind: change.DropIndex, Table: tableKey(), Drop: &change.Named{Name: "IX_Orders_Customer"}},
			[]string{"DROP INDEX [IX_Orders_Customer] ON [dbo].[Orders];"}},
	}
	for _, c := range cases {
		plan := planOf(t, c.change, current())
		if plan.Mark != change.Direct {
			t.Errorf("%s: mark %s (%s), want direct", c.change.Kind, plan.Mark, plan.Why)
			continue
		}
		mustHave(t, string(c.change.Kind), plan.Script, c.has...)
		mustHave(t, string(c.change.Kind), plan.Script, "SET XACT_ABORT ON;", "BEGIN TRANSACTION;", "COMMIT TRANSACTION;")
		if len(plan.Steps) < 3 || plan.Steps[0].Role != change.RoleBegin || plan.Steps[len(plan.Steps)-1].Role != change.RoleCommit {
			t.Errorf("%s: steps %+v", c.change.Kind, plan.Steps)
		}
		for _, step := range plan.Steps {
			if !step.InTransaction {
				t.Errorf("%s: step %q outside the transaction", c.change.Kind, step.About)
			}
		}
		if c.change.Kind != change.CreateTable {
			mustHave(t, string(c.change.Kind), plan.Steps[0].SQL, "OBJECT_ID(N'[dbo].[Orders]', N'U') <> 100", "WITH (TABLOCKX, HOLDLOCK)",
				"modify_date", "2026-12-01T10:00:00.000", "THROW 50001")
		}
	}
	// The primary key needs the table without one.
	at := current()
	at.Detail.Indexes = at.Detail.Indexes[1:]
	plan := planOf(t, change.Change{Kind: change.AddPrimaryKey, Table: tableKey(), AddKey: &change.Key{Columns: []string{"Id"}}}, at)
	mustHave(t, "add primary key", plan.Script, "ALTER TABLE [dbo].[Orders] ADD CONSTRAINT [PK_Orders] PRIMARY KEY ([Id]);")
}

// A default constraint is dropped by its name before the column's type
// changes, and made again after.
func TestTypeChangeDropsDefaultByName(t *testing.T) {
	plan := planOf(t, change.Change{Kind: change.AlterColumn, Table: tableKey(),
		AlterColumn: &change.ColumnChange{Column: "CreatedAt", Type: "datetime2(7)", Default: "sysutcdatetime()"}}, current())
	if plan.Mark != change.Direct {
		t.Fatalf("mark %s: %s", plan.Mark, plan.Why)
	}
	drop := strings.Index(plan.Script, "DROP CONSTRAINT [DF_Orders_CreatedAt]")
	alter := strings.Index(plan.Script, "ALTER COLUMN [CreatedAt] datetime2(7)")
	add := strings.Index(plan.Script, "ADD CONSTRAINT [DF_Orders_CreatedAt] DEFAULT (sysutcdatetime()) FOR [CreatedAt]")
	if drop < 0 || alter < drop || add < alter {
		t.Fatalf("want drop, alter, add in that order:\n%s", plan.Script)
	}
	mustHave(t, "plan", plan.Script, "NOT NULL")
}

// Dropping a column drops its default by name first.
func TestDropColumnDropsItsDefault(t *testing.T) {
	plan := planOf(t, change.Change{Kind: change.DropColumn, Table: tableKey(), DropColumn: &change.Named{Name: "CreatedAt"}}, current())
	drop := strings.Index(plan.Script, "DROP CONSTRAINT [DF_Orders_CreatedAt]")
	column := strings.Index(plan.Script, "DROP COLUMN [CreatedAt]")
	if drop < 0 || column < drop {
		t.Fatalf("want the default dropped before the column:\n%s", plan.Script)
	}
	if !anyHas(plan.Warnings, "value") {
		t.Errorf("no warning about lost values: %q", plan.Warnings)
	}
	if !anyHas(plan.Warnings, "IX_Orders_Customer") {
		t.Errorf("no warning that the index uses the column: %q", plan.Warnings)
	}
}

// A default whose name could not be read makes the plan a script only: the
// script finds the name itself, and says so.
func TestUnknownDefaultNameIsScriptOnly(t *testing.T) {
	plan := planOf(t, change.Change{Kind: change.DropColumn, Table: tableKey(), DropColumn: &change.Named{Name: "Total"}}, current())
	if plan.Mark != change.ScriptOnly || plan.Why == "" {
		t.Fatalf("mark %s, why %q", plan.Mark, plan.Why)
	}
	mustHave(t, "script", plan.Script, "sys.default_constraints", "QUOTENAME(@default)", "DROP COLUMN [Total]")
	if plan.Reverse != "" {
		t.Errorf("a script-only plan offers a reverse script")
	}
}

// Adding identity to a column that exists rebuilds the table; Troth does not
// run that.
func TestAddIdentityIsAScriptWithoutRun(t *testing.T) {
	at := current()
	for i := range at.Detail.Columns {
		at.Detail.Columns[i].Identity = nil
	}
	plan := planOf(t, change.Change{Kind: change.AlterColumn, Table: tableKey(),
		AlterColumn: &change.ColumnChange{Column: "Id", Type: "bigint", AddIdentity: &change.Identity{Seed: "1", Increment: "1"}}}, at)
	if plan.Mark != change.ScriptOnly {
		t.Fatalf("mark %s", plan.Mark)
	}
	mustHave(t, "rebuild", plan.Script, "SET IDENTITY_INSERT", "INSERT INTO", "[Orders__troth_copy]", "IDENTITY(1,1)",
		"CONSTRAINT [FK_Orders_Customers] FOREIGN KEY")
	if !anyHas(plan.Warnings, "trg") {
		t.Errorf("no warning about the trigger: %q", plan.Warnings)
	}
}

// Warnings say in words what may be lost or fail.
func TestWarningsAboutData(t *testing.T) {
	narrow := planOf(t, change.Change{Kind: change.AlterColumn, Table: tableKey(), AlterColumn: &change.ColumnChange{Column: "Number", Type: "nvarchar(10)"}}, current())
	if !anyHas(narrow.Warnings, "longer than 10") {
		t.Errorf("narrowing: %q", narrow.Warnings)
	}
	at := current()
	at.Detail.Columns[1].Nullable = true // Number
	notNull := planOf(t, change.Change{Kind: change.AlterColumn, Table: tableKey(), AlterColumn: &change.ColumnChange{Column: "Number", Type: "nvarchar(20)"}}, at)
	if !anyHas(notNull.Warnings, "NULL") {
		t.Errorf("NOT NULL: %q", notNull.Warnings)
	}
	drop := planOf(t, change.Change{Kind: change.DropTable, Table: tableKey()}, current())
	if len(drop.Warnings) == 0 || drop.Reverse != "" {
		t.Errorf("drop table: warnings %q, reverse %q", drop.Warnings, drop.Reverse)
	}
}

// A reverse script is offered only where nothing is lost, and is not called
// an undo.
func TestReverseOnlyWhereNothingIsLost(t *testing.T) {
	add := planOf(t, change.Change{Kind: change.AddColumn, Table: tableKey(), AddColumn: &change.Column{Name: "Note", Type: "int", Nullable: true}}, current())
	mustHave(t, "reverse", add.Reverse, "DROP COLUMN [Note]", "not an undo")
	index := planOf(t, change.Change{Kind: change.DropIndex, Table: tableKey(), Drop: &change.Named{Name: "IX_Orders_Customer"}}, current())
	mustHave(t, "reverse of a dropped index", index.Reverse, "CREATE NONCLUSTERED INDEX [IX_Orders_Customer]")
	column := planOf(t, change.Change{Kind: change.DropColumn, Table: tableKey(), DropColumn: &change.Named{Name: "Number"}}, current())
	if column.Reverse != "" {
		t.Errorf("dropping a column offers a reverse script:\n%s", column.Reverse)
	}
	for _, text := range []string{add.Reverse, add.ReverseNote, index.ReverseNote} {
		mustNotHave(t, "reverse", strings.ToLower(text), "undo the", "to undo")
	}
}

// Inputs that cannot be used come back as problems with plain words.
func TestProblems(t *testing.T) {
	cases := []struct {
		change change.Change
		field  string
	}{
		{change.Change{Kind: change.AddColumn, Table: tableKey(), AddColumn: &change.Column{Name: "Number", Type: "int"}}, "name"},
		{change.Change{Kind: change.AddColumn, Table: tableKey(), AddColumn: &change.Column{Name: "X", Type: "int; DROP TABLE x"}}, "type"},
		{change.Change{Kind: change.AddColumn, Table: tableKey(), AddColumn: &change.Column{Name: "X", Type: "int", Default: "1) --"}}, "default"},
		{change.Change{Kind: change.DropColumn, Table: tableKey(), DropColumn: &change.Named{Name: "Missing"}}, "name"},
		{change.Change{Kind: change.AddPrimaryKey, Table: tableKey(), AddKey: &change.Key{Columns: []string{"Id"}}}, ""},
		{change.Change{Kind: change.AddForeignKey, Table: tableKey(), AddForeignKey: &change.ForeignKey{Columns: []string{"CustomerId", "Id"}, RefTable: "People", RefColumns: []string{"Id"}}}, "refColumns"},
		{change.Change{Kind: change.AlterColumn, Table: tableKey(), AlterColumn: &change.ColumnChange{Column: "Number", Type: "nvarchar(20)"}}, ""},
		{change.Change{Kind: change.DropIndex, Table: tableKey(), Drop: &change.Named{Name: "PK_Orders"}}, ""},
	}
	for _, c := range cases {
		_, problems := Changes{}.Plan(c.change, current())
		if len(problems) == 0 {
			t.Errorf("%s %+v: no problem", c.change.Kind, c.change)
			continue
		}
		if c.field != "" && !hasField(problems, c.field) {
			t.Errorf("%s: problems %+v, want one about %s", c.change.Kind, problems, c.field)
		}
		for _, problem := range problems {
			if problem.Text == "" || !strings.HasSuffix(problem.Text, ".") {
				t.Errorf("%s: problem without plain words: %+v", c.change.Kind, problem)
			}
		}
	}
}

// Names with brackets and quotes are quoted wherever they appear.
func TestNamesAreQuoted(t *testing.T) {
	plan := planOf(t, change.Change{Kind: change.AddColumn, Table: tableKey(), AddColumn: &change.Column{Name: "a]b'c", Type: "int", Nullable: true}}, current())
	mustHave(t, "plan", plan.Script, "[a]]b'c]")
	rename := planOf(t, change.Change{Kind: change.RenameTable, Table: tableKey(), RenameTable: &change.Rename{NewName: "it's"}}, current())
	mustHave(t, "rename", rename.Script, "N'it''s'")
}

func TestEveryKindHasSupport(t *testing.T) {
	for _, kind := range change.Kinds {
		if change.SupportOf(Changes{}, kind).Note == "Troth does not know this change." {
			t.Errorf("no support entry for %s", kind)
		}
	}
}

func anyHas(texts []string, part string) bool {
	for _, text := range texts {
		if strings.Contains(text, part) {
			return true
		}
	}
	return false
}

func hasField(problems []change.Problem, field string) bool {
	for _, problem := range problems {
		if problem.Field == field || strings.HasPrefix(problem.Field, field) {
			return true
		}
	}
	return false
}
