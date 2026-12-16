// Name search with its coverage line (design §7: the line says what was
// searched and what was not, even with no results).

package fakecore

import (
	"context"
	"fmt"
	"strings"

	"troth/internal/api"
)

func (f *Fake) Search(ctx context.Context, query string, limit int) api.SearchView {
	f.mu.Lock()
	defer f.mu.Unlock()
	needle := strings.ToLower(strings.TrimSpace(query))
	var view api.SearchView
	if limit <= 0 {
		limit = 100
	}
	total, searched, stale := 0, 0, 0
	var notSearched []string
	for _, conn := range f.conns {
		for _, db := range conn.dbs {
			total++
			_, _, search := decide(conn, db)
			if !search.Allow {
				notSearched = append(notSearched, fmt.Sprintf("%s on %s (%s)", db.name, conn.profile.Label, wordFor(db)))
				continue
			}
			if !db.loaded {
				notSearched = append(notSearched, fmt.Sprintf("%s on %s (names not loaded)", db.name, conn.profile.Label))
				continue
			}
			searched++
			database := f.dbView(conn, db)
			isStale := database.Names.State == api.UnitStale
			if isStale {
				stale++
			}
			for _, object := range db.objects {
				if object.state == api.UnitDropped || object.state == api.UnitNoLongerListed {
					continue
				}
				full := strings.ToLower(object.obj.Schema + "." + object.obj.Name)
				if needle != "" && !strings.Contains(full, needle) {
					continue
				}
				view.Total++
				if len(view.Hits) >= limit {
					continue
				}
				mark := object.mark
				if isStale {
					mark = api.Mark{Kind: api.MarkStale, At: object.mark.At, Reasons: []string{search.Reason}}
				}
				view.Hits = append(view.Hits, api.SearchHit{Profile: conn.profile.ID, Connection: conn.profile.Label,
					Database: db.name, Environment: db.env, Object: object.obj, Mark: mark})
			}
		}
	}
	cov := fmt.Sprintf("Searched names in %d of %d databases", searched, total)
	if stale > 0 {
		cov += fmt.Sprintf(" (%d from held, stale names)", stale)
	}
	if len(notSearched) > 0 {
		shown := notSearched
		more := ""
		if len(shown) > 6 {
			more = fmt.Sprintf(", and %d more", len(shown)-6)
			shown = shown[:6]
		}
		cov += "; not searched: " + strings.Join(shown, ", ") + more
	}
	cov += "."
	if view.Total > len(view.Hits) {
		cov += fmt.Sprintf(" Showing %d of %d matches.", len(view.Hits), view.Total)
	}
	view.Coverage = cov
	return view
}

// wordFor names why a database is left out of search, for the coverage line.
func wordFor(db *fakeDatabase) string {
	switch db.identity {
	case api.NotApproved:
		return "not approved"
	case api.Changed:
		return "identity changed"
	case api.CannotVerify:
		return "cannot verify"
	case api.NotListed:
		return "not listed"
	}
	return string(db.availability)
}
