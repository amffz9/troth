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
