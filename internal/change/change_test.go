package change_test

import (
	"encoding/json"
	"strings"
	"testing"

	"troth/internal/change"
	ct "troth/internal/change/changetest"
)

var features = change.Features{Schemas: true, Actions: []string{"NO ACTION", "CASCADE"}, Include: true, Filter: true, Descending: true, Identity: true, MaxName: 128}

// Text that would end a statement or hide the rest of it is refused before
// any SQL is written.
func TestTypeAndExpressionText(t *testing.T) {
	good := []string{"int", "nvarchar(max)", "decimal(12, 2)", "varchar(20) COLLATE Latin1_General_CI_AS"}
	for _, text := range good {
		if problem := change.TypeProblem(text); problem != "" {
			t.Errorf("TypeProblem(%q) = %q", text, problem)
		}
	}
	bad := []string{"", "int; DROP TABLE x", "int -- x", "int /* x */", "decimal(12", "int)", "varchar(10)\nGO"}
	for _, text := range bad {
		if change.TypeProblem(text) == "" {
			t.Errorf("TypeProblem(%q) accepts it", text)
		}
	}
	for _, text := range []string{"0", "N'a;b'", "getdate()", "[Total] >= 0 AND [Total] < 10"} {
		if problem := change.ExpressionProblem(text); problem != "" {
			t.Errorf("ExpressionProblem(%q) = %q", text, problem)
		}
	}
	for _, text := range []string{"1); DROP TABLE x; --", "'open", "(1", "1 -- x", "1;"} {
		if change.ExpressionProblem(text) == "" {
			t.Errorf("ExpressionProblem(%q) accepts it", text)
		}
	}
}

func TestValidate(t *testing.T) {
	at := ct.Orders("dbo")
	table := ct.Table()
	cases := []struct {
		change change.Change
		field  string
	}{
		{change.Change{Kind: "make-coffee"}, ""},
		{change.Change{Kind: change.AddColumn, Table: table}, ""},
		{change.Change{Kind: change.AddColumn, Table: table, AddColumn: &change.Column{Name: "X", Type: "int"}, DropColumn: &change.Named{Name: "Y"}}, ""},
		{change.Change{Kind: change.AddColumn, AddColumn: &change.Column{Name: "X", Type: "int"}}, ""},
		{change.Change{Kind: change.AddColumn, Table: table, AddColumn: &change.Column{Name: "", Type: "int"}}, "name"},
		{change.Change{Kind: change.AddColumn, Table: table, AddColumn: &change.Column{Name: "number", Type: "int"}}, "name"},
		{change.Change{Kind: change.AddColumn, Table: table, AddColumn: &change.Column{Name: strings.Repeat("x", 129), Type: "int"}}, "name"},
		{change.Change{Kind: change.CreateTable, CreateTable: &change.NewTable{Schema: "dbo", Name: "T"}}, "columns"},
		{change.Change{Kind: change.CreateTable, CreateTable: &change.NewTable{Schema: "dbo", Name: "T", Columns: []change.Column{{Name: "A", Type: "int"}, {Name: "a", Type: "int"}}}}, "columns.1.name"},
		{change.Change{Kind: change.CreateTable, CreateTable: &change.NewTable{Schema: "dbo", Name: "T", Columns: []change.Column{{Name: "A", Type: "int", Nullable: true}}, PrimaryKey: []string{"A"}}}, "columns.0.nullable"},
		{change.Change{Kind: change.RenameColumn, Table: table, RenameColumn: &change.ColumnRename{Column: "Nope", NewName: "X"}}, "column"},
		{change.Change{Kind: change.AddForeignKey, Table: table, AddForeignKey: &change.ForeignKey{Columns: []string{"CustomerId"}, RefSchema: "dbo", RefTable: "P", RefColumns: []string{"Id"}, OnDelete: "EXPLODE"}}, "onDelete"},
		{change.Change{Kind: change.CreateIndex, Table: table, CreateIndex: &change.Index{Name: "IX_Orders_Customer", Columns: []change.IndexColumn{{Name: "Number"}}}}, "name"},
		{change.Change{Kind: change.CreateIndex, Table: table, CreateIndex: &change.Index{}}, "columns"},
		{change.Change{Kind: change.DropCheck, Table: table, Drop: &change.Named{Name: "CK_None"}}, "name"},
		{change.Change{Kind: change.DropIndex, Table: table, Drop: &change.Named{Name: "PK_Orders"}}, "name"},
		{change.Change{Kind: change.AddPrimaryKey, Table: table, AddKey: &change.Key{Columns: []string{"Id"}}}, ""},
	}
	for _, c := range cases {
		problems := change.Validate(c.change, features, at)
		if len(problems) == 0 {
			t.Errorf("%s %+v: no problem", c.change.Kind, c.change)
			continue
		}
		found := c.field == ""
		for _, problem := range problems {
			if problem.Field == c.field {
				found = true
			}
			if problem.Text == "" || !strings.HasSuffix(problem.Text, ".") {
				t.Errorf("%s: problem without plain words: %+v", c.change.Kind, problem)
			}
		}
		if !found {
			t.Errorf("%s: problems %+v, want one on %q", c.change.Kind, problems, c.field)
		}
	}
	for _, c := range ct.Every("dbo") {
		if problems := change.Validate(c, features, at); len(problems) > 0 {
			t.Errorf("%s: %+v", c.Kind, problems)
		}
	}
}

// The window sends a change as JSON; unknown kinds come back as a problem,
// not a panic.
func TestChangeJSON(t *testing.T) {
	var c change.Change
	if err := json.Unmarshal([]byte(`{"kind":"add-column","table":{"db":"d","class":"table","id":"100"},"addColumn":{"name":"X","type":"int","nullable":true}}`), &c); err != nil {
		t.Fatal(err)
	}
	if c.AddColumn == nil || c.AddColumn.Name != "X" || !c.AddColumn.Nullable || c.Table.ID != "100" {
		t.Fatalf("decoded %+v", c)
	}
}

func TestTypeWordsAndChanges(t *testing.T) {
	base, sizes, ok := change.TypeWords("NVARCHAR(MAX)")
	if !ok || base != "nvarchar" || len(sizes) != 1 || sizes[0] != -1 {
		t.Errorf("TypeWords: %q %v %v", base, sizes, ok)
	}
	if !change.SameType("decimal(12, 2)", "DECIMAL(12,2)") || change.SameType("int", "bigint") {
		t.Errorf("SameType")
	}
	cases := []struct{ from, to, has string }{
		{"varchar(20)", "varchar(10)", "longer than 10"},
		{"decimal(12,2)", "decimal(12,1)", ""},
		{"bigint", "int", ""},
		{"int", "varchar(5)", ""},
	}
	for _, c := range cases {
		warning := change.TypeChange("C", c.from, c.to)
		if warning == "" || !strings.Contains(warning, c.has) {
			t.Errorf("TypeChange(%s, %s) = %q", c.from, c.to, warning)
		}
	}
	for _, wider := range [][2]string{{"int", "bigint"}, {"varchar(10)", "varchar(20)"}, {"varchar(10)", "varchar(max)"}} {
		if warning := change.TypeChange("C", wider[0], wider[1]); warning != "" {
			t.Errorf("TypeChange(%s, %s) warns: %q", wider[0], wider[1], warning)
		}
	}
}

func TestNameFor(t *testing.T) {
	at := ct.Orders("dbo")
	if got := change.NameFor("IX", at, "Orders", []string{"Customer"}, 128); got != "IX_Orders_Customer2" && got == "IX_Orders_Customer" {
		t.Errorf("NameFor gave a name that is taken: %q", got)
	}
	if got := change.NameFor("UQ", at, "Orders", []string{"Number"}, 128); got != "UQ_Orders_Number" {
		t.Errorf("NameFor = %q", got)
	}
	if got := change.NameFor("IX", at, strings.Repeat("T", 200), []string{"A"}, 63); len(got) > 63 {
		t.Errorf("NameFor is too long: %d", len(got))
	}
}

func TestUses(t *testing.T) {
	uses := change.Uses(ct.Orders("dbo"), "customerid")
	joined := strings.Join(uses, " | ")
	if !strings.Contains(joined, "IX_Orders_Customer") || !strings.Contains(joined, "FK_Orders_Customers") {
		t.Errorf("Uses = %q", uses)
	}
	if uses := change.Uses(ct.Orders("dbo"), "Total"); !strings.Contains(strings.Join(uses, " "), "CK_Orders_Total") {
		t.Errorf("Uses(Total) = %q", uses)
	}
}
