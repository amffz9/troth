package core

import (
	"strings"
	"testing"

	"troth/internal/api"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

// Section 6.3 marks.

func TestMark_Read(t *testing.T) {
	f := newFixture(t, writable)
	view := f.loadNames(f.profileID, f.billingID)
	mark := view.Database.Names.Mark
	if mark.Kind != api.MarkRead || mark.At == nil || len(mark.Reasons) > 0 {
		t.Fatalf("a read in order has a time and needs no words: %+v", mark)
	}
}

func TestMark_Stale(t *testing.T) {
	f := newFixture(t, writable)
	f.loadNames(f.profileID, f.billingID)
	f.core.Disconnect(f.ctx, f.profileID)
	mark := f.databaseView(f.profileID, f.billingID).Names.Mark
	if mark.Kind != api.MarkStale || len(mark.Reasons) == 0 || mark.At == nil {
		t.Fatalf("stale with a reason: %+v", mark)
	}
}

func TestMark_Partial(t *testing.T) {
	f := newFixture(t, writable)
	f.catalog.SetColumns(f.orders, fake.Col{Name: "Id", Type: "int"}, fake.Col{Name: "Total", Type: "decimal(12,2)", Default: m.Definition{State: m.DefHidden}})
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	view := f.openObject(f.profileID, key)
	if view.Unit.Mark.Kind != api.MarkPartial || !strings.Contains(strings.Join(view.Unit.Mark.Reasons, " "), "1 default(s) hidden") {
		t.Fatalf("partial for a hidden default: %+v", view.Unit.Mark)
	}
	if view.Detail.Columns[1].Default.State != m.DefHidden || view.Detail.Columns[1].Default.Text != "" {
		t.Fatal("hidden stays hidden")
	}
	// A unit loading with nothing held is partial too.
	paused := f.catalog.Pause("detail:after-stamp")
	otherKey := f.keyOf(f.profileID, f.billingID, "dbo", "Customers")
	opening := inBackground(func() api.ObjectView { return f.openObject(f.profileID, otherKey) })
	waitReached(t, paused)
	if linesView := f.heldObject(f.profileID, otherKey); linesView.Unit.State != api.UnitLoading || linesView.Unit.Mark.Kind != api.MarkPartial {
		t.Fatalf("loading: %+v", linesView.Unit)
	}
	paused.Release()
	receive(t, opening)
}

func TestMark_Inconsistent(t *testing.T) {
	f := newFixture(t, writable)
	remove := f.catalog.Hook("names:between-passes", func() { f.billing.AddTable("dbo", "Churn") })
	view := f.loadNames(f.profileID, f.billingID)
	remove()
	if view.Database.Names.Mark.Kind != api.MarkInconsistent {
		t.Fatalf("reads disagreed: %+v", view.Database.Names.Mark)
	}
}

// ✓ is for engines with a real snapshot; a SQL Server read never shows it.
func TestMark_NeverConsistentOnSQLServer(t *testing.T) {
	f := newFixture(t, writable)
	view := f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	objectView := f.openObject(f.profileID, key)
	for _, mark := range []api.Mark{view.Database.Names.Mark, objectView.Unit.Mark} {
		switch mark.Kind {
		case api.MarkRead, api.MarkStale, api.MarkPartial, api.MarkInconsistent, api.MarkNone:
		default:
			t.Fatalf("unexpected mark %q", mark.Kind)
		}
	}
}

// Search always ends with what was and was not searched.
func TestSearchCoverageLine(t *testing.T) {
	f := newFixture(t, writable)
	f.catalog.AddDB("Shop", "g-shop", "c")
	f.refresh(f.profileID)
	f.billing.SetCoverage(m.CoverageUnproven)
	f.connect(f.profileID)
	f.loadNames(f.profileID, f.billingID)
	search := f.core.Search(f.ctx, "nothing-matches", 10)
	if len(search.Hits) != 0 || search.Coverage != "searched names in 1 of 3 databases; only names visible to this login in: Billing; not searched: Archive (names not loaded), Shop (names not loaded)" {
		t.Fatalf("coverage line: %q", search.Coverage)
	}
	search = f.core.Search(f.ctx, "order", 1)
	if search.Total != 3 || len(search.Hits) != 1 || search.Hits[0].Database != "Billing" || search.Hits[0].Connection != "billing-dev" {
		t.Fatalf("hits name their connection and database: %+v", search)
	}
}

func TestDetailsPanel(t *testing.T) {
	f := newFixture(t, writable)
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	f.openObject(f.profileID, key)
	details, err := f.core.Details(f.ctx, f.profileID, f.billingID, &key)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Address", "Peer", "Principal", "Observed evidence", "Evidence strength", "Remembered evidence", "Remembered", "Queries", "TLS", "Read at", "Consistency", "Coverage"}
	got := map[string]string{}
	for _, field := range details.Fields {
		got[field.Label] = field.Value
	}
	for _, reason := range want {
		if _, ok := got[reason]; !ok {
			t.Errorf("details lack %q", reason)
		}
	}
	if !strings.HasPrefix(got["Evidence strength"], "strong") || details.Statement == "" || len(details.Limits) < 3 {
		t.Fatalf("details: %+v", details)
	}
}

// A server can have hundreds of databases; the coverage line stays readable.
func TestCoverageNamesOnlyAFewDatabases(t *testing.T) {
	if got := firstOf([]string{"a", "b", "c", "d", "e", "f"}); got != "a, b, c, d, e, f" {
		t.Error(got)
	}
	if got := firstOf([]string{"a", "b", "c", "d", "e", "f", "g", "h"}); got != "a, b, c, d, e, f and 2 more" {
		t.Error(got)
	}
}
