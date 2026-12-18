package fakecore

import (
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// In the demo a row can be followed by its foreign keys and changed, and the
// change shows once it is read back, as on a server.
func TestDemoRowsCanBeFollowedAndChanged(t *testing.T) {
	f := New()
	f.Delay = 0
	defer f.Close()
	tab, err := f.OpenQuery(t.Context(), "p-billing", "p-billing/billing")
	if err != nil {
		t.Fatal(err)
	}
	wait := func(what string, ok func(api.QueryView) bool) api.QueryView {
		t.Helper()
		for range 500 {
			if view, _ := f.Query(t.Context(), tab.ID); ok(view) {
				return view
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("never happened: %s", what)
		return api.QueryView{}
	}
	run := func(text string) api.QueryView {
		t.Helper()
		if _, err := f.RunQuery(t.Context(), tab.ID, api.QueryInput{Text: text}); err != nil {
			t.Fatal(err)
		}
		return wait("the run ends", func(view api.QueryView) bool { return view.Run != nil && view.Run.State != api.RunRunning })
	}

	view := run("SELECT TOP 20 * FROM dbo.Orders")
	source := view.Run.Results[0].Source
	if source == nil || source.Key == nil || source.Key.Name != "PK_Orders" || source.Fixed != "" {
		t.Fatalf("orders: %+v, %s", source, view.Run.Results[0].NoSource)
	}
	row := api.RowWanted{Run: view.Run.Number}
	actions, err := f.RowActions(t.Context(), tab.ID, row)
	if err != nil || len(actions.Links) == 0 {
		t.Fatalf("%+v, %v", actions, err)
	}
	followed, err := f.FollowKey(t.Context(), tab.ID, api.FollowWanted{RowWanted: row, Link: 0})
	if err != nil || !strings.Contains(followed.Text, "FROM [dbo].[Customers]\nWHERE [Id] = ") {
		t.Fatalf("followed %+v, %v", followed, err)
	}
	if found := run(followed.Text); found.Run.Results[0].Rows != 1 {
		t.Errorf("following a key found %d rows", found.Run.Results[0].Rows)
	}

	customers := run("SELECT Id, Name, Email FROM dbo.Customers")
	if _, err := f.EditRow(t.Context(), tab.ID, api.RowEdit{RowWanted: api.RowWanted{Run: customers.Run.Number, Row: 2}, Kind: api.EditUpdate,
		Values: []api.CellValue{{Column: 1, Text: "Fjord & Sons"}}}); err != nil {
		t.Fatal(err)
	}
	view = wait("the change is done", func(view api.QueryView) bool { return view.Run.Editing == "" })
	rows, _ := f.QueryRows(t.Context(), tab.ID, api.RowsWanted{Run: customers.Run.Number, From: 2, Count: 1})
	if !view.Transaction.Open || len(rows.Rows) != 1 || deref(rows.Rows[0][1]) != "Fjord & Sons" {
		t.Errorf("after the change: %+v, %v; %+v", view.Transaction, rows.Rows, view.Run.Messages)
	}
	if _, err := f.EndTransaction(t.Context(), tab.ID, false); err != nil {
		t.Fatal(err)
	}
	wait("the rollback", func(view api.QueryView) bool { return !view.Transaction.Open })
	again := run("SELECT Id, Name, Email FROM dbo.Customers")
	rows, _ = f.QueryRows(t.Context(), tab.ID, api.RowsWanted{Run: again.Run.Number, From: 2, Count: 1})
	if deref(rows.Rows[0][1]) == "Fjord & Sons" {
		t.Error("a change that was rolled back is still there")
	}
}

func deref(value m.QueryValue) string {
	if value == nil {
		return "NULL"
	}
	return *value
}
