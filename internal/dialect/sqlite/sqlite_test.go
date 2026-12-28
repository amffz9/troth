package sqlite

import (
	"strings"
	"testing"

	"troth/internal/change"
	ct "troth/internal/change/changetest"
)

func orders() change.Current { return ct.Orders("") }

var rebuilt = map[change.Kind]bool{
	change.AlterColumn: true, change.AddPrimaryKey: true, change.DropPrimaryKey: true, change.AddUnique: true, change.DropUnique: true,
	change.AddForeignKey: true, change.DropForeignKey: true, change.AddCheck: true, change.DropCheck: true,
}

// What SQLite's ALTER TABLE can do is direct; the rest is a rebuild, a
// script without Run, as the operations list says.
func TestEveryOperationPlans(t *testing.T) {
	for _, c := range ct.Every("") {
		plan := ct.Plan(t, Changes{}, c, orders())
		want := change.Direct
		if rebuilt[c.Kind] {
			want = change.ScriptOnly
		}
		if plan.Mark != want {
			t.Errorf("%s: mark %s, want %s", c.Kind, plan.Mark, want)
		}
		if support := change.SupportOf(Changes{}, c.Kind); support.Mark != want {
			t.Errorf("%s: listed as %s, planned as %s", c.Kind, support.Mark, want)
		}
	}
}

// A rebuild keeps every value: it copies each column by name, builds the
// indexes again, checks the foreign keys, and lists what it leaves behind.
func TestRebuildKeepsValues(t *testing.T) {
	plan := ct.Plan(t, Changes{}, change.Change{Kind: change.AlterColumn, Table: ct.Table(),
		AlterColumn: &change.ColumnChange{Column: "Number", Type: "text", Nullable: true}}, orders())
	if plan.Mark != change.ScriptOnly || plan.Why == "" || plan.Reverse != "" {
		t.Fatalf("mark %s, why %q, reverse %q", plan.Mark, plan.Why, plan.Reverse)
	}
	ct.Has(t, "rebuild", plan.Script,
		"PRAGMA foreign_keys = OFF;", "BEGIN;",
		`CREATE TABLE "Orders__troth_new"`, `"Number" text,`, `"CreatedAt" timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP`,
		`CONSTRAINT "CK_Orders_Total" CHECK (Total >= 0)`, `FOREIGN KEY ("CustomerId") REFERENCES "Customers" ("Id") ON DELETE CASCADE`,
		`INSERT INTO "Orders__troth_new" ("Id", "Number", "CustomerId", "CreatedAt", "Total")`,
		`SELECT "Id", "Number", "CustomerId", "CreatedAt", "Total" FROM "Orders";`,
		`DROP TABLE "Orders";`, `ALTER TABLE "Orders__troth_new" RENAME TO "Orders";`,
		`CREATE INDEX "IX_Orders_Customer" ON "Orders" ("CustomerId", "CreatedAt" DESC);`,
		`PRAGMA foreign_key_check("Orders");`, "COMMIT;", "PRAGMA foreign_keys = ON;")
	for _, part := range []string{"IX_Orders_Customer", "trg_Orders_Audit", "Views"} {
		if !ct.AnyHas(plan.Warnings, part) {
			t.Errorf("no warning naming %s: %q", part, plan.Warnings)
		}
	}
	for _, warning := range plan.Warnings {
		if strings.HasPrefix(warning, " ") || warning == "" {
			t.Errorf("a warning without words: %q", warning)
		}
	}
}

// A column that an index uses cannot be dropped in place: the rebuild drops
// the index with it and says so.
func TestDropColumnUsedByAnIndexRebuilds(t *testing.T) {
	plan := ct.Plan(t, Changes{}, change.Change{Kind: change.DropColumn, Table: ct.Table(), DropColumn: &change.Named{Name: "CustomerId"}}, orders())
	if plan.Mark != change.ScriptOnly {
		t.Fatalf("mark %s", plan.Mark)
	}
	if strings.Contains(plan.Script, `CREATE INDEX "IX_Orders_Customer"`) || strings.Contains(plan.Script, `"CustomerId" integer`) {
		t.Errorf("the rebuild keeps what used the column:\n%s", plan.Script)
	}
	if !ct.AnyHas(plan.Warnings, "index IX_Orders_Customer") || !ct.AnyHas(plan.Warnings, "foreign key FK_Orders_Customers") {
		t.Errorf("warnings do not name what goes: %q", plan.Warnings)
	}
}

func TestRefusals(t *testing.T) {
	cases := []change.Change{
		{Kind: change.AddColumn, Table: ct.Table(), AddColumn: &change.Column{Name: "X", Type: "integer"}},
		{Kind: change.AddColumn, Table: ct.Table(), AddColumn: &change.Column{Name: "X", Type: "integer", Nullable: true, Identity: &change.Identity{}}},
		{Kind: change.CreateTable, CreateTable: &change.NewTable{Name: "T", Columns: []change.Column{{Name: "Id", Type: "text", Identity: &change.Identity{}}}, PrimaryKey: []string{"Id"}}},
		{Kind: change.CreateIndex, Table: ct.Table(), CreateIndex: &change.Index{Columns: []change.IndexColumn{{Name: "Number"}}, Include: []string{"Total"}}},
	}
	for _, c := range cases {
		if _, problems := (Changes{}).Plan(c, orders()); len(problems) == 0 {
			t.Errorf("%s %+v: no problem", c.Kind, c)
		}
	}
}

// A rebuilt table keeps STRICT and WITHOUT ROWID, and gets no name that only
// the adapter gave a key.
func TestCreateTableKeepsItsOptions(t *testing.T) {
	s := shape{
		columns:     []shapeColumn{{name: "Id", typ: "integer"}},
		primary:     []string{"Id"},
		foreignKeys: []foreignKey{{columns: []string{"Id"}, refTable: "Other", refColumns: []string{"Id"}}},
		options:     []string{"WITHOUT ROWID", "STRICT"},
	}
	text := s.createTable(`"T__troth_new`")
	for _, want := range []string{") WITHOUT ROWID, STRICT;", "    PRIMARY KEY (`"Id`")", "    FOREIGN KEY (`"Id`") REFERENCES `"Other`" (`"Id`")"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
}
