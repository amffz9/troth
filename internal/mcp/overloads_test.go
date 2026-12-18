package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"troth/internal/api"
	m "troth/internal/model"
)

// overloaded adds two PostgreSQL-style overloads of one function to Billing:
// the same schema and name, told apart by the argument list in the key.
type overloaded struct{ planted }

var overloads = []m.Object{
	{Key: m.ObjectKey{DB: billing.Database, Class: m.ClassFunction, ID: "9001", Signature: "integer"}, Schema: "dbo", Name: "total"},
	{Key: m.ObjectKey{DB: billing.Database, Class: m.ClassFunction, ID: "9002", Signature: "integer, text"}, Schema: "dbo", Name: "total"},
}

func (o overloaded) Names(ctx context.Context, id m.ProfileID, db m.DatabaseID) (api.NamesView, error) {
	names, err := o.Fake.Names(ctx, id, db)
	if db == billing.Database {
		for _, obj := range overloads {
			names.Objects = append(names.Objects, api.ObjectRow{Object: obj, State: api.UnitNotLoaded})
		}
	}
	return names, err
}

func (o overloaded) Object(ctx context.Context, id m.ProfileID, key m.ObjectKey) (api.ObjectView, error) {
	for _, obj := range overloads {
		if obj.Key == key {
			names, _ := o.Fake.Names(ctx, id, key.DB)
			return api.ObjectView{Profile: id, Database: names.Database, Key: key, Unit: api.Unit{State: api.UnitNotLoaded}}, nil
		}
	}
	return o.Fake.Object(ctx, id, key)
}

func (o overloaded) MCPSearch(query string, limit int, allow func(m.ProfileID, m.DatabaseID) bool) api.SearchView {
	view := o.Fake.MCPSearch(query, limit, allow)
	if strings.Contains("total", strings.ToLower(query)) && allow(billing.Profile, billing.Database) {
		for _, obj := range overloads {
			view.Hits = append(view.Hits, api.SearchHit{Profile: billing.Profile, Object: obj})
		}
		view.Total = len(view.Hits)
	}
	return view
}

// Overloads are listed and found with their argument lists; a name alone
// that has several gets the list to choose from.
func TestOverloadsAreToldApart(t *testing.T) {
	f := newFake(t)
	st := overloaded{planted{Fake: f, label: "billing-dev", naming: "billing-dev"}}
	held := indexHeld(st.MCPDatabases())[billing]
	sc := newScope([]approval{{Profile: billing.Profile, Database: billing.Database, Identity: held.Identity}}, st.MCPDatabases())
	ask := func(tool, args string) (string, bool) {
		out := answer(context.Background(), st, sc, tool, json.RawMessage(args))
		data, _ := json.Marshal(out.result)
		return string(data), out.result.IsError
	}
	db := `"database":"` + handle(billing) + `"`

	listed, _ := ask(toolListObjects, `{`+db+`,"name":"total"}`)
	for _, want := range []string{`signature\":\"integer\"`, `signature\":\"integer, text\"`} {
		if !strings.Contains(listed, want) {
			t.Errorf("list_objects does not show %s: %s", want, listed)
		}
	}
	found, _ := ask(toolSearch, `{"query":"total"}`)
	if !strings.Contains(found, `signature\":\"integer, text\"`) {
		t.Errorf("search does not show the signature: %s", found)
	}

	for _, tool := range []string{toolDescribeObject, toolGetDefinition} {
		both, isError := ask(tool, `{`+db+`,"name":"total"}`)
		if !isError || !strings.Contains(both, "signature of the one meant") || !strings.Contains(both, `signature\":\"integer\"`) {
			t.Errorf("%s with a name that has overloads: %s", tool, both)
		}
		for _, args := range []string{`"name":"total","signature":"INTEGER,text"`, `"name":"total(integer, text)"`} {
			one, _ := ask(tool, `{`+db+`,`+args+`}`)
			if strings.Contains(one, "Several objects match") || !strings.Contains(one, `signature\":\"integer, text\"`) {
				t.Errorf("%s with %s: %s", tool, args, one)
			}
		}
	}
}

// A foreign key into another database (MySQL) has its end described without
// any name: not of the database, not of the table, whatever its state.
func TestEndsInAnotherDatabaseAreNameless(t *testing.T) {
	for _, state := range []m.EndState{m.EndOutsideScope, m.EndNotAccessible, m.EndMissing, m.EndUnknown, m.EndResolved} {
		end := m.EdgeEnd{State: state, Database: "Payroll", Schema: "", Name: "Employees", Columns: []string{"EmployeeId"},
			Key: m.ObjectKey{DB: billing.Database, Class: m.ClassTable, ID: "Employees"}}
		out := endOf(end, billing.Database, map[m.ObjectKey]m.Object{end.Key: {Name: "Employees"}})
		data, _ := json.Marshal(out)
		if out.State != "outside-database" || strings.Contains(string(data), "Payroll") || strings.Contains(string(data), "Employee") {
			t.Errorf("%s: %s", state, data)
		}
	}
}
