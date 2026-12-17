package core

import (
	"fmt"
	"sort"
	"strings"

	"troth/internal/api"
	"troth/internal/config"
	m "troth/internal/model"
)

// connectionViewLocked shows one connection. Anything the user should look
// at before trusting it (certificate, principal, server list, a database that
// is not approved and matching) sets NeedsReview.
func (c *Core) connectionViewLocked(profile *profileState) api.ConnectionView {
	view := api.ConnectionView{Profile: config.CloneProfile(profile.settings), Transport: profile.transport, Since: profile.since, Message: profile.message, NeedsPassword: profile.needsPassword,
		CertificateChange: profile.certificateChangeLocked()}
	if profile.server != nil && profile.transport == api.Connected {
		server := *profile.server
		view.Server = &server
	}
	var notes []string
	if profile.message != "" {
		notes = append(notes, profile.message)
	}
	if profile.certProblem != "" {
		notes = append(notes, profile.certProblem)
		view.NeedsReview = true
	}
	if profile.principalNote != "" {
		notes = append(notes, profile.principalNote)
		view.NeedsReview = true
	}
	if profile.listProblem != "" {
		notes = append(notes, profile.listProblem)
		view.NeedsReview = true
	}
	view.Message = strings.Join(notes, "; ")
	for _, database := range profile.databases {
		if database.comparison.identity != api.Matching && !neverApprovedSystemDatabase(database) {
			view.NeedsReview = true
		}
		view.Databases = append(view.Databases, c.databaseViewLocked(profile, database))
	}
	sort.Slice(view.Databases, func(i, j int) bool { return view.Databases[i].Name < view.Databases[j].Name })
	return view
}

// neverApprovedSystemDatabase reports one of SQL Server's own databases that
// the user has not approved. Most users never will, and asking for a review
// for as long as that lasts would teach them to ignore the request. The
// database is still listed as not approved and can still be approved.
func neverApprovedSystemDatabase(database *databaseState) bool {
	switch database.name {
	case "master", "model", "msdb", "tempdb":
		return database.approval == nil
	}
	return false
}

// databaseViewLocked shows one database, with the three decisions of section
// 6.2 and the state of its name list.
func (c *Core) databaseViewLocked(profile *profileState, database *databaseState) api.DatabaseView {
	view := api.DatabaseView{
		ID: database.id, Name: database.name, Environment: database.env(), Identity: database.comparison.identity, Availability: database.availability,
		EngineState: database.engineState, Coverage: database.coverage, Introspection: introspectionView(database),
		Show: may(api.ActShow, profile, database), Read: may(api.ActRead, profile, database), Search: may(api.ActSearch, profile, database),
	}
	if database.observed != nil && view.EngineState == "" {
		view.EngineState = database.observed.State
	}
	row, _ := classify(profile, database)
	switch row {
	case rowNotApproved:
		view.Names = api.Unit{State: api.UnitNotLoaded, Mark: api.Mark{Kind: api.MarkNone}}
		view.Counts = "not approved"
	default:
		reasons := namesReasons(profile, database)
		view.Names = unitView(database.names, reasons.stale, reasons.partial)
		view.Counts = countsWording(database.names)
	}
	return view
}

// namesViewLocked shows the tree of a database: each listed object, with its
// detail's state when one is held, then objects that are gone (section 4.2).
func (c *Core) namesViewLocked(profile *profileState, database *databaseState) api.NamesView {
	view := api.NamesView{Database: c.databaseViewLocked(profile, database)}
	decision, _ := classify(profile, database)
	if decision == rowNotApproved {
		return view // evidence only (section 3.3)
	}
	view.History = decision == rowIdentity
	unit := database.names
	if unit == nil || !unit.hasData {
		return view
	}
	view.Schemas = append([]m.Schema(nil), unit.names.Schemas...)
	view.NotRead = append([]m.UnreadKind(nil), unit.names.NotRead...)
	namesStale := append(append([]string(nil), unit.stale...), unit.verify...)
	namesStale = append(namesStale, staleForRow(profile, database)...)
	for _, object := range unit.names.Objects {
		row := api.ObjectRow{Object: object, State: api.UnitNotLoaded}
		if detailUnit, ok := database.details[object.Key]; ok {
			// The row's name comes from the name list and its state from the
			// detail: the mark carries both (review 32).
			reasons := objectReasons(profile, database, object.Key, detailUnit)
			detailView := unitView(detailUnit, reasons.stale, reasons.partial)
			row.State, row.Mark = detailView.State, detailView.Mark
		} else if len(namesStale) > 0 {
			row.Mark = api.Mark{Kind: api.MarkStale, Reasons: dedupe(namesStale)}
		}
		view.Objects = append(view.Objects, row)
	}
	for _, goneEntry := range unit.gone {
		why := noLongerListedReason
		if goneEntry.state == api.UnitDropped {
			why = droppedReason
		}
		view.Objects = append(view.Objects, api.ObjectRow{Object: goneEntry.object, State: goneEntry.state, Mark: api.Mark{Kind: api.MarkStale, Reasons: []string{why}}})
	}
	return view
}

// countsWording follows section 4.2: totals only with full coverage.
func countsWording(unit *unitState) string {
	if unit == nil || !unit.hasData || unit.names == nil {
		return "names not loaded"
	}
	counts := map[m.Class]int{}
	for _, object := range unit.names.Objects {
		counts[object.Key.Class]++
	}
	parts := []string{plural(counts[m.ClassTable], "table", "tables")}
	if counts[m.ClassView] > 0 {
		parts = append(parts, plural(counts[m.ClassView], "view", "views"))
	}
	if routines := counts[m.ClassProcedure] + counts[m.ClassFunction]; routines > 0 {
		parts = append(parts, plural(routines, "routine", "routines"))
	}
	if counts[m.ClassSynonym] > 0 {
		parts = append(parts, plural(counts[m.ClassSynonym], "synonym", "synonyms"))
	}
	if counts[m.ClassSequence] > 0 {
		parts = append(parts, plural(counts[m.ClassSequence], "sequence", "sequences"))
	}
	text := strings.Join(parts, ", ")
	if unit.coverage != m.CoverageFull {
		text += " visible to this login"
	}
	return text
}

func plural(count int, one, many string) string {
	if count == 1 {
		return fmt.Sprintf("1 %s", one)
	}
	return fmt.Sprintf("%d %s", count, many)
}

func dedupe(reasons []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, reason := range reasons {
		if !seen[reason] {
			seen[reason] = true
			out = append(out, reason)
		}
	}
	return out
}
