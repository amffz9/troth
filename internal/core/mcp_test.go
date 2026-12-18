package core

import (
	"strings"
	"testing"

	"troth/internal/api"
	m "troth/internal/model"
)

func mcpHeld(t *testing.T, c *Core, id m.DatabaseID) api.MCPHeld {
	t.Helper()
	for _, held := range c.MCPDatabases() {
		if held.Database == id {
			return held
		}
	}
	t.Fatalf("no database %s", id)
	return api.MCPHeld{}
}

// What the MCP server takes from the core: held only, never read for it, and
// a search that sees the allowed databases alone.
func TestMCPHeldStructure(t *testing.T) {
	f := newFixture(t, readOnly)

	billing := mcpHeld(t, f.core, f.billingID)
	if !billing.Known || billing.Identity == "" || billing.Problem == "" || billing.Connection != "billing-dev" || billing.Name != "Billing" || !billing.Connected {
		t.Fatalf("before names are loaded: %+v", billing)
	}
	f.loadNames(f.profileID, f.billingID)
	f.loadNames(f.profileID, f.archiveID)
	billing = mcpHeld(t, f.core, f.billingID)
	if !billing.Known || billing.Problem != "" || billing.Names.State != api.UnitRead || billing.Names.Mark.At == nil {
		t.Fatalf("after: %+v", billing)
	}
	archive := mcpHeld(t, f.core, f.archiveID)
	if archive.Identity == billing.Identity {
		t.Fatal("two databases with one identity")
	}

	// Nothing below reaches the server.
	f.catalog.ResetCalls()
	onlyBilling := func(p m.ProfileID, d m.DatabaseID) bool { return p == f.profileID && d == f.billingID }
	view := f.core.MCPSearch("Orders", 50, onlyBilling)
	if len(view.Hits) == 0 {
		t.Fatalf("no hits: %+v", view)
	}
	for _, hit := range view.Hits {
		if hit.Database != "Billing" || hit.Object.Key.DB != f.billingID {
			t.Fatalf("hit outside Billing: %+v", hit)
		}
	}
	if strings.Contains(view.Coverage, "Archive") || !strings.HasPrefix(view.Coverage, "searched names in 1 of 1 databases") {
		t.Fatalf("coverage: %q", view.Coverage)
	}
	columns := f.core.MCPSearch("ArchivedId", 50, onlyBilling)
	if len(columns.Hits) != 0 {
		t.Fatalf("Archive's column found: %+v", columns.Hits)
	}
	if none := f.core.MCPSearch("Orders", 50, func(m.ProfileID, m.DatabaseID) bool { return false }); len(none.Hits) != 0 || none.Total != 0 {
		t.Fatalf("nothing allowed: %+v", none)
	}

	edges, err := f.core.MCPEdges(f.profileID, f.billingID)
	if err != nil || len(edges) != 2 {
		t.Fatalf("edges: %v %v", edges, err)
	}
	orders := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	outline, ok := f.core.MCPOutline(f.profileID, orders)
	if !ok || len(outline.Columns) != 3 || outline.Columns[1].Name != "CustomerId" {
		t.Fatalf("outline: %+v %v", outline, ok)
	}
	if _, err := f.core.Object(f.ctx, f.profileID, orders); err != nil {
		t.Fatal(err)
	}
	if _, err := f.core.Names(f.ctx, f.profileID, f.billingID); err != nil {
		t.Fatal(err)
	}
	_ = f.core.MCPDatabases()
	if calls := f.catalog.Calls(); len(calls) != 0 {
		t.Fatalf("the server was asked: %v", calls)
	}

	// Another database under Archive's name: in question, then accepted with
	// another identity.
	before := archive.Identity
	f.archive.Recreate("02bc-new", "2026-12-16T00:00:00.000")
	f.refresh(f.profileID)
	waitUntil(t, "Archive shows as changed", func() bool {
		return f.databaseView(f.profileID, f.archiveID).Identity == api.Changed
	})
	archive = mcpHeld(t, f.core, f.archiveID)
	if archive.Known || archive.Problem == "" || archive.Identity != before {
		t.Fatalf("changed: %+v", archive)
	}
	f.accept(f.profileID, "Archive")
	archive = mcpHeld(t, f.core, f.archiveID)
	if archive.Identity == before || archive.Identity == "" || !archive.Known {
		t.Fatalf("accepted: %+v", archive)
	}

	// Disconnected: the held names remain, marked as such.
	if err := f.core.Disconnect(f.ctx, f.profileID); err != nil {
		t.Fatal(err)
	}
	billing = mcpHeld(t, f.core, f.billingID)
	if billing.Connected {
		t.Fatalf("disconnected: %+v", billing)
	}
}

func TestMCPIdentity(t *testing.T) {
	guid := "6f1d"
	a := api.MCPIdentity(&m.DatabaseEvidence{Name: "Billing", GUID: &guid, CreateDate: "2026-12-01", State: "ONLINE", ServerName: "a"})
	renamed := api.MCPIdentity(&m.DatabaseEvidence{Name: "Billing2", GUID: &guid, CreateDate: "2026-12-01", State: "OFFLINE", ServerName: "a"})
	other := api.MCPIdentity(&m.DatabaseEvidence{Name: "Billing", GUID: &guid, CreateDate: "2026-12-02", State: "ONLINE", ServerName: "a"})
	if a == "" || a != renamed || a == other || api.MCPIdentity(nil) != "" {
		t.Fatalf("identities: %s %s %s", a, renamed, other)
	}
	noGUID := api.MCPIdentity(&m.DatabaseEvidence{Name: "Billing", CreateDate: "2026-12-01", ServerName: "a"})
	if noGUID == a || noGUID == api.MCPIdentity(&m.DatabaseEvidence{Name: "Other", CreateDate: "2026-12-01", ServerName: "a"}) {
		t.Fatal("without a GUID the name counts")
	}
}
