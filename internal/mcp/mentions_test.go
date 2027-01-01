package mcp

import (
	"reflect"
	"testing"

	"troth/internal/api"
	m "troth/internal/model"
)

// Which names in a text count as the object asked about, engine by engine.
func TestLinesThatNameAnObject(t *testing.T) {
	table := func(schema, name string) m.Object {
		return m.Object{Key: m.ObjectKey{Class: m.ClassTable}, Schema: schema, Name: name}
	}
	routine := func(class m.Class, schema, name string) m.Object {
		return m.Object{Key: m.ObjectKey{Class: class}, Schema: schema, Name: name}
	}
	orders := table("dbo", "Orders")
	for _, c := range []struct {
		name, engine string
		object       m.Object
		column, text string
		want         []int
	}{
		{"with its database", m.EngineSQLServer, orders, "", "SELECT 1 FROM Billing.dbo.Orders\nSELECT 1 FROM [billing]..[ORDERS]", []int{1, 2}},
		{"in another database", m.EngineSQLServer, orders, "", "SELECT 1 FROM Reporting.dbo.Orders, Reporting..Orders, srv.Billing.dbo.Orders", nil},
		{"in another schema", m.EngineSQLServer, orders, "", "SELECT 1 FROM sales.Orders", nil},
		{"part of a longer name", m.EngineSQLServer, orders, "", "SELECT OrdersOld, @Orders FROM #Orders, dbo.OrdersArchive", nil},
		{"before a column", m.EngineSQLServer, orders, "", "SELECT dbo.Orders.Id, Orders.Id", []int{1}},
		{"a column behind an alias", m.EngineSQLServer, table("dbo", "Status"), "", "SELECT t.Status FROM dbo.Tickets t", nil},
		{"a new alias", m.EngineSQLServer, orders, "", "SELECT COUNT(*) AS Orders FROM dbo.Tickets", nil},
		{"a keyword", m.EngineSQLServer, table("dbo", "Order"), "", "SELECT 1 FROM dbo.Tickets\nORDER BY 1\nSELECT 1 FROM [Order]", []int{3}},
		{"comments and texts", m.EngineSQLServer, orders, "", "-- Orders\n/* Orders /* Orders */ Orders */ SELECT N'Orders'\nFROM Orders", []int{3}},
		{"a procedure called", m.EngineSQLServer, routine(m.ClassProcedure, "dbo", "usp_Close"), "", "EXEC dbo.usp_Close 1\nusp_Close", []int{1, 2}},
		{"a function and a column of its name", m.EngineSQLServer, routine(m.ClassFunction, "dbo", "Total"), "", "SELECT Total\n, dbo.Total(1)", []int{2}},

		{"the body of a routine", m.EnginePostgres, table("public", "orders"), "",
			"CREATE FUNCTION public.f() RETURNS void LANGUAGE plpgsql\nAS $function$\nBEGIN\n  -- orders\n  DELETE FROM public.orders;\n  EXECUTE 'DELETE FROM orders';\n" +
				"  EXECUTE $q$DELETE FROM orders$q$;\n  PERFORM 1 FROM orders;\nEND\n$function$", []int{5, 8}},
		{"a column in the body of a routine", m.EnginePostgres, table("public", "orders"), "total",
			"CREATE FUNCTION f() RETURNS int\nAS $$\nSELECT o.total\nFROM orders o $$", []int{3}},

		{"MySQL, its database as qualifier", m.EngineMySQL, table("", "orders"), "", "SELECT 1 FROM `billing`.`orders`\n, `other`.`orders`\n, orders # orders", []int{1, 3}},
		{"SQLite, main as qualifier", m.EngineSQLite, table("", "orders"), "", "SELECT 1 FROM main.orders\nUNION SELECT 1 FROM temp.orders", []int{1}},

		{"a column without its table", m.EngineSQLServer, orders, "Total", "SELECT Total FROM dbo.Tickets", nil},
		{"a column", m.EngineSQLServer, orders, "Total", "SELECT o.[Total], 1 AS Total\n, Total(1), 2 AS Total\nFROM dbo.Orders o\nWHERE Total > 0", []int{1, 4}},
	} {
		e := &entry{held: api.MCPHeld{Name: "Billing", Engine: c.engine}}
		got := newMentioned(c.object, c.column, e).linesIn(c.text, m.Object{Name: "vAnything"})
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: lines %v, want %v", c.name, got, c.want)
		}
	}
}

// An overload's own first line names the other overloads too; that is no use.
func TestTheNameADefinitionGivesItselfIsNoUse(t *testing.T) {
	total := m.Object{Key: m.ObjectKey{Class: m.ClassFunction, ID: "1", Signature: "integer"}, Schema: "public", Name: "total"}
	other := m.Object{Key: m.ObjectKey{Class: m.ClassFunction, ID: "2", Signature: "text"}, Schema: "public", Name: "total"}
	target := newMentioned(total, "", &entry{held: api.MCPHeld{Name: "shop", Engine: m.EnginePostgres}})
	if got := target.linesIn("CREATE FUNCTION public.total(text)\nAS $$ SELECT 1 $$", other); got != nil {
		t.Errorf("only its own name: %v", got)
	}
	if got := target.linesIn("CREATE FUNCTION public.total(text)\nAS $$ SELECT total(1) $$", other); !reflect.DeepEqual(got, []int{2}) {
		t.Errorf("a call of the other: %v", got)
	}
}
