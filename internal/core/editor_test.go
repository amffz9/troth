package core

import (
	"fmt"
	"testing"

	"troth/internal/api"
	"troth/internal/complete"
	m "troth/internal/model"
	"troth/internal/query"
)

func editorColumns(catalog complete.Catalog, text string) []string {
	var names []string
	for _, item := range complete.At(api.CompletionWanted{Text: text, At: len(text)}, catalog).Items {
		if item.Kind == api.SuggestColumn {
			names = append(names, item.Label)
		}
	}
	return names
}

// An editor's catalog has the target and its approved further databases only,
// with generations for each; nothing once disconnected, and nothing of a
// database that has become another one.
func TestEditorCatalog(t *testing.T) {
	f := newFixture(t, writable)
	f.loadNames(f.profileID, f.billingID)
	f.loadNames(f.profileID, f.archiveID)
	text := "SELECT a. FROM Billing.dbo.Orders o JOIN Archive.dbo.Orders a ON 1 = 1"
	at := len("SELECT a.")

	target := api.EditorTarget{Profile: f.profileID, Database: f.billingID}
	catalog, info := f.core.EditorCatalog(target)
	if info.Problem != "" || info.DatabaseName != "Billing" || len(catalog.Databases) != 1 || !catalog.Databases[0].Own {
		t.Fatalf("Billing alone: %+v %+v", info, catalog.Databases)
	}
	if got := editorColumns(catalog, text[:at]+text[at:]); len(got) != 0 {
		t.Fatalf("Archive not approved, yet offered: %v", got)
	}
	if _, ok := info.Generations[f.billingID]; !ok || len(info.Generations) != 1 {
		t.Fatalf("generations: %+v", info.Generations)
	}

	target.Also = []m.DatabaseID{f.archiveID}
	catalog, info = f.core.EditorCatalog(target)
	if info.Problem != "" || len(catalog.Databases) != 2 || len(info.Generations) != 2 {
		t.Fatalf("with Archive: %+v %+v", info, catalog.Databases)
	}
	got := complete.At(api.CompletionWanted{Text: text, At: at}, catalog)
	if len(got.Items) == 0 || got.Items[0].Label != "ArchivedId" {
		t.Fatalf("after a.: %+v", got.Items)
	}
	before := info.Generations[f.archiveID]

	// Another database under Archive's name: Archive's generation moves on.
	f.archive.Recreate("02bc-new", "2026-12-16T00:00:00.000")
	f.refresh(f.profileID)
	waitUntil(t, "Archive shows as changed", func() bool {
		return f.databaseView(f.profileID, f.archiveID).Identity == api.Changed
	})
	catalog, info = f.core.EditorCatalog(target)
	if info.Generations[f.archiveID] == before {
		t.Fatal("Archive's generation did not change with its identity")
	}
	if cols := complete.At(api.CompletionWanted{Text: text, At: at}, catalog).Items; len(cols) != 0 {
		t.Fatalf("columns of a replaced Archive: %+v", cols)
	}

	// The target itself replaced: no names at all.
	f.billing.Recreate("6f1d-new", "2026-12-16T00:00:00.000")
	f.refresh(f.profileID)
	waitUntil(t, "Billing shows as changed", func() bool {
		return f.databaseView(f.profileID, f.billingID).Identity == api.Changed
	})
	if catalog, info = f.core.EditorCatalog(target); info.Problem == "" || len(catalog.Databases) != 0 {
		t.Fatalf("replaced target still gives names: %+v", info)
	}

	if err := f.core.Disconnect(f.ctx, f.profileID); err != nil {
		t.Fatal(err)
	}
	if _, info = f.core.EditorCatalog(api.EditorTarget{Profile: f.profileID, Database: f.archiveID}); info.Problem == "" {
		t.Fatal("a disconnected connection still gives names")
	}
	if _, info = f.core.EditorCatalog(api.EditorTarget{Profile: "nobody", Database: f.billingID}); !info.Missing {
		t.Fatal("an unknown connection is not reported missing")
	}
}

// BenchmarkEditor measures what an editor's request costs on a connection
// with many databases: reading the catalog, and checking that it still holds.
func BenchmarkEditor(b *testing.B) {
	for _, databases := range []int{1, 100, 1000} {
		core := &Core{profiles: map[m.ProfileID]*profileState{}}
		profile := newProfState(m.Profile{ID: "p", Label: "many"}, SystemClock.Now())
		profile.transport = api.Connected
		for i := range databases {
			id := m.DatabaseID(fmt.Sprintf("d%d", i))
			profile.databases[id] = &databaseState{id: id, name: string(id)}
		}
		core.profiles["p"] = profile
		target := api.EditorTarget{Profile: "p", Database: "d0"}
		host := queryHost{core: core}
		b.Run(fmt.Sprintf("catalog/%d", databases), func(b *testing.B) {
			for b.Loop() {
				found, err := host.Target("p", "d0")
				if err != nil {
					b.Fatal(err)
				}
				query.EditorCatalog(found, host.Held("p"), nil)
			}
		})
		b.Run(fmt.Sprintf("check/%d", databases), func(b *testing.B) {
			for b.Loop() {
				core.EditorInfo(target)
			}
		})
	}
}
