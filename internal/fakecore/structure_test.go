package fakecore

import (
	"slices"
	"testing"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// In the demo a column added in a query tab shows, once committed, on the
// table's page and in completion; a rolled back one does not.
func TestDemoColumnAddedInAQueryShows(t *testing.T) {
	f := New()
	f.Delay = 0
	defer f.Close()
	tab, err := f.OpenQuery(t.Context(), "p-billing", "p-billing/billing")
	if err != nil {
		t.Fatal(err)
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for range 500 {
			if ok() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("never happened: %s", what)
	}
	run := func(text string) api.QueryView {
		t.Helper()
		if _, err := f.RunQuery(t.Context(), tab.ID, api.QueryInput{Text: text}); err != nil {
			t.Fatal(err)
		}
		var view api.QueryView
		until("the run ends", func() bool {
			view, _ = f.Query(t.Context(), tab.ID)
			return view.Run != nil && view.Run.State != api.RunRunning
		})
		return view
	}
	offered := func(text string) []string {
		completion, err := f.CompleteQuery(t.Context(), tab.ID, api.CompletionWanted{Text: text, At: len(text)})
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, item := range completion.Items {
			names = append(names, item.Insert)
		}
		return names
	}
	commit := func(yes bool) {
		t.Helper()
		if _, err := f.EndTransaction(t.Context(), tab.ID, yes); err != nil {
			t.Fatal(err)
		}
		until("the transaction ends", func() bool { view, _ := f.Query(t.Context(), tab.ID); return !view.Transaction.Open })
	}
	const columns = "SELECT * FROM dbo.Customers AS c WHERE c."

	if view := run("ALTER TABLE dbo.Customers ADD Discarded int"); view.Run.State != api.RunDone || !view.Transaction.Open {
		t.Fatalf("run: %+v", view.Run)
	}
	commit(false)
	view := run("ALTER TABLE dbo.Customers ADD Note nvarchar(50) NULL")
	if slices.Contains(offered(columns), "Note") {
		t.Fatal("offered before the commit")
	}
	if view.Run.State != api.RunDone {
		t.Fatalf("run: %+v", view.Run)
	}
	commit(true)
	until("completion offers the new column", func() bool { return slices.Contains(offered(columns), "Note") })
	if slices.Contains(offered(columns), "Discarded") {
		t.Error("a column that was rolled back is offered")
	}
	names, err := f.Names(t.Context(), "p-billing", "p-billing/billing")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range names.Objects {
		if row.Object.Name != "Customers" {
			continue
		}
		page, err := f.Object(t.Context(), "p-billing", row.Object.Key)
		if err != nil || page.Detail == nil || !slices.ContainsFunc(page.Detail.Columns, func(column m.Column) bool { return column.Name == "Note" && column.Type == "nvarchar(50)" }) {
			t.Errorf("the table's page: %+v, %v", page.Detail, err)
		}
	}
}
