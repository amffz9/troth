package fakecore

import (
	"context"
	"slices"
	"testing"

	"troth/internal/api"
	"troth/internal/complete"
	m "troth/internal/model"
)

func columnsAt(catalog complete.Catalog, text string, at int) []string {
	var names []string
	for _, item := range complete.At(api.CompletionWanted{Text: text, At: at}, catalog).Items {
		if item.Kind == api.SuggestColumn {
			names = append(names, item.Label)
		}
	}
	return names
}

// The demo's editor catalog: Billing alone, then with Archive approved; the
// same Orders name gives each database's own columns; nothing once Archive or
// the connection is gone.
func TestEditorCatalogDemo(t *testing.T) {
	f := New()
	f.Delay = 0
	demo := AddEditorDemo(f)
	text := "SELECT o., a. FROM Billing.dbo.Orders AS o JOIN Archive.dbo.Orders a ON a.OrderId = o.Id"
	afterO, afterA := len("SELECT o."), len("SELECT o., a.")

	target := api.EditorTarget{Profile: demo.Profile, Database: demo.Billing}
	catalog, info := f.EditorCatalog(target)
	if info.Problem != "" || info.Connection != "shop-dev" || info.DatabaseName != "Billing" || len(catalog.Databases) != 1 {
		t.Fatalf("Billing alone: %+v, %d databases", info, len(catalog.Databases))
	}
	if got := columnsAt(catalog, text, afterO); !slices.Equal(got, []string{"Id", "PlacedAt", "CustomerId", "Total"}) {
		t.Fatalf("after o.: %v", got)
	}
	if got := columnsAt(catalog, text, afterA); len(got) != 0 {
		t.Fatalf("Archive is not approved, yet after a.: %v", got)
	}

	target.Also = []m.DatabaseID{demo.Archive}
	catalog, info = f.EditorCatalog(target)
	if len(catalog.Databases) != 2 || len(info.Generations) != 2 || info.Names[demo.Archive] != "Archive" {
		t.Fatalf("with Archive: %+v", info)
	}
	if got := columnsAt(catalog, text, afterA); !slices.Equal(got, []string{"ArchiveId", "OrderId", "ArchivedAt"}) {
		t.Fatalf("after a.: %v", got)
	}
	if got := columnsAt(catalog, text, afterO); !slices.Contains(got, "PlacedAt") || slices.Contains(got, "ArchivedAt") {
		t.Fatalf("after o. with Archive approved: %v", got)
	}

	before := info.Generations[demo.Archive]
	SetEditorDemoIdentity(f, demo.Profile, demo.Archive, true)
	catalog, info = f.EditorCatalog(target)
	if info.Generations[demo.Archive] == before {
		t.Fatal("Archive's generation did not change with its identity")
	}
	if got := columnsAt(catalog, text, afterA); len(got) != 0 {
		t.Fatalf("a replaced Archive still gives columns: %v", got)
	}
	SetEditorDemoIdentity(f, demo.Profile, demo.Billing, true)
	if _, info = f.EditorCatalog(target); info.Problem == "" {
		t.Fatal("a replaced target still gives names")
	}
	SetEditorDemoIdentity(f, demo.Profile, demo.Billing, false)
	if _, info = f.EditorCatalog(target); info.Problem != "" {
		t.Fatalf("after the identity is back: %s", info.Problem)
	}

	if err := f.Disconnect(context.Background(), demo.Profile); err != nil {
		t.Fatal(err)
	}
	if _, info = f.EditorCatalog(target); info.Problem == "" {
		t.Fatal("a disconnected connection still gives names")
	}
	if _, info = f.EditorCatalog(api.EditorTarget{Profile: "nobody", Database: demo.Billing}); !info.Missing {
		t.Fatal("an unknown connection is not missing")
	}
}
