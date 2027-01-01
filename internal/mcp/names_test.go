package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"troth/internal/api"
	"troth/internal/fakecore"
)

// What the first real use of `troth mcp` found: names written as SQL writes
// them, a database given by its name, and answers that did not say what was
// wrong or what to do next.

// renamed gives databases another name.
type renamed struct {
	*fakecore.Fake
	names map[ref]string
}

func (r renamed) MCPDatabases() []api.MCPHeld {
	helds := r.Fake.MCPDatabases()
	for i, h := range helds {
		if name, ok := r.names[ref{h.Profile, h.Database}]; ok {
			helds[i].Name = name
		}
	}
	return helds
}

// asker answers tool calls for a scope of approved databases, without a
// session around them.
type asker struct {
	t  *testing.T
	st Structure
	sc *scope
}

func newAsker(t *testing.T, st Structure, approved ...ref) asker {
	t.Helper()
	helds := st.MCPDatabases()
	var approvals []approval
	for _, r := range approved {
		approvals = append(approvals, approval{Profile: r.Profile, Database: r.Database, Identity: indexHeld(helds)[r].Identity})
	}
	sc := newScope(approvals, helds)
	if len(sc.entries) != len(approved) {
		t.Fatalf("scope: %d entries for %d approvals", len(sc.entries), len(approved))
	}
	return asker{t, st, sc}
}

// ask returns the answer's text, its fields and whether it is an error.
func (a asker) ask(tool string, args map[string]any) (text string, body map[string]any, isError bool) {
	a.t.Helper()
	data, _ := json.Marshal(args)
	out := answer(context.Background(), a.st, a.sc, tool, data)
	text = out.result.Content[0].Text
	_ = json.Unmarshal(out.result.StructuredContent, &body)
	return text, body, out.result.IsError
}

func TestNamesAsSQLWritesThem(t *testing.T) {
	a := newAsker(t, newFake(t), billing)
	for _, name := range []string{"dbo.Orders", "[dbo].[Orders]", `"dbo"."Orders"`, "`dbo`.`Orders`", "DBO.orders",
		"Billing.dbo.Orders", "[Billing].[dbo].[Orders]", "billing.dbo.orders"} {
		text, body, isError := a.ask(toolDescribeObject, map[string]any{"database": handle(billing), "name": name})
		if isError || obj(body["object"])["schema"] != "dbo" || obj(body["object"])["name"] != "Orders" {
			t.Errorf("%s: %s", name, text)
		}
	}
	// Customers is in one schema, so the schema can be left out also between dots.
	for _, name := range []string{"Billing..Customers", "Billing.Customers", "[Customers]"} {
		text, body, isError := a.ask(toolGetDefinition, map[string]any{"database": handle(billing), "name": name})
		if isError || obj(body["object"])["name"] != "Customers" {
			t.Errorf("%s: %s", name, text)
		}
	}
	// A schema given twice has to be the same one.
	if text, _, isError := a.ask(toolDescribeObject, map[string]any{"database": handle(billing), "schema": "sales", "name": "dbo.Customers"}); !isError {
		t.Errorf("dbo.Customers in schema sales: %s", text)
	}
	// Another database's name in front is refused in the same words, whether that database exists or not.
	there, _, _ := a.ask(toolDescribeObject, map[string]any{"database": handle(billing), "name": "Reporting.dbo.Orders"})
	nowhere, _, _ := a.ask(toolDescribeObject, map[string]any{"database": handle(billing), "name": "Nowhere.dbo.Orders"})
	if there != nowhere || !strings.Contains(there, "another database") {
		t.Errorf("another database: %q and %q", there, nowhere)
	}
}

func TestPartsOfWrittenNames(t *testing.T) {
	for text, want := range map[string][]string{
		"Orders":            {"Orders"},
		"dbo.Orders":        {"dbo", "Orders"},
		"[my.schema].[a b]": {"my.schema", "a b"},
		"Db..Orders":        {"Db", "", "Orders"},
		" dbo.Orders ":      {"dbo", "Orders"},
		"dbo.":              nil,
		"[dbo":              nil,
		"[dbo]Orders":       nil,
		"[dbo].[a]]b]":      {"dbo", "a]b"},
		`"a""b".c`:          {`a"b`, "c"},
		"`a``b`":            {"a`b"},
		"[a]]":              nil,
		"":                  nil,
	} {
		if got, ok := writtenParts(text); !reflect.DeepEqual(got, want) || ok != (want != nil) {
			t.Errorf("%q: %q, %v", text, got, ok)
		}
	}
}

func TestDatabaseByItsName(t *testing.T) {
	a := newAsker(t, newFake(t), billing)
	for _, given := range []string{"Billing", "billing", " Billing "} {
		if text, body, isError := a.ask(toolListObjects, map[string]any{"database": given, "class": "table"}); isError || body["database"] != handle(billing) {
			t.Errorf("%q: %s", given, text)
		}
	}
	// A database that is not shared is refused like one that does not exist.
	for _, given := range []string{"Reporting", "NoSuchDatabase", handle(reporting)} {
		if text, _, isError := a.ask(toolListObjects, map[string]any{"database": given}); !isError || text != refusalNotShared {
			t.Errorf("%q: %s", given, text)
		}
	}
	for _, tool := range []string{toolListObjects, toolDescribeObject, toolGetDefinition, toolFindRelationships, toolFindUses} {
		text, _, isError := a.ask(tool, map[string]any{"name": "Orders"})
		if tool == toolFindRelationships {
			text, _, isError = a.ask(tool, map[string]any{"from": map[string]any{"name": "Orders"}, "to": map[string]any{"name": "Customers"}})
		}
		if !isError || !strings.Contains(text, "Give the database") {
			t.Errorf("%s without a database: %s", tool, text)
		}
	}

	// Two shared databases of one name: the handles to choose from.
	same := newAsker(t, renamed{newFake(t), map[ref]string{reporting: "Billing"}}, billing, reporting)
	text, body, isError := same.ask(toolListObjects, map[string]any{"database": "Billing"})
	candidates := list(obj(body["detail"])["candidates"])
	if !isError || len(candidates) != 2 || !strings.Contains(text, handle(billing)) || !strings.Contains(text, handle(reporting)) {
		t.Errorf("two of one name: %s", text)
	}
}

func TestAWrongNameIsNamedWithCloseOnes(t *testing.T) {
	a := newAsker(t, newFake(t), billing)
	text, _, isError := a.ask(toolFindRelationships, map[string]any{"database": handle(billing),
		"from": map[string]any{"name": "OrderLines"}, "to": map[string]any{"name": "Custmers"}})
	if !isError || !strings.Contains(text, `No table named \"Custmers\"`) || strings.Contains(text, `named \"OrderLines\"`) {
		t.Errorf("which name was wrong: %s", text)
	}

	similarTo := func(tool string, args map[string]any) []string {
		t.Helper()
		text, body, isError := a.ask(tool, args)
		if !isError {
			t.Fatalf("found: %s", text)
		}
		var names []string
		for _, s := range list(obj(body["detail"])["similar"]) {
			names = append(names, fmt.Sprint(obj(s)["schema"], ".", obj(s)["name"]))
		}
		return names
	}
	if got := similarTo(toolDescribeObject, map[string]any{"database": handle(billing), "name": "Ordres"}); !reflect.DeepEqual(got, []string{"dbo.Orders", "sales.Orders"}) {
		t.Errorf("a slip of the keys: %v", got)
	}
	if got := similarTo(toolDescribeObject, map[string]any{"database": handle(billing), "name": "dbo.OrderLine"}); len(got) == 0 || got[0] != "dbo.OrderLines" {
		t.Errorf("a letter short, with its schema: %v", got)
	}
	if got := similarTo(toolDescribeObject, map[string]any{"database": handle(billing), "schema": "sales", "name": "Customers"}); !reflect.DeepEqual(got, []string{"dbo.Customers"}) {
		t.Errorf("the name in another schema: %v", got)
	}
	if got := similarTo(toolDescribeObject, map[string]any{"database": handle(billing), "name": "Open"}); len(got) == 0 || got[0] != "dbo.vOpenOrders" {
		t.Errorf("a part of the name: %v", got)
	}
	// Nothing close: the tools that find names are named instead.
	if text, _, _ := a.ask(toolDescribeObject, map[string]any{"database": handle(billing), "name": "Zzzzzzzz"}); !strings.Contains(text, "search and list_objects") {
		t.Errorf("nothing close: %s", text)
	}
}

func TestEditDistance(t *testing.T) {
	for _, c := range []struct {
		a, b  string
		limit int
		want  int
	}{
		{"orders", "orders", 2, 0}, {"ordres", "orders", 2, 2}, {"order", "orders", 2, 1}, {"", "ab", 2, 2},
		{"customers", "custmers", 2, 1}, {"a", "abcdef", 2, 3}, // the lengths alone are further apart than the limit
	} {
		if got := editDistance(c.a, c.b, c.limit); got != c.want {
			t.Errorf("%q to %q: %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestSearchTakesWordsAndWildcards(t *testing.T) {
	a := newAsker(t, newFake(t), billing)
	found := func(query string) []string {
		t.Helper()
		text, body, isError := a.ask(toolSearch, map[string]any{"query": query})
		if isError {
			t.Fatalf("%q: %s", query, text)
		}
		var names []string
		for _, h := range list(body["hits"]) {
			if o := obj(obj(h)["object"]); obj(h)["column"] == nil && o["class"] == "table" {
				names = append(names, fmt.Sprint(o["name"]))
			}
		}
		return names
	}
	for _, query := range []string{"order line", "line order", "order%line", "Order*Lines", "  ORDER   LINE "} {
		if got := found(query); !reflect.DeepEqual(got, []string{"OrderLines"}) {
			t.Errorf("%q: %v", query, got)
		}
	}
	if got := found("orderl%"); !reflect.DeepEqual(got, []string{"OrderLines"}) {
		t.Errorf("a wildcard at the end: %v", got)
	}
	if got := found("dbo customers"); !reflect.DeepEqual(got, []string{"Customers"}) {
		t.Errorf("a schema as a word: %v", got)
	}
	for _, query := range []string{"%", " * ", ""} {
		if text, _, isError := a.ask(toolSearch, map[string]any{"query": query}); !isError || !strings.Contains(text, "Give a name") {
			t.Errorf("%q: %s", query, text)
		}
	}
}

// Every answer repeated how fresh every shared database is. Now those that
// are current are counted, and only the others are listed.
func TestSearchListsOnlyDatabasesWorthARemark(t *testing.T) {
	current := newAsker(t, newFake(t), billing)
	_, body, _ := current.ask(toolSearch, map[string]any{"query": "Orders"})
	if len(list(body["coverage"])) != 0 || body["summary"] != "searched held names in 1 of 1 shared databases" {
		t.Errorf("all current: %v, %v", body["coverage"], body["summary"])
	}

	stale := newAsker(t, planted{Fake: newFake(t), label: "billing-dev", naming: "billing-dev"}, billing, reporting)
	text, body, _ := stale.ask(toolSearch, map[string]any{"query": "Orders"})
	coverage := list(body["coverage"])
	if len(coverage) != 2 || obj(obj(coverage[0])["names"])["state"] != "stale" || !strings.Contains(fmt.Sprint(body["summary"]), "coverage lists the 2") {
		t.Errorf("stale ones: %s", text)
	}
}

func TestNothingSharedSaysWhereToShare(t *testing.T) {
	a := newAsker(t, newFake(t))
	text, body, isError := a.ask(toolListDatabases, nil)
	if isError || body["hint"] != noneShared || body["count"] != 0.0 {
		t.Errorf("nothing shared: %s", text)
	}
	if _, body, _ := newAsker(t, newFake(t), billing).ask(toolListDatabases, nil); body["hint"] != nil {
		t.Errorf("a hint with a database shared: %v", body["hint"])
	}
}

func TestConstraintsAreListedOnlyWhenAskedFor(t *testing.T) {
	a := newAsker(t, newFake(t), billing)
	classesOf := func(args map[string]any) map[string]int {
		t.Helper()
		args["database"] = handle(billing)
		text, body, isError := a.ask(toolListObjects, args)
		if isError {
			t.Fatal(text)
		}
		count := map[string]int{}
		for _, o := range list(body["objects"]) {
			count[fmt.Sprint(obj(o)["class"])]++
		}
		return count
	}
	if all := classesOf(map[string]any{}); all["constraint"] != 0 || all["table"] == 0 {
		t.Errorf("without a class: %v", all)
	}
	if only := classesOf(map[string]any{"class": "constraint"}); len(only) != 1 || only["constraint"] == 0 {
		t.Errorf("class constraint: %v", only)
	}
	// The schema of every tool offers the class that is listed.
	for _, tool := range Tools {
		if strings.Contains(string(tool.InputSchema), `"class"`) && !strings.Contains(string(tool.InputSchema), `"constraint"`) {
			t.Errorf("%s does not offer class constraint", tool.Name)
		}
		if !json.Valid(tool.InputSchema) {
			t.Errorf("%s: the schema is not JSON", tool.Name)
		}
	}
}
