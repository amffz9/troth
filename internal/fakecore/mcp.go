// What the MCP server needs of the demo, with the same rules as the real core
// (internal/core/mcp.go). Nothing here reads, connects or changes anything.

package fakecore

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"troth/internal/api"
	m "troth/internal/model"
)

// MCPDatabases describes every database of the demo.
func (f *Fake) MCPDatabases() []api.MCPHeld {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []api.MCPHeld
	for _, conn := range f.conns {
		for _, db := range conn.dbs {
			view := f.dbView(conn, db)
			held := api.MCPHeld{
				Profile: conn.profile.ID, Database: db.id, Connection: conn.profile.Label, Name: db.name,
				AssistantConnection: api.MCPConnectionName(conn.profile),
				Engine:              conn.profile.Engine, Identity: api.MCPIdentity(db.known), Connected: conn.transport == api.Connected,
				Names: view.Names, Coverage: db.coverage, Generation: editorGeneration(conn, db),
			}
			switch {
			case db.identity != api.Matching || db.known == nil:
				_, read, _ := decide(conn, db)
				held.Problem = read.Reason
				if held.Problem == "" {
					held.Problem = "Troth does not know which database answers under this name."
				}
			case !db.loaded:
				held.Known = true
				held.Problem = api.MCPNoNames
			default:
				held.Known = true
			}
			out = append(out, held)
		}
	}
	return out
}

// MCPEdges returns the held foreign keys of a database.
func (f *Fake) MCPEdges(id m.ProfileID, dbID m.DatabaseID) ([]m.Edge, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	conn, err := f.conn(id)
	if err != nil {
		return nil, err
	}
	db, err := conn.db(dbID)
	if err != nil {
		return nil, err
	}
	if !db.loaded {
		return nil, nil
	}
	return slices.Clone(db.edges), nil
}

// MCPOutline: the demo keeps no outlines apart from details.
func (f *Fake) MCPOutline(id m.ProfileID, key m.ObjectKey) (m.Outline, bool) {
	return m.Outline{}, false
}

// MCPSearch is Search over the databases allow accepts, and no others.
func (f *Fake) MCPSearch(query string, limit int, allow func(m.ProfileID, m.DatabaseID) bool) api.SearchView {
	f.mu.Lock()
	defer f.mu.Unlock()
	needle := strings.ToLower(strings.TrimSpace(query))
	if limit <= 0 {
		limit = 100
	}
	var view api.SearchView
	var columnHits []api.SearchHit
	var notSearched []string
	total, searched := 0, 0
	for _, conn := range f.conns {
		for _, db := range conn.dbs {
			if !allow(conn.profile.ID, db.id) {
				continue
			}
			total++
			label := conn.profile.Label + "/" + db.name
			_, _, search := decide(conn, db)
			switch {
			case !search.Allow:
				notSearched = append(notSearched, fmt.Sprintf("%s (%s)", label, wordFor(db)))
				continue
			case !db.loaded:
				notSearched = append(notSearched, label+" (names not loaded)")
				continue
			}
			searched++
			for _, object := range db.objects {
				if object.unlisted {
					continue
				}
				hit := api.SearchHit{Profile: conn.profile.ID, Connection: conn.profile.Label, Database: db.name,
					ReadOnly: readOnly(conn, db), Tag: tagOf(conn, db), Object: object.obj, Mark: object.mark}
				if needle != "" {
					columnHits = append(columnHits, columnsFound(object, hit, needle)...)
				}
				if object.obj.Match(needle) != m.NoMatch {
					view.Hits = append(view.Hits, hit)
				}
			}
		}
	}
	sort.SliceStable(view.Hits, func(i, j int) bool {
		return view.Hits[i].Object.Match(needle) < view.Hits[j].Object.Match(needle)
	})
	view.Hits = append(view.Hits, columnHits...)
	view.Total = len(view.Hits)
	view.Hits = view.Hits[:min(view.Total, limit)]
	view.Coverage = fmt.Sprintf("searched names in %d of %d databases", searched, total)
	if len(notSearched) > 0 {
		view.Coverage += "; not searched: " + strings.Join(notSearched, ", ")
	}
	return view
}
