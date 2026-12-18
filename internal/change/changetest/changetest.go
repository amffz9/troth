// Package changetest holds a table, as Troth reads one, for the tests of the
// dialects that write structure changes.
package changetest

import (
	"os"
	"strings"
	"testing"

	"troth/internal/change"
	m "troth/internal/model"
)

// Orders is a table with an identity key, a column with a named default, an
// index that uses two columns, a check and a foreign key, in schema dbo.
func Orders(schema string) change.Current {
	key := m.ObjectKey{DB: "d", Class: m.ClassTable, ID: "100", Created: "2026-11-01T09:00:00.000"}
	column := func(ordinal int, name, typ string, nullable bool) m.Column {
		return m.Column{Key: m.ObjectKey{DB: "d", Class: m.ClassColumn, ID: string(rune('0' + ordinal)), Parent: "100"}, Ordinal: ordinal, Name: name,
			Type: typ, Nullable: nullable, Default: m.Definition{State: m.DefAbsent}, Computed: m.Definition{State: m.DefAbsent}}
	}
	id := column(1, "Id", "integer", false)
	id.Identity = &m.Identity{Seed: "1", Increment: "1"}
	number := column(2, "Number", "varchar(20)", false)
	customer := column(3, "CustomerId", "integer", true)
	created := column(4, "CreatedAt", "timestamp", false)
	created.Default = m.Definition{State: m.DefPresent, Text: "CURRENT_TIMESTAMP"}
	created.DefaultName = "DF_Orders_CreatedAt"
	total := column(5, "Total", "numeric(12,2)", false)
	total.Default = m.Definition{State: m.DefPresent, Text: "0"}
	detail := &m.ObjectDetail{
		Object:  m.Object{Key: key, Schema: schema, Name: "Orders", ModifiedHint: "2026-12-01T10:00:00.000"},
		Columns: []m.Column{id, number, customer, created, total},
		Indexes: []m.Index{
			{Key: m.ObjectKey{Class: m.ClassIndex, ID: "1", Parent: "100"}, Name: "PK_Orders", Unique: true, PrimaryKey: true,
				Parts: []m.IndexPart{{Kind: m.PartColumn, Text: "Id"}}, Filter: m.Definition{State: m.DefAbsent}},
			{Key: m.ObjectKey{Class: m.ClassIndex, ID: "2", Parent: "100"}, Name: "IX_Orders_Customer",
				Parts: []m.IndexPart{{Kind: m.PartColumn, Text: "CustomerId"}, {Kind: m.PartColumn, Text: "CreatedAt", Descending: true}}, Filter: m.Definition{State: m.DefAbsent}},
		},
		Checks:   []m.Check{{Name: "CK_Orders_Total", Definition: m.Definition{State: m.DefPresent, Text: "(Total >= 0)"}}},
		Triggers: []m.Trigger{{Name: "trg_Orders_Audit"}},
	}
	edge := m.Edge{Name: "FK_Orders_Customers", From: m.EdgeEnd{State: m.EndResolved, Key: key, Schema: schema, Name: "Orders", Columns: []string{"CustomerId"}},
		To: m.EdgeEnd{State: m.EndResolved, Schema: schema, Name: "Customers", Columns: []string{"Id"}}, OnDelete: "CASCADE", OnUpdate: "NO_ACTION", Trusted: true}
	return change.Current{Database: "Shop", Detail: detail, ForeignKeys: []m.Edge{edge}, Coverage: m.CoverageFull}
}

// Table is the key of Orders.
func Table() *m.ObjectKey {
	key := Orders("").Detail.Object.Key
	return &key
}

// Plan plans a change that must have no problems.
func Plan(t *testing.T, d change.Dialect, c change.Change, at change.Current) change.Plan {
	t.Helper()
	plan, problems := d.Plan(c, at)
	if len(problems) > 0 {
		t.Fatalf("%s: unexpected problems %+v", c.Kind, problems)
	}
	if os.Getenv("TROTH_SHOW_PLANS") != "" {
		t.Logf("%s [%s] %s\n%s\nwarnings: %q\nreverse:\n%s", plan.Title, plan.Mark, plan.Why, plan.Script, plan.Warnings, plan.Reverse)
	}
	return plan
}

// Has reports text that lacks a part.
func Has(t *testing.T, what, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%s lacks %q:\n%s", what, part, text)
		}
	}
}

// AnyHas reports whether one of the texts holds part.
func AnyHas(texts []string, part string) bool {
	for _, text := range texts {
		if strings.Contains(text, part) {
			return true
		}
	}
	return false
}

// Every is one change of every kind on Orders, valid on every engine.
func Every(schema string) []change.Change {
	table := Table()
	return []change.Change{
		{Kind: change.CreateTable, CreateTable: &change.NewTable{Schema: schema, Name: "Notes", PrimaryKey: []string{"Id"},
			Columns: []change.Column{{Name: "Id", Type: "integer", Identity: &change.Identity{}}, {Name: "Body", Type: "varchar(200)", Nullable: true}}}},
		{Kind: change.RenameTable, Table: table, RenameTable: &change.Rename{NewName: "Orders2"}},
		{Kind: change.DropTable, Table: table},
		{Kind: change.AddColumn, Table: table, AddColumn: &change.Column{Name: "Note", Type: "varchar(50)", Nullable: true}},
		{Kind: change.AlterColumn, Table: table, AlterColumn: &change.ColumnChange{Column: "Number", Type: "varchar(40)", Nullable: true}},
		{Kind: change.RenameColumn, Table: table, RenameColumn: &change.ColumnRename{Column: "Number", NewName: "OrderNumber"}},
		{Kind: change.DropColumn, Table: table, DropColumn: &change.Named{Name: "Number"}},
		{Kind: change.DropPrimaryKey, Table: table, Drop: &change.Named{Name: "PK_Orders"}},
		{Kind: change.AddUnique, Table: table, AddKey: &change.Key{Columns: []string{"Number"}}},
		{Kind: change.AddForeignKey, Table: table, AddForeignKey: &change.ForeignKey{Columns: []string{"CustomerId"}, RefSchema: schema, RefTable: "People", RefColumns: []string{"Id"}, OnDelete: "CASCADE"}},
		{Kind: change.DropForeignKey, Table: table, Drop: &change.Named{Name: "FK_Orders_Customers"}},
		{Kind: change.AddCheck, Table: table, AddCheck: &change.Check{Name: "CK_Orders_Number", Expression: "Number <> ''"}},
		{Kind: change.DropCheck, Table: table, Drop: &change.Named{Name: "CK_Orders_Total"}},
		{Kind: change.CreateIndex, Table: table, CreateIndex: &change.Index{Columns: []change.IndexColumn{{Name: "Number"}, {Name: "CreatedAt", Descending: true}}}},
		{Kind: change.DropIndex, Table: table, Drop: &change.Named{Name: "IX_Orders_Customer"}},
	}
}

// WithoutPrimaryKey is Orders with no primary key, for adding one.
func WithoutPrimaryKey(at change.Current) change.Current {
	detail := *at.Detail
	detail.Indexes = detail.Indexes[1:]
	at.Detail = &detail
	return at
}
