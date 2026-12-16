package core

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"troth/internal/api"
	m "troth/internal/model"
)

// Search looks through held names only; it does no I/O, so it never touches a
// live database. The coverage line always says what was and was not searched.
func (c *Core) Search(ctx context.Context, query string, limit int) api.SearchView {
	c.mu.Lock()
	defer c.mu.Unlock()
	needle := strings.ToLower(strings.TrimSpace(query))
	entries := c.searchOrderLocked()
	var view api.SearchView
	var coverage searchCoverage
	for _, entry := range entries {
		label := entry.database.name
		if len(c.profiles) > 1 {
			label = entry.profile.settings.Label + "/" + entry.database.name
		}
		if why := notSearchable(entry.profile, entry.database); why != "" {
			coverage.notSearched = append(coverage.notSearched, fmt.Sprintf("%s (%s)", label, why))
			continue
		}
		unit := entry.database.names
		reasons := namesReasons(entry.profile, entry.database)
		coverage.add(label, unit, reasons)
		mark := markFor(unit, reasons.stale, reasons.partial)
		for _, object := range unit.names.Objects {
			if !matchesNeedle(object, needle) {
				continue
			}
			view.Total++
			if limit > 0 && len(view.Hits) >= limit {
				continue
			}
			view.Hits = append(view.Hits, api.SearchHit{Profile: entry.profile.settings.ID, Connection: entry.profile.settings.Label,
				Database: entry.database.name, Environment: entry.database.env(), Object: object, Mark: mark})
		}
	}
	view.Coverage = coverage.line(len(entries))
	return view
}

// searchEntry is one database to search, with its profile.
type searchEntry struct {
	profile  *profileState
	database *databaseState
}

// searchOrderLocked lists every database by connection label, then name.
func (c *Core) searchOrderLocked() []searchEntry {
	var entries []searchEntry
	for _, profile := range c.profiles {
		for _, database := range profile.databases {
			entries = append(entries, searchEntry{profile, database})
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].profile.settings.Label != entries[j].profile.settings.Label {
			return entries[i].profile.settings.Label < entries[j].profile.settings.Label
		}
		return entries[i].database.name < entries[j].database.name
	})
	return entries
}

// notSearchable says why a database's names are not searched, or "". Names
// held for a database whose identity is in question are never shown (R1).
func notSearchable(profile *profileState, database *databaseState) string {
	row, _ := classify(profile, database)
	switch row {
	case rowIdentity:
		return identityShort(database)
	case rowNotApproved:
		return "not approved"
	}
	if database.names != nil && database.names.hasData {
		return ""
	}
	switch row {
	case rowNotConnected:
		return "not connected"
	case rowNotReady:
		return "not ready"
	case rowBlocked:
		return "catalog blocked"
	}
	return "names not loaded"
}

func matchesNeedle(object m.Object, needle string) bool {
	if needle == "" {
		return true
	}
	return strings.Contains(strings.ToLower(object.Name), needle) || strings.Contains(strings.ToLower(object.Schema+"."+object.Name), needle)
}

// searchCoverage collects what the coverage line says about the databases.
type searchCoverage struct {
	searched                                    int
	notSearched, restricted, staleIn, partialIn []string
}

func (coverage *searchCoverage) add(label string, unit *unitState, reasons viewReasons) {
	coverage.searched++
	if len(reasons.stale) > 0 || len(unit.stale) > 0 || len(unit.verify) > 0 {
		coverage.staleIn = append(coverage.staleIn, label)
	}
	if len(reasons.partial) > 0 {
		coverage.partialIn = append(coverage.partialIn, label)
	}
	if unit.coverage != m.CoverageFull {
		coverage.restricted = append(coverage.restricted, label)
	}
}

func (coverage *searchCoverage) line(databases int) string {
	line := fmt.Sprintf("searched names in %d of %d databases", coverage.searched, databases)
	if len(coverage.restricted) > 0 {
		line += "; only names visible to this login in: " + strings.Join(coverage.restricted, ", ")
	}
	if len(coverage.staleIn) > 0 {
		line += "; held names are stale in: " + strings.Join(coverage.staleIn, ", ")
	}
	if len(coverage.partialIn) > 0 {
		line += "; names known to be incomplete in: " + strings.Join(coverage.partialIn, ", ")
	}
	if len(coverage.notSearched) > 0 {
		line += "; not searched: " + strings.Join(coverage.notSearched, ", ")
	}
	return line
}

// identityShort names an identity problem in a few words.
func identityShort(database *databaseState) string {
	switch database.comparison.identity {
	case api.Changed:
		return "identity changed"
	case api.CannotVerify:
		return "identity cannot be verified"
	case api.NotListed:
		return "not listed by the server"
	}
	return string(database.comparison.identity)
}
