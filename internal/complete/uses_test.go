package complete

import (
	"fmt"
	"strings"
	"testing"

	"troth/internal/sqltext"
)

// usesOf writes each use as kind:text, in order.
func usesOf(text string, catalog Catalog) string {
	var out []string
	for _, use := range Uses(text, catalog) {
		kind := map[UseKind]string{UseTable: "table", UseColumn: "column", UseUnknown: "unknown"}[use.Kind]
		out = append(out, fmt.Sprintf("%s:%s", kind, text[use.From:use.To]))
	}
	return strings.Join(out, " ")
}

func TestUses(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		// Tables by their whole written name, never the alias; columns bare and behind an alias.
		{"SELECT o.Id, Placed FROM dbo.Orders AS o WHERE o.CustomerId = 1",
			"column:Id column:Placed table:dbo.Orders column:CustomerId"},
		{"SELECT * FROM Shop.dbo.[Order Lines] l JOIN Orders ON Orders.Id = l.OrderId",
			"table:Shop.dbo.[Order Lines] table:Orders column:Id column:OrderId"},
		// A table and a column the database does not have.
		{"SELECT o.Totl FROM dbo.Ordrs x JOIN dbo.Orders o ON 1 = 1", "unknown:Totl unknown:dbo.Ordrs table:dbo.Orders"},
		// A bare name that fits no column is left alone: it can be anything.
		{"SELECT Totl, GETDATE(), @x FROM dbo.Orders", "table:dbo.Orders"},
		// What a WITH defines, a query in brackets, a variable and a temporary table are nobody's table.
		{"WITH r AS (SELECT Id FROM dbo.Orders) SELECT r.Id, r.Nope FROM r JOIN @t t ON 1 = 1 JOIN #tmp ON 1 = 1",
			"column:Id table:dbo.Orders column:Id"},
		// Another database of the connection.
		{"SELECT c.ChangedBy, c.Name FROM Audit.dbo.Customers c", "column:ChangedBy unknown:Name table:Audit.dbo.Customers"},
		// A view, and a table whose columns are not known: nothing is said of its columns.
		{"SELECT r.Placed, b.Anything FROM dbo.Recent r, dbo.Blind b", "column:Placed table:dbo.Recent table:dbo.Blind"},
		// The text makes the table itself.
		{"CREATE TABLE dbo.Fresh (Id int); SELECT Id FROM dbo.Fresh", ""},
		{"SELECT Id INTO dbo.Copy FROM dbo.Orders; SELECT * FROM dbo.Copy", "column:Id table:dbo.Orders"},
		// INSERT and UPDATE.
		{"INSERT INTO dbo.Orders (CustomerId) VALUES (1)", "table:dbo.Orders column:CustomerId"},
		{"UPDATE o SET o.Placed = NULL FROM dbo.Orders o WHERE o.Id = 1", "column:Placed table:dbo.Orders column:Id"},
		// Below a USE of another database nothing is certain.
		{"USE Audit\nSELECT * FROM dbo.Nothing", ""},
		// A database that is refused or not read says nothing about its names.
		{"SELECT * FROM Live.dbo.Missing, Unread.dbo.Missing", ""},
	} {
		if got := usesOf(c.text, shop()); got != c.want {
			t.Errorf("%s\n  got  %q\n  want %q", c.text, got, c.want)
		}
	}
}

// Where not everything was read, a missing name is not called wrong.
func TestUsesAreCertain(t *testing.T) {
	text := "SELECT o.Totl FROM dbo.Ordrs x, dbo.Orders o"
	for name, change := range map[string]func(*Database){
		"old":          func(d *Database) { d.Old = "It was read yesterday." },
		"only visible": func(d *Database) { d.OnlyVisible = true },
	} {
		catalog := shop()
		change(&catalog.Databases[0])
		if got := usesOf(text, catalog); got != "table:dbo.Orders" {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := usesOf(text, WithoutNames(sqltext.TSQL)); got != "" {
		t.Errorf("no database: %q", got)
	}
}
