package query

import (
	"strings"
	"testing"

	"troth/internal/api"
	m "troth/internal/model"
)

// bareOrders runs a text on PostgreSQL in a session with the given search
// path and returns its last result.
func bareOrders(t *testing.T, searchPath []string, text string) api.QueryResult {
	t.Helper()
	w, _, id := salesWorld(t)
	w.set(func() { w.kind, w.searchPath = m.EnginePostgres, searchPath })
	results := w.run(id, text).Run.Results
	if len(results) == 0 {
		t.Fatalf("no result of %s", text)
	}
	return results[len(results)-1]
}

// A PostgreSQL table written without its schema is the one the session's
// search path leads to. Its rows can be changed when that is proven, and are
// only shown when it is not: the change could reach another schema's table.
func TestBarePostgresName(t *testing.T) {
	path := []string{"pg_catalog", "dbo", "public"}
	cases := []struct {
		name       string
		searchPath []string
		text       string
		fixedBy    string // "" when the rows can be changed
	}{
		{"the path leads to the table", path, "SELECT * FROM Orders", ""},
		{"with its schema, whatever the path", nil, "SELECT * FROM dbo.Orders", ""},
		{"the path is not known", nil, "SELECT * FROM Orders", "does not know this session's search_path"},
		{"a statement runs before it", path, "SELECT 1; SELECT * FROM Orders", "a statement before it"},
		{"the session has temporary tables", []string{"pg_temp_3", "pg_catalog", "dbo"}, "SELECT * FROM Orders", "temporary tables"},
	}
	for _, c := range cases {
		result := bareOrders(t, c.searchPath, c.text)
		if result.Source == nil {
			t.Errorf("%s: no source: %s", c.name, result.NoSource)
			continue
		}
		fixed := result.Source.Fixed
		if c.fixedBy == "" && fixed != "" {
			t.Errorf("%s: the rows cannot be changed: %s", c.name, fixed)
		}
		if c.fixedBy != "" && (!strings.Contains(fixed, c.fixedBy) || !strings.Contains(fixed, "dbo.Orders")) {
			t.Errorf("%s: want a reason with %q that names dbo.Orders, got %q", c.name, c.fixedBy, fixed)
		}
	}
}

// A table that the search path does not lead to is not found by guessing
// the login's default schema.
func TestBarePostgresNameOffThePath(t *testing.T) {
	result := bareOrders(t, []string{"pg_catalog", "elsewhere"}, "SELECT * FROM Orders")
	if result.Source != nil {
		t.Errorf("traced to %+v though the search path does not hold dbo", result.Source.Object)
	}
}

// Two columns that differ only in capitals are never told apart by guessing.
func TestCapitalsTwin(t *testing.T) {
	twin := m.Outline{Columns: []m.OutlineColumn{{Name: "id"}, {Name: "Code"}, {Name: "code"}}}
	if got := capitalsTwin(twin); got != "Code and code" {
		t.Errorf("capitalsTwin = %q", got)
	}
	plain := m.Outline{Columns: []m.OutlineColumn{{Name: "id"}, {Name: "Code"}}}
	if got := capitalsTwin(plain); got != "" {
		t.Errorf("capitalsTwin of distinct names = %q", got)
	}
}

// PostgreSQL says which table it read a result's columns from. That is
// proof where the search path is none: after another statement, with
// temporary tables, with a path that Troth does not know.
func TestServerNamesTheTable(t *testing.T) {
	cases := []struct {
		name       string
		searchPath []string
		text       string
	}{
		{"a statement runs before it", []string{"pg_catalog", "dbo"}, "SELECT 1; SELECT * FROM Orders"},
		{"the session has temporary tables", []string{"pg_temp_3", "pg_catalog", "dbo"}, "SELECT * FROM Orders"},
		{"the path is not known", nil, "SELECT * FROM Orders"},
		{"the path leads elsewhere", []string{"pg_catalog", "elsewhere"}, "SELECT * FROM Orders"},
	}
	for _, c := range cases {
		w, server, id := salesWorld(t)
		server.tableID = "1" // dbo.Orders in sales()
		w.set(func() { w.kind, w.searchPath = m.EnginePostgres, c.searchPath })
		results := w.run(id, c.text).Run.Results
		result := results[len(results)-1]
		if result.Source == nil || result.Source.Fixed != "" || result.Source.Object.Name != "Orders" {
			t.Errorf("%s: not traced to dbo.Orders with rows to change: %s %+v", c.name, result.NoSource, result.Source)
		}
	}
}

// The server read another table than the one the names give for what was
// written: one made since the names were read, or a temporary one. Its rows
// are not traced to the table that Troth knows, so no change can reach that.
func TestServerReadAnotherTable(t *testing.T) {
	for _, tableID := range []string{"777", "2"} { // unknown, and dbo.Customers
		w, server, id := salesWorld(t)
		server.tableID = tableID
		w.set(func() { w.kind, w.searchPath = m.EnginePostgres, []string{"pg_catalog", "dbo"} })
		result := w.run(id, "SELECT * FROM Orders").Run.Results[0]
		if result.Source != nil || !strings.Contains(result.NoSource, "not among the names") {
			t.Errorf("table %s: traced to %+v, %q", tableID, result.Source, result.NoSource)
		}
	}
}

// On SQL Server a name without its schema means the table in the default
// schema of whom the session acts as, or else the one in dbo. Before a row
// is changed the session is asked which one: the change is written with the
// schema of the table Troth found, and must not reach another.
func TestBareNameIsAskedBeforeAChange(t *testing.T) {
	for means, wantSent := range map[string]bool{"1": true, "77": false, "": false} { // dbo.Orders is 1
		w, server, id := salesWorld(t)
		w.set(func() { w.tableNamed = func(string) string { return means } })
		run := w.run(id, "SELECT * FROM Orders").Run.Number
		view := editRow(t, w, id, api.RowEdit{RowWanted: api.RowWanted{Run: run, Row: 0}, Kind: api.EditUpdate,
			Values: []api.CellValue{{Column: 2, Text: "5.00"}}})

		sent := false
		for _, text := range server.heard {
			sent = sent || strings.HasPrefix(text, "UPDATE")
		}
		refused := false
		for _, message := range view.Run.Messages {
			refused = refused || strings.Contains(message.Text, "does not mean dbo.Orders")
		}
		if sent != wantSent || refused == wantSent {
			t.Errorf("the name means table %q: sent %v, refused %v: %+v", means, sent, refused, view.Run.Messages)
		}
	}
}

// A table written with its schema needs no question.
func TestNameWithSchemaIsNotAsked(t *testing.T) {
	w, server, id := salesWorld(t)
	w.set(func() { w.tableNamed = func(string) string { return "77" } })
	run := w.run(id, "SELECT * FROM dbo.Orders").Run.Number
	editRow(t, w, id, api.RowEdit{RowWanted: api.RowWanted{Run: run, Row: 0}, Kind: api.EditUpdate,
		Values: []api.CellValue{{Column: 2, Text: "5.00"}}})
	sent := false
	for _, text := range server.heard {
		sent = sent || strings.HasPrefix(text, "UPDATE")
	}
	if !sent {
		t.Errorf("not sent: %q", server.heard)
	}
}
