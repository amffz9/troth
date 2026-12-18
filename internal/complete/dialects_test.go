package complete

import (
	"slices"
	"strings"
	"testing"

	"troth/internal/api"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// Catalogs of the other engines, with the names each would read.

func pgShop() Catalog {
	names := database(map[string]string{
		"public.customers":     "id int key, name text, email text null",
		"public.Order Lines":   "id int key, order_id int",
		"sales.targets":        "year int, amount numeric",
		"function public.tax":  "",
		"function public.rows": "n int",
	})
	names.DefaultSchema = "public"
	// Two more routines called rows, which differ in their arguments.
	for i, signature := range []string{"integer", "integer, integer", "text"} {
		key := m.ObjectKey{Class: m.ClassFunction, ID: "rows" + signature, Signature: signature}
		if i == 0 {
			names.Objects = slices.DeleteFunc(names.Objects, func(o m.Object) bool { return o.Name == "rows" })
		}
		names.Objects = append(names.Objects, m.Object{Key: key, Schema: "public", Name: "rows"})
		names.Outlines[key] = outline("n int")
	}
	return Catalog{User: "reader", Dialect: sqltext.PostgreSQL, Databases: []Database{
		{Name: "shop", Own: true, Names: names},
		{Name: "audit", Names: database(map[string]string{"public.entries": "at timestamp"})},
	}}
}

func mysqlShop() Catalog {
	names := database(map[string]string{"shop.customers": "id int key, name varchar(50)", "shop.order lines": "id int key"})
	names.DefaultSchema = "shop"
	audit := database(map[string]string{"audit.entries": "at datetime"})
	audit.DefaultSchema = "audit"
	return Catalog{User: "reader", Dialect: sqltext.MySQL, Databases: []Database{
		{Name: "shop", Own: true, Names: names},
		{Name: "audit", Names: audit},
	}}
}

func sqliteShop() Catalog {
	// The SQLite adapter reads no schemas: names stand alone.
	names := database(map[string]string{"main.customers": "id integer key, name text", "main.order lines": "id integer key"})
	names.DefaultSchema, names.Schemas = "", nil
	for i := range names.Objects {
		names.Objects[i].Schema = ""
	}
	return Catalog{User: "reader", Dialect: sqltext.SQLite, Databases: []Database{{Name: "main", Own: true, Names: names}}}
}

func checkIn(t *testing.T, catalog Catalog, cases map[string]expectation) {
	t.Helper()
	for text, want := range cases {
		completion := at(text, catalog)
		got := inserts(completion)
		for _, one := range split(want.has) {
			if !slices.Contains(got, one) {
				t.Errorf("%s: %s\n  %q is missing from %q", catalog.Dialect.Engine, text, one, got)
			}
		}
		for _, one := range split(want.hasNot) {
			if slices.Contains(got, one) {
				t.Errorf("%s: %s\n  %q must not be offered (%q)", catalog.Dialect.Engine, text, one, got)
			}
		}
	}
}

func keywordsAt(text string, catalog Catalog) []string {
	var list []string
	for _, item := range at(text, catalog).Items {
		if item.Kind == api.SuggestKeyword {
			list = append(list, strings.ToUpper(strings.TrimSpace(item.Insert)))
		}
	}
	return list
}

// Names are quoted and qualified as each engine writes them, and no engine
// but SQL Server is offered three parts.
func TestNamesPerDialect(t *testing.T) {
	checkIn(t, pgShop(), map[string]expectation{
		// Always with the schema: the session's search path is not known.
		"SELECT * FROM |":        {has: `public.customers ; public."Order Lines" ; sales.targets ; sales.`, hasNot: "audit. ; [Order Lines] ; shop.public.customers"},
		"SELECT * FROM sales.|":  {has: "targets", hasNot: "customers"},
		"SELECT * FROM public.|": {has: `customers ; "Order Lines"`},
	})
	checkIn(t, mysqlShop(), map[string]expectation{
		"SELECT * FROM |":       {has: "customers ; `order lines` ; audit.", hasNot: `"order lines" ; [order lines]`},
		"SELECT * FROM audit.|": {has: "entries", hasNot: "customers"},
	})
	checkIn(t, sqliteShop(), map[string]expectation{
		"SELECT * FROM |":      {has: `customers ; "order lines"`, hasNot: "main. ; [order lines]"},
		"SELECT * FROM main.|": {has: "customers"},
	})
	if notes := at("SELECT * FROM x.y.|", pgShop()).Notes; !slices.Contains(notes, "A table's name here has no more than two parts.") {
		t.Errorf("PostgreSQL offered three parts: %q", notes)
	}
}

// Each engine is offered its own words where they differ.
func TestKeywordsPerDialect(t *testing.T) {
	cases := []struct {
		catalog  Catalog
		has, not []string
	}{
		{pgShop(), []string{"ILIKE", "RETURNING", "LIMIT"}, []string{"CROSS APPLY", "REGEXP"}},
		{mysqlShop(), []string{"LIMIT", "REGEXP"}, []string{"CROSS APPLY", "ILIKE", "RETURNING"}},
		{sqliteShop(), []string{"LIMIT", "GLOB", "RETURNING"}, []string{"CROSS APPLY", "ILIKE"}},
		{shop(), []string{"CROSS APPLY"}, []string{"ILIKE", "LIMIT", "RETURNING"}},
	}
	for _, c := range cases {
		words := append(keywordsAt("SELECT * FROM customers WHERE name |", c.catalog), keywordsAt("SELECT * FROM customers |", c.catalog)...)
		words = append(words, keywordsAt("SELECT |", c.catalog)...)
		words = append(words, keywordsAt("DELETE FROM customers WHERE id = 1 |", c.catalog)...)
		for _, want := range c.has {
			if !slices.Contains(words, want) {
				t.Errorf("%s: %s is missing from %q", engineOf(c.catalog), want, words)
			}
		}
		for _, not := range c.not {
			if slices.Contains(words, not) {
				t.Errorf("%s: %s must not be offered", engineOf(c.catalog), not)
			}
		}
	}
}

// A routine with several argument lists is offered once by its name; the
// argument lists are its facts.
func TestOverloadsOfferedOnce(t *testing.T) {
	completion := at("SELECT * FROM |", pgShop())
	var rows []api.Suggestion
	for _, item := range completion.Items {
		if item.Label == "public.rows" || item.Label == "rows" {
			rows = append(rows, item)
		}
	}
	if len(rows) != 1 {
		t.Fatalf("rows offered %d times: %+v", len(rows), rows)
	}
	if rows[0].Insert != "public.rows(" {
		t.Errorf("inserts %q", rows[0].Insert)
	}
	for _, want := range []string{"rows(integer)", "rows(integer, integer)", "rows(text)"} {
		if !slices.Contains(rows[0].Facts, want) {
			t.Errorf("facts %q lack %s", rows[0].Facts, want)
		}
	}
}

func engineOf(catalog Catalog) string {
	if catalog.Dialect == nil {
		return "sqlserver"
	}
	return catalog.Dialect.Engine
}
