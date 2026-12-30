package lsp

import (
	"slices"
	"testing"

	"troth/internal/sqltext"
)

func TestDialectForTheNearestFolder(t *testing.T) {
	o := Options{Dialects: []DialectOption{
		{URI: "file:///c:/Work/shop", Dialect: "mysql"},
		{URI: "file:///c%3A/work/shop/reports/", Dialect: "postgres"},
		{URI: "file:///c:/work/shop/reports/old.sql", Dialect: "sqlite"},
		{URI: "file:///home/me/app", Dialect: "postgres"},
		{URI: "file:///c:/work/shop/x", Dialect: "oracle"}, // unknown: as if it were not there
	}}
	for uri, want := range map[string]*sqltext.Dialect{
		"file:///c%3A/work/shop/a.sql":         sqltext.MySQL,
		"file:///C:/work/shop/reports/a/b.sql": sqltext.PostgreSQL,
		"file:///c:/work/shop/reports/old.sql": sqltext.SQLite,
		"file:///c:/work/shop/reports-old/a":   sqltext.MySQL,
		"file:///c:/work/shop/x/a.sql":         sqltext.MySQL,
		"file:///c:/work/shopping/a.sql":       nil,
		"file:///home/me/app/a.sql":            sqltext.PostgreSQL,
		"file:///home/me/App/a.sql":            nil,
	} {
		if got := o.DialectFor(uri); got != want {
			t.Errorf("%s: %+v", uri, got)
		}
	}
}

// Without a database the chosen dialect decides what is suggested; with one,
// the database's own does.
func TestTheDatabaseWinsOverTheChosenDialect(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	opts := &Options{Dialects: []DialectOption{{URI: shopRoot, Dialect: "postgres"}}}
	c := connectClient(t, srv, Origin{})
	c.initialize([]string{shopRoot}, opts)
	c.rules(shopRoot, nil)
	uri := shopRoot + "/a.sql"
	const text = "SELECT isnu<|>" // ISNUMERIC is SQL Server's
	at := c.openAt(uri, "sql", text, 1, UTF16)
	if got := labels(c.complete(uri, at)); slices.Contains(got, "ISNUMERIC") {
		t.Fatalf("without a database: %v", got)
	}
	bound := boundClient(t, srv, billing, opts)
	at = bound.openAt(uri, "sql", text, 1, UTF16)
	if got := labels(bound.complete(uri, at)); !slices.Contains(got, "ISNUMERIC") {
		t.Fatalf("with a SQL Server database: %v", got)
	}
}

func TestStatusNamesTheChosenDialect(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	opts := &Options{Dialects: []DialectOption{{URI: shopRoot + "/my%20reports", Dialect: "postgres"}, {URI: shopRoot + "/a.sql", Dialect: "sqlite"}}}
	dialect := func(c *testClient, file string) DialectView {
		t.Helper()
		uri := shopRoot + "/" + file
		c.open(uri, "sql", "SELECT 1", 1)
		var got StatusResult
		c.result("troth/status", map[string]any{"textDocument": TextDocumentIdentifier{URI: uri}}, &got)
		if got.Dialect == nil {
			return DialectView{}
		}
		return *got.Dialect
	}
	c := connectClient(t, srv, Origin{})
	c.initialize([]string{shopRoot}, opts)
	c.rules(shopRoot, nil)
	for file, want := range map[string]DialectView{
		"a.sql":              {Name: "SQLite", From: "this file"},
		"my%20reports/b.sql": {Name: "PostgreSQL", From: "the folder my reports"},
		"c.sql":              {},
	} {
		if got := dialect(c, file); got != want {
			t.Errorf("%s: %+v", file, got)
		}
	}
	// With a database its own dialect counts, so the choice is not named.
	if got := dialect(boundClient(t, srv, billing, opts), "a.sql"); got != (DialectView{}) {
		t.Errorf("with a database: %+v", got)
	}
}
