package mysql

import (
	"strings"
	"testing"

	"troth/internal/change"
	ct "troth/internal/change/changetest"
)

func orders() change.Current { return ct.Orders("") }

// Every operation is planned, and every statement is a step of its own that
// MySQL keeps when it ends: there is no transaction around them.
func TestEveryOperationPlans(t *testing.T) {
	for _, c := range ct.Every("") {
		plan := ct.Plan(t, Changes{}, c, orders())
		if plan.Mark != change.Direct {
			t.Errorf("%s: mark %s", c.Kind, plan.Mark)
		}
		for _, step := range plan.Steps {
			if step.InTransaction {
				t.Errorf("%s: step %q in a transaction", c.Kind, step.About)
			}
		}
		if strings.Contains(plan.Script, "BEGIN") || strings.Contains(plan.Script, "START TRANSACTION") {
			t.Errorf("%s: a transaction:\n%s", c.Kind, plan.Script)
		}
	}
	plan := ct.Plan(t, Changes{}, change.Change{Kind: change.CreateTable, CreateTable: ct.Every("")[0].CreateTable}, orders())
	ct.Has(t, "create", plan.Script, "CREATE TABLE `Notes`", "`Id` integer NOT NULL AUTO_INCREMENT", "PRIMARY KEY (`Id`)")
}

// A type change restates the whole column: its NULL, default and collation.
func TestModifyRestatesTheColumn(t *testing.T) {
	at := orders()
	at.Detail.Columns[1].Collation = "utf8mb4_bin"
	plan := ct.Plan(t, Changes{}, change.Change{Kind: change.AlterColumn, Table: ct.Table(),
		AlterColumn: &change.ColumnChange{Column: "Number", Type: "varchar(10)", Default: "'x'"}}, at)
	ct.Has(t, "modify", plan.Script, "ALTER TABLE `Orders` MODIFY COLUMN `Number` varchar(10) COLLATE utf8mb4_bin NOT NULL DEFAULT 'x';")
	if !ct.AnyHas(plan.Warnings, "MODIFY COLUMN restates") {
		t.Errorf("no warning about restating: %q", plan.Warnings)
	}
	if !ct.AnyHas(plan.Warnings, "10") {
		t.Errorf("no warning about narrowing: %q", plan.Warnings)
	}
}

// A plan of more than one statement says that each is kept on its own.
func TestStepsAreKeptOneByOne(t *testing.T) {
	plan := ct.Plan(t, Changes{}, change.Change{Kind: change.AlterColumn, Table: ct.Table(),
		AlterColumn: &change.ColumnChange{Column: "Total", Type: "numeric(14,2)", Default: "0"}}, orders())
	if len(plan.Steps) > 1 && !ct.AnyHas(plan.Warnings, "kept") {
		t.Errorf("steps %d without a warning: %q", len(plan.Steps), plan.Warnings)
	}
}

func TestRefusals(t *testing.T) {
	cases := []change.Change{
		{Kind: change.CreateTable, CreateTable: &change.NewTable{Name: "T", Columns: []change.Column{{Name: "Id", Type: "int", Identity: &change.Identity{Increment: "2"}}}, PrimaryKey: []string{"Id"}}},
		{Kind: change.CreateTable, CreateTable: &change.NewTable{Name: "T", Columns: []change.Column{{Name: "Id", Type: "int", Identity: &change.Identity{}}, {Name: "X", Type: "int"}}, PrimaryKey: []string{"X"}}},
		{Kind: change.CreateIndex, Table: ct.Table(), CreateIndex: &change.Index{Columns: []change.IndexColumn{{Name: "Number"}}, Include: []string{"Total"}}},
		{Kind: change.CreateIndex, Table: ct.Table(), CreateIndex: &change.Index{Columns: []change.IndexColumn{{Name: "Number"}}, Filter: "Total > 0"}},
	}
	for _, c := range cases {
		if _, problems := (Changes{}).Plan(c, orders()); len(problems) == 0 {
			t.Errorf("%s %+v: no problem", c.Kind, c)
		}
	}
	at := orders()
	at.Detail.Columns[3].Default.State = "hidden"
	if _, problems := (Changes{}).Plan(change.Change{Kind: change.AlterColumn, Table: ct.Table(),
		AlterColumn: &change.ColumnChange{Column: "CreatedAt", Type: "datetime"}}, at); len(problems) == 0 {
		t.Errorf("a hidden default is not refused")
	}
}

func TestQuotesNames(t *testing.T) {
	plan := ct.Plan(t, Changes{}, change.Change{Kind: change.AddColumn, Table: ct.Table(), AddColumn: &change.Column{Name: "a`b", Type: "int", Nullable: true}}, orders())
	ct.Has(t, "quoted", plan.Script, "`a``b`")
}

// A check is deleted with the statement the server's version has: DROP CHECK
// on MySQL, also before 8.0.19, and DROP CONSTRAINT on MariaDB, which has no
// DROP CHECK.
func TestDropCheckByServer(t *testing.T) {
	for version, want := range map[string]string{
		"8.0.17":              "DROP CHECK `ck_total`;",
		"8.4.3":               "DROP CHECK `ck_total`;",
		"11.4.2-MariaDB":      "DROP CONSTRAINT `ck_total`;",
		"10.6.18-MariaDB-log": "DROP CONSTRAINT `ck_total`;",
		"":                    "DROP CONSTRAINT `ck_total`;",
	} {
		w := &writer{}
		w.At.ServerVersion, w.table = version, "`Orders`"
		if got := w.dropCheck("ck_total"); !strings.HasSuffix(got, want) {
			t.Errorf("version %q: %s", version, got)
		}
	}
}
