// The editor catalog of the demo: what an editor bound to a target may
// complete from, with the same rules as the real core (internal/core/editor.go).

package fakecore

import (
	"troth/internal/api"
	"troth/internal/complete"
	m "troth/internal/model"
	"troth/internal/query"
)

// EditorCatalog returns the target's database and its approved further
// databases, as held, with a query tab's refusals. A connection that is not
// up, or a database that has become another one, gives nothing.
func (f *Fake) EditorCatalog(target api.EditorTarget) (complete.Catalog, api.EditorCatalogInfo) {
	info := f.EditorInfo(target)
	if info.Problem != "" {
		return complete.Catalog{}, info
	}
	host := queryHost{f}
	t, err := host.Target(target.Profile, target.Database)
	if err != nil {
		return complete.Catalog{}, api.EditorCatalogInfo{Missing: true, Problem: "Troth has no such database."}
	}
	return query.EditorCatalog(t, host.Held(target.Profile), target.Also), info
}

// EditorInfo is EditorCatalog without the names.
func (f *Fake) EditorInfo(target api.EditorTarget) api.EditorCatalogInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	conn, err := f.conn(target.Profile)
	if err != nil {
		return api.EditorCatalogInfo{Missing: true, Problem: "Troth has no such connection."}
	}
	db, err := conn.db(target.Database)
	if err != nil {
		return api.EditorCatalogInfo{Missing: true, Connection: conn.profile.Label, Problem: "Troth has no such database under " + conn.profile.Label + "."}
	}
	info := api.EditorCatalogInfo{Connection: conn.profile.Label, DatabaseName: db.name, ReadOnly: readOnly(conn, db),
		Generations: map[m.DatabaseID]api.EditorGeneration{}, Names: map[m.DatabaseID]string{}}
	for _, id := range append([]m.DatabaseID{target.Database}, target.Also...) {
		if other, err := conn.db(id); err == nil {
			info.Generations[id] = editorGeneration(conn, other)
			info.Names[id] = other.name
		}
	}
	switch {
	case conn.transport != api.Connected:
		info.Problem = "Troth is not connected to " + conn.profile.Label + "."
	case db.identity == api.Changed || db.identity == api.NotListed || db.identity == api.Unknown:
		_, read, _ := decide(conn, db)
		info.Problem = read.Reason
		if info.Problem == "" {
			info.Problem = "Another database answers under the name " + db.name + "."
		}
	}
	return info
}

// editorGeneration: the demo has no read counter, so the number of objects
// and whether names are held stand in for one.
func editorGeneration(conn *fakeConnection, db *fakeDatabase) api.EditorGeneration {
	g := api.EditorGeneration{Session: uint64(conn.session), Database: db.generation, Validity: uint64(db.revision), Names: uint64(len(db.objects)) << 1}
	if db.loaded {
		g.Names |= 1
	}
	if db.identity != api.Matching {
		g.Validity |= 1 << 63
	}
	return g
}
