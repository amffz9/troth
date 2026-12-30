package core

import (
	"troth/internal/api"
	"troth/internal/complete"
	m "troth/internal/model"
	"troth/internal/query"
)

// EditorCatalog is what an editor bound to target may complete from: the
// target's database and its approved further databases, as held now, with
// the refusals of a query tab. Nothing is read for it. Names are given only
// while the connection is up and the database is the one remembered under its
// name: an editor never sees names of a database that has become another one,
// or of a connection that was closed.
func (c *Core) EditorCatalog(target api.EditorTarget) (complete.Catalog, api.EditorCatalogInfo) {
	info := c.EditorInfo(target)
	if info.Problem != "" {
		return complete.Catalog{}, info
	}
	host := queryHost{core: c}
	t, err := host.Target(target.Profile, target.Database)
	if err != nil {
		return complete.Catalog{}, api.EditorCatalogInfo{Missing: true, Problem: "Troth has no such database."}
	}
	return query.EditorCatalog(t, host.Held(target.Profile), target.Also), info
}

// EditorInfo reads the generations of a target and whether it can be used.
// EditorCatalog calls it before it reads the names: a change after this point makes
// the answer that uses the catalog look out of date, never the other way.
func (c *Core) EditorInfo(target api.EditorTarget) api.EditorCatalogInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	profile, ok := c.profiles[target.Profile]
	if !ok {
		return api.EditorCatalogInfo{Missing: true, Problem: "Troth has no such connection."}
	}
	database, ok := profile.databases[target.Database]
	if !ok {
		return api.EditorCatalogInfo{Missing: true, Connection: profile.settings.Label, Problem: "Troth has no such database under " + profile.settings.Label + "."}
	}
	info := api.EditorCatalogInfo{
		Connection: profile.settings.Label, DatabaseName: database.name, ReadOnly: profile.readOnly(database),
		Generations: map[m.DatabaseID]api.EditorGeneration{}, Names: map[m.DatabaseID]string{},
	}
	for _, id := range append([]m.DatabaseID{target.Database}, target.Also...) {
		if db, ok := profile.databases[id]; ok {
			info.Generations[id] = editorGeneration(profile, db)
			info.Names[id] = db.name
		}
	}
	switch row, why := classify(profile, database); {
	case profile.transport != api.Connected || profile.conn == nil:
		info.Problem = "Troth is not connected to " + profile.settings.Label + "."
	case row == rowIdentity || row == rowUnknown:
		info.Problem = why
	}
	return info
}

func editorGeneration(profile *profileState, database *databaseState) api.EditorGeneration {
	g := api.EditorGeneration{Session: profile.session, Database: database.generation, Validity: database.validity}
	if database.names != nil {
		g.Names = database.names.generation
	}
	return g
}
