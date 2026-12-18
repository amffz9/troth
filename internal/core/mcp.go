package core

import (
	"fmt"
	"slices"
	"strings"

	"troth/internal/api"
	m "troth/internal/model"
)

// What the MCP server (internal/mcp) needs of the core, beyond the held views
// Names and Object: which databases are held and whether each is the one
// remembered, the held foreign keys and outlines of one database, and a name
// search limited to the databases the user approved. None of it does I/O, so
// nothing an assistant asks can open a connection or start a read.

// MCPDatabases describes every database the core has an entry for.
func (c *Core) MCPDatabases() []api.MCPHeld {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []api.MCPHeld
	for _, entry := range c.searchOrderLocked() {
		profile, database := entry.profile, entry.database
		view := c.databaseViewLocked(profile, database)
		held := api.MCPHeld{
			Profile: profile.settings.ID, Database: database.id, Connection: profile.settings.Label, Name: database.name,
			AssistantConnection: api.MCPConnectionName(profile.settings),
			Engine:              profile.settings.Engine, Connected: profile.transport == api.Connected && profile.conn != nil,
			Names: view.Names, Coverage: view.Coverage, Generation: editorGeneration(profile, database),
		}
		if database.known != nil {
			held.Identity = api.MCPIdentity(&database.known.Evidence)
		}
		row, why := classify(profile, database)
		switch {
		case row == rowIdentity || row == rowUnknown:
			held.Problem = why
		case database.names == nil || !database.names.hasData:
			held.Known = true
			held.Problem = api.MCPNoNames
		default:
			held.Known = true
		}
		out = append(out, held)
	}
	return out
}

// MCPEdges returns the foreign keys of the held name list.
func (c *Core) MCPEdges(profileID m.ProfileID, databaseID m.DatabaseID) ([]m.Edge, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, database, err := c.dbLocked(profileID, databaseID)
	if err != nil {
		return nil, err
	}
	if database.names == nil || !database.names.hasData || database.names.names == nil {
		return nil, nil
	}
	edges := make([]m.Edge, 0, len(database.names.names.Edges))
	for _, edge := range database.names.names.Edges {
		edges = append(edges, cloneEdge(edge))
	}
	return edges, nil
}

// MCPOutline returns the columns and keys of an object as the name list read
// them, for an object whose detail is not held.
func (c *Core) MCPOutline(profileID m.ProfileID, key m.ObjectKey) (m.Outline, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, database, err := c.dbLocked(profileID, key.DB)
	if err != nil || database.names == nil || !database.names.hasData || database.names.names == nil {
		return m.Outline{}, false
	}
	outline, ok := database.names.names.Outlines[key]
	if !ok {
		return m.Outline{}, false
	}
	return m.Outline{Columns: slices.Clone(outline.Columns), Keys: slices.Clone(outline.Keys), Parameters: slices.Clone(outline.Parameters)}, true
}

// MCPSearch is Search over the databases allow accepts, and no others: the
// coverage line names only those.
func (c *Core) MCPSearch(query string, limit int, allow func(m.ProfileID, m.DatabaseID) bool) api.SearchView {
	lists, coverage := c.mcpSearchLists(allow)
	needle := strings.ToLower(strings.TrimSpace(query))
	var names, columns hitList
	for _, list := range lists {
		for _, object := range list.names.Objects {
			hit := list.hit
			hit.Object = object
			names.add(hit, object.Match(needle), limit)
			if needle == "" {
				continue
			}
			for _, column := range list.names.Outlines[object.Key].Columns {
				if match := m.MatchName(column.Name, needle); match != m.NoMatch {
					found := column
					hit.Column = &found
					columns.add(hit, match, limit)
				}
			}
		}
	}
	hits := append(names.inOrder(), columns.inOrder()...)
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return api.SearchView{Hits: hits, Total: names.total + columns.total, Coverage: coverage}
}

func (c *Core) mcpSearchLists(allow func(m.ProfileID, m.DatabaseID) bool) ([]searchList, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var lists []searchList
	var coverage searchCoverage
	allowed := 0
	for _, entry := range c.searchOrderLocked() {
		if !allow(entry.profile.settings.ID, entry.database.id) {
			continue
		}
		allowed++
		label := entry.profile.settings.Label + "/" + entry.database.name
		if why := notSearchable(entry.profile, entry.database); why != "" {
			coverage.notSearched = append(coverage.notSearched, fmt.Sprintf("%s (%s)", label, why))
			continue
		}
		unit := entry.database.names
		reasons := namesReasons(entry.profile, entry.database)
		coverage.add(label, unit, reasons)
		lists = append(lists, searchList{names: unit.names, hit: api.SearchHit{
			Profile: entry.profile.settings.ID, Connection: entry.profile.settings.Label,
			Database: entry.database.name, ReadOnly: entry.profile.readOnly(entry.database), Tag: entry.profile.tagOf(entry.database),
			Mark: markFor(unit, reasons.stale, reasons.partial),
		}})
	}
	return lists, coverage.line(allowed)
}
