package mcp

import (
	"fmt"
	"strings"
	"testing"
)

// One call about several objects: an entry for each name, in the order asked.

func TestSeveralObjectsInTheOrderAsked(t *testing.T) {
	a := newAsker(t, newFake(t), billing)
	for _, tool := range []string{toolDescribeObject, toolGetDefinition} {
		text, body, isError := a.ask(tool, map[string]any{"database": handle(billing),
			"names": []string{"Customers", "[dbo].[Orders]", "vOpenOrders"}})
		entries := list(body["objects"])
		if isError || len(entries) != 3 {
			t.Fatalf("%s: %s", tool, text)
		}
		for i, want := range []string{"Customers", "Orders", "vOpenOrders"} {
			if got := obj(obj(entries[i])["object"])["name"]; got != want {
				t.Errorf("%s: entry %d is %v, want %s", tool, i, got, want)
			}
			// What holds for the whole answer is said once.
			if entry := obj(entries[i]); entry["notice"] != nil || entry["database"] != nil || entry["basis"] != nil {
				t.Errorf("%s: entry %d repeats the answer's own fields: %v", tool, i, entry)
			}
		}
		if body["notice"] != dataNotice || body["database"] != handle(billing) || body["basis"] == nil {
			t.Errorf("%s: %s", tool, text)
		}
	}
}

func TestOneWrongNameLeavesTheOthersAlone(t *testing.T) {
	a := newAsker(t, newFake(t), billing)
	for _, tool := range []string{toolDescribeObject, toolGetDefinition} {
		text, body, isError := a.ask(tool, map[string]any{"database": handle(billing),
			"names": []string{"Customers", "dbo.OrderLine", "Orders"}})
		entries := list(body["objects"])
		if isError || len(entries) != 3 || obj(obj(entries[0])["object"])["name"] != "Customers" {
			t.Fatalf("%s: %s", tool, text)
		}
		// The problem has the words and the close names a single wrong name gets.
		for i, name := range map[int]string{1: "dbo.OrderLine", 2: "Orders"} {
			_, alone, _ := a.ask(tool, map[string]any{"database": handle(billing), "name": name})
			entry := obj(entries[i])
			if entry["asked"] != name || entry["error"] != alone["error"] || fmt.Sprint(entry["detail"]) != fmt.Sprint(alone["detail"]) {
				t.Errorf("%s of %s: %v, alone %v", tool, name, entry, alone)
			}
		}
	}

	// When every name is wrong the whole answer is an error.
	text, body, isError := a.ask(toolDescribeObject, map[string]any{"database": handle(billing), "names": []string{"Zzzzzzzz", ""}})
	entries := list(body["objects"])
	if !isError || len(entries) != 2 || obj(entries[1])["error"] != "Give the object's name." {
		t.Errorf("only wrong names: %s", text)
	}
}

func TestListsOfNamesThatAreRefused(t *testing.T) {
	a := newAsker(t, newFake(t), billing)
	many := make([]string, maxNames)
	for i := range many {
		many[i] = "Customers"
	}
	if text, body, isError := a.ask(toolDescribeObject, map[string]any{"database": handle(billing), "names": many}); isError || len(list(body["objects"])) != maxNames {
		t.Errorf("as many as allowed: %s", text)
	}
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"names": append(many, "Orders")}, "Give at most 8 names in one call. This one has 9."},
		{map[string]any{"names": []string{"Orders"}, "name": "Customers"}, "Give name or names, not both."},
		{map[string]any{"names": []string{"Orders"}, "signature": "integer"}, "name(arguments)"},
		{map[string]any{"names": []string{}}, "Give the object's name."},
	} {
		c.args["database"] = handle(billing)
		if text, _, isError := a.ask(toolGetDefinition, c.args); !isError || !strings.Contains(text, c.want) {
			t.Errorf("%v: %s", c.args, text)
		}
	}
	// The limit the assistant reads is the one that holds.
	if !strings.Contains(namesProp, fmt.Sprintf(`"maxItems":%d`, maxNames)) {
		t.Errorf("the schema gives another limit than %d: %s", maxNames, namesProp)
	}
}

// One name through name answers as it did before names existed: the object's
// fields stand beside the answer's own, not in a list.
func TestOneNameAnswersAsBefore(t *testing.T) {
	a := newAsker(t, newFake(t), billing)
	for tool, fields := range map[string]string{
		toolDescribeObject: "basis database detail detailHeld detailRead foreignKeys notice object referencedBy referencedByCount truncated",
		toolGetDefinition:  "basis database definition notice object sourceRead",
	} {
		text, body, isError := a.ask(tool, map[string]any{"database": handle(billing), "name": "dbo.Orders"})
		for _, field := range strings.Fields(fields) {
			if body[field] == nil {
				t.Errorf("%s has no %s: %s", tool, field, text)
			}
		}
		if isError || len(body) != len(strings.Fields(fields)) {
			t.Errorf("%s has other fields: %s", tool, text)
		}
	}
	text, body, isError := a.ask(toolDescribeObject, map[string]any{"database": handle(billing), "name": "Ordres"})
	if !isError || len(body) != 3 || body["error"] == nil || body["notice"] == nil || len(list(obj(body["detail"])["similar"])) != 2 {
		t.Errorf("a wrong name: %s", text)
	}
}
