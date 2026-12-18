package fakecore

import (
	"encoding/json"
	"strings"
	"testing"

	"troth/internal/api"
	"troth/internal/mcp"
	m "troth/internal/model"
)

var _ mcp.Structure = (*Fake)(nil)

func heldOf(t *testing.T, f *Fake, id m.DatabaseID) api.MCPHeld {
	t.Helper()
	for _, held := range f.MCPDatabases() {
		if held.Database == id {
			return held
		}
	}
	t.Fatalf("no database %s", id)
	return api.MCPHeld{}
}

func TestMCPHeldDemo(t *testing.T) {
	f := New()
	f.Delay = 0
	defer f.Close()
	ctx := t.Context()
	before, _ := json.Marshal(f.Connections(ctx))

	billing := heldOf(t, f, "p-billing/billing")
	if !billing.Known || billing.Problem != "" || billing.Identity == "" || billing.Connection != "billing-dev" || !billing.Connected ||
		billing.Names.Mark.At == nil || billing.Coverage != m.CoverageFull {
		t.Fatalf("billing: %+v", billing)
	}
	for _, id := range []m.DatabaseID{"p-billing/ledger", "p-billing/legacy", "p-billing/shop"} {
		if held := heldOf(t, f, id); held.Known || held.Problem == "" {
			t.Fatalf("%s: %+v", id, held)
		}
	}
	if shop := heldOf(t, f, "p-billing/shop"); shop.Identity != "" {
		t.Fatalf("shop has an identity: %+v", shop)
	}
	if renamed := heldOf(t, f, "p-billing/billing2025"); !renamed.Known || !strings.Contains(renamed.Problem, "no names") {
		t.Fatalf("not loaded: %+v", renamed)
	}
	if old := heldOf(t, f, "p-old/inventory"); old.Connected || !old.Known || old.Problem != "" {
		t.Fatalf("held, not connected: %+v", old)
	}

	onlyBilling := func(p m.ProfileID, d m.DatabaseID) bool { return d == "p-billing/billing" }
	view := f.MCPSearch("Orders", 100, onlyBilling)
	if len(view.Hits) == 0 {
		t.Fatal("no hits")
	}
	for _, hit := range view.Hits {
		if hit.Object.Key.DB != "p-billing/billing" {
			t.Fatalf("hit outside Billing: %+v", hit)
		}
	}
	if strings.Contains(view.Coverage, "Reporting") || !strings.HasPrefix(view.Coverage, "searched names in 1 of 1 databases") {
		t.Fatalf("coverage: %q", view.Coverage)
	}
	if none := f.MCPSearch("Orders", 100, func(m.ProfileID, m.DatabaseID) bool { return false }); len(none.Hits) != 0 {
		t.Fatalf("nothing allowed: %+v", none)
	}
	edges, err := f.MCPEdges("p-billing", "p-billing/billing")
	if err != nil || len(edges) != 4 {
		t.Fatalf("edges: %d %v", len(edges), err)
	}
	if edges, _ := f.MCPEdges("p-billing", "p-billing/billing2025"); len(edges) != 0 {
		t.Fatal("edges of a database whose names are not loaded")
	}
	if _, ok := f.MCPOutline("p-billing", m.ObjectKey{}); ok {
		t.Fatal("an outline from nowhere")
	}

	after, _ := json.Marshal(f.Connections(ctx))
	if string(before) != string(after) {
		t.Fatal("the demo changed")
	}
}
