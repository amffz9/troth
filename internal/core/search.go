package core

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"troth/internal/api"
	m "troth/internal/model"
)

// Search looks through held names and columns only; it does no I/O, so it never
// touches a live database. The coverage line always says what was and was not
// searched. Matching names come first, then matching columns, and in each the
// best match first.
func (c *Core) Search(ctx context.Context, query string, limit int) api.SearchView {
	lists, coverage := c.searchLists()
	// From here on without the lock: a search through 100,000 columns must not
	// hold up a read or the window. A published list never changes; a new read
	// replaces it.
	needle := strings.ToLower(strings.TrimSpace(query))
	var names, columns hitList
	for _, list := range lists {
		for _, object := range list.names.Objects {
			hit := list.hit
			hit.Object = object
			names.add(hit, object.Match(needle), limit)
			if needle == "" {
				continue // everything matches; the columns would only be noise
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

// hitList collects hits by how well they match, so that the limit never cuts
// off a better one for a worse one.
type hitList struct {
	total int
	hits  [m.Matches][]api.SearchHit
}

func (list *hitList) add(hit api.SearchHit, match m.Match, limit int) {
	if match == m.NoMatch {
		return
	}
	list.total++
	if limit <= 0 || len(list.hits[match]) < limit {
		list.hits[match] = append(list.hits[match], hit)
	}
}

func (list *hitList) inOrder() []api.SearchHit { return slices.Concat(list.hits[:]...) }

// searchList is the list of one database to search in, with the parts every
// hit in it shares.
type searchList struct {
	names *m.NamesAndEdges
	hit   api.SearchHit
}

// searchLists picks the lists that may be searched, and says which were not.
func (c *Core) searchLists() (lists []searchList, coverageLine string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entries := c.searchOrderLocked()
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
		lists = append(lists, searchList{names: unit.names, hit: api.SearchHit{
			Profile: entry.profile.settings.ID, Connection: entry.profile.settings.Label,
			Database: entry.database.name, ReadOnly: entry.profile.readOnly(entry.database), Tag: entry.profile.tagOf(entry.database), Mark: markFor(unit, reasons.stale, reasons.partial),
		}})
	}
	return lists, coverage.line(len(entries))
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
	case rowUnknown:
		return "not known yet"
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
		line += "; only names visible to this login in: " + firstOf(coverage.restricted)
	}
	if len(coverage.staleIn) > 0 {
		line += "; held names are stale in: " + firstOf(coverage.staleIn)
	}
	if len(coverage.partialIn) > 0 {
		line += "; names known to be incomplete in: " + firstOf(coverage.partialIn)
	}
	if len(coverage.notSearched) > 0 {
		line += "; not searched: " + firstOf(coverage.notSearched)
	}
	return line
}

// firstOf lists a few databases and counts the others: a server can have hundreds.
func firstOf(labels []string) string {
	const most = 6
	if len(labels) <= most {
		return strings.Join(labels, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(labels[:most], ", "), len(labels)-most)
}

// identityShort names an identity problem in a few words.
func identityShort(database *databaseState) string {
	switch database.comparison.identity {
	case api.Changed:
		return "a different database"
	case api.NotListed:
		return "not listed by the server"
	}
	return string(database.comparison.identity)
}
