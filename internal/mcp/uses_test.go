package mcp

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"troth/internal/api"
	"troth/internal/fakecore"
	m "troth/internal/model"
)

// find_uses on the demo, with definitions of Billing put in place of its own.

// withDefinitions is the demo with these definitions held, by object name, and
// no others.
func withDefinitions(f *fakecore.Fake, texts map[string]string) *twisted {
	held := map[string]*api.SourceView{}
	for name, text := range texts {
		held[name] = heldText(text)
	}
	return &twisted{Structure: f, source: held}
}

func heldText(text string) *api.SourceView {
	return &api.SourceView{Unit: api.Unit{State: api.UnitRead, Mark: api.Mark{Kind: api.MarkRead}}, Definition: m.Definition{State: m.DefPresent, Text: text}}
}

var billingTexts = map[string]string{
	"vOpenOrders": "CREATE VIEW [dbo].[vOpenOrders]\nAS\nSELECT o.Id, o.Total\nFROM dbo.Orders AS o\nWHERE o.ClosedAt IS NULL;\n",
	"usp_CloseOrder": "CREATE PROCEDURE dbo.usp_CloseOrder @Id bigint\nAS\nUPDATE [dbo].[Orders] SET ClosedAt = sysutcdatetime() WHERE Id = @Id;\n" +
		"SELECT Number FROM orders WHERE Id = @Id;\n",
	"fn_OrderTotal": "CREATE FUNCTION dbo.fn_OrderTotal(@Id bigint) RETURNS int\nAS\n-- dbo.Orders is not read: see the lines\n" +
		"BEGIN\n  /* FROM dbo.Orders */\n  PRINT 'dbo.Orders';\n  RETURN (SELECT COUNT(*) FROM sales.Orders);\nEND\n",
}

// usesOf asks find_uses about an object of Billing and returns the definitions
// it gives as "name lines", with the whole answer.
func usesOf(a asker, args map[string]any) (found []string, body map[string]any) {
	a.t.Helper()
	args["database"] = handle(billing)
	text, body, isError := a.ask(toolFindUses, args)
	if isError {
		a.t.Fatalf("%v: %s", args, text)
	}
	for _, d := range list(body["definitions"]) {
		found = append(found, fmt.Sprint(obj(d)["name"], " ", obj(d)["lines"]))
	}
	return found, body
}

func keyNames(body map[string]any) (names []string) {
	for _, k := range list(body["foreignKeys"]) {
		names = append(names, fmt.Sprint(obj(k)["name"]))
	}
	return names
}

func TestUsesOfATable(t *testing.T) {
	a := newAsker(t, withDefinitions(newFake(t), billingTexts), billing)
	// fn_OrderTotal names dbo.Orders only in comments and a text, and sales.Orders in its code.
	found, body := usesOf(a, map[string]any{"name": "[dbo].[Orders]"})
	if want := []string{"usp_CloseOrder [3 4]", "vOpenOrders [4]"}; !reflect.DeepEqual(found, want) {
		t.Errorf("definitions: %v, want %v", found, want)
	}
	if got := keyNames(body); !reflect.DeepEqual(got, []string{"FK_OrderLines_Orders", "FK_Refunds_Orders"}) {
		t.Errorf("foreign keys: %v", got)
	}
	key := obj(list(body["foreignKeys"])[1])
	if from := obj(key["from"]); from["schema"] != "sales" || from["name"] != "Refunds" || key["disabled"] != true ||
		fmt.Sprint(from["columns"], key["toColumns"]) != "[OrderId] [Id]" {
		t.Errorf("foreign key: %v", key)
	}
	if limits := fmt.Sprint(body["limits"]); !strings.Contains(limits, "not proof") || !strings.Contains(limits, "dynamic SQL") {
		t.Errorf("limits: %s", limits)
	}

	// orders in usp_CloseOrder has no schema, so it can be this table too.
	if found, _ := usesOf(a, map[string]any{"name": "sales.Orders"}); !reflect.DeepEqual(found, []string{"fn_OrderTotal [7]", "usp_CloseOrder [4]"}) {
		t.Errorf("the table of the same name in sales: %v", found)
	}
}

func TestUsesOfAColumn(t *testing.T) {
	a := newAsker(t, withDefinitions(newFake(t), billingTexts), billing)
	found, body := usesOf(a, map[string]any{"name": "dbo.Orders", "column": "[closedat]"})
	if !reflect.DeepEqual(found, []string{"usp_CloseOrder [3]", "vOpenOrders [5]"}) || body["column"] != "ClosedAt" || len(keyNames(body)) != 0 {
		t.Errorf("ClosedAt: %v, %v", found, body)
	}
	if limits := fmt.Sprint(body["limits"]); !strings.Contains(limits, "SELECT *") {
		t.Errorf("limits: %s", limits)
	}
	if _, body := usesOf(a, map[string]any{"name": "dbo.Orders", "column": "Id"}); len(keyNames(body)) != 2 {
		t.Errorf("keys at Id: %v", body["foreignKeys"])
	}
	text, _, isError := a.ask(toolFindUses, map[string]any{"database": handle(billing), "name": "dbo.Orders", "column": "Closed"})
	if !isError || !strings.Contains(text, `No column named "Closed"`) {
		t.Errorf("a wrong column: %s", text)
	}
	// Nothing held says which columns OrderLines has.
	if _, body := usesOf(a, map[string]any{"name": "OrderLines", "column": "OrderId"}); !strings.Contains(fmt.Sprint(body["message"]), "not checked") {
		t.Errorf("columns not held: %v", body)
	}
}

func TestUsesSayHowMuchWasSearched(t *testing.T) {
	f := newFake(t)
	names, err := f.Names(context.Background(), billing.Profile, billing.Database)
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]string{}
	for _, row := range names.Objects {
		if hasDefinitionText(row.Object.Key.Class) {
			all[row.Object.Name] = "SELECT 1"
		}
	}

	_, body := usesOf(newAsker(t, withDefinitions(f, billingTexts), billing), map[string]any{"name": "dbo.Orders"})
	coverage := obj(body["coverage"])
	if coverage["held"] != 3.0 || coverage["notHeld"] != float64(len(all)-3) ||
		!strings.Contains(fmt.Sprint(coverage["message"]), `"Read all details" on the database's menu`) {
		t.Errorf("some held: %v of %d", coverage, len(all))
	}

	_, body = usesOf(newAsker(t, withDefinitions(f, all), billing), map[string]any{"name": "dbo.Orders"})
	if coverage := obj(body["coverage"]); coverage["held"] != float64(len(all)) || coverage["notHeld"] != 0.0 || coverage["message"] != nil {
		t.Errorf("all held: %v of %d", coverage, len(all))
	}

	// Hidden and old ones are counted apart.
	mixed := withDefinitions(f, all)
	mixed.source["vOpenOrders"] = &api.SourceView{Unit: api.Unit{State: api.UnitRead}, Definition: m.Definition{State: m.DefHidden}}
	mixed.source["usp_CloseOrder"].Unit.State = api.UnitStale
	_, body = usesOf(newAsker(t, mixed, billing), map[string]any{"name": "dbo.Orders"})
	coverage = obj(body["coverage"])
	if coverage["hidden"] != 1.0 || coverage["old"] != 1.0 || coverage["held"] != float64(len(all)-1) ||
		strings.Contains(fmt.Sprint(coverage["message"]), "Read all details") {
		t.Errorf("hidden and old: %v", coverage)
	}
}

func TestManyUsesAreCut(t *testing.T) {
	long := "CREATE VIEW dbo.vOpenOrders AS\n" + strings.Repeat("SELECT 1 FROM dbo.Orders UNION\n", maxUseLines+5)
	a := newAsker(t, withDefinitions(newFake(t), map[string]string{"vOpenOrders": long}), billing)
	_, body := usesOf(a, map[string]any{"name": "dbo.Orders"})
	if d := obj(list(body["definitions"])[0]); len(list(d["lines"])) != maxUseLines || d["moreLines"] != 5.0 {
		t.Errorf("lines: %v", d)
	}
}
