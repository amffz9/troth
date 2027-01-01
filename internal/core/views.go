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
// at (a server list that could not be used, a different database) sets
// NeedsReview.
func (c *Core) connectionViewLocked(profile *profileState) api.ConnectionView {
	view := api.ConnectionView{Profile: config.CloneProfile(profile.settings), Transport: profile.transport, Since: profile.since, Message: profile.message, NeedsPassword: profile.needsPassword,
		CertificateChange: profile.certificateChangeLocked(), StoredPassword: profile.storedPassword}
	view.Engine, _ = m.EngineOf(profile.settings.Engine)
	if profile.server != nil && profile.transport == api.Connected {
		server := *profile.server
		view.Server = &server
	}
	var notes []string
	if profile.message != "" {
		notes = append(notes, profile.message)
	}
	if profile.listProblem != "" {
		notes = append(notes, profile.listProblem)
		view.NeedsReview = true
	}
	view.Message = strings.Join(notes, "; ")
	for _, database := range profile.databases {
		if leftOut(profile, database) {
			continue
		}
		if database.comparison.identity == api.Changed {
			view.NeedsReview = true
		}
		view.Databases = append(view.Databases, c.databaseViewLocked(profile, database))
	}
	sort.Slice(view.Databases, func(i, j int) bool { return view.Databases[i].Name < view.Databases[j].Name })
	return view
}

// leftOut reports an entry that is not worth a row: one of SQL Server's own
// databases, or one that is gone and of which nothing is held.
func leftOut(profile *profileState, database *databaseState) bool {
	if profile.names(database.name) {
		return false
	}
	goneForGood := database.comparison.identity == api.NotListed && len(database.allUnits()) == 0
	return goneForGood || (database.known == nil && leftOutSystemDatabase(profile, database.name))
}

// databaseViewLocked shows one database, with the three decisions of section
// 6.2 and the state of its name list.
func (c *Core) databaseViewLocked(profile *profileState, database *databaseState) api.DatabaseView {
	view := api.DatabaseView{
		ID: database.id, Name: database.name, Generation: database.generation, ReadOnly: profile.readOnly(database), Tag: profile.tagOf(database), Opening: database.opening > 0, Identity: database.comparison.identity, Availability: database.availability,
		EngineState: database.engineState, Coverage: database.coverage,
		Show: may(api.ActShow, profile, database), Read: may(api.ActRead, profile, database), Search: may(api.ActSearch, profile, database),
	}
	if database.known != nil {
		view.OwnAccess, view.OwnTag = database.known.Access, database.known.Tag
	}
	if database.comparison.identity == api.Changed {
		view.Difference = profile.differenceLocked(database)
	}
	if database.detailsLoad != nil {
		view.DetailsLoad = database.detailsLoad.progress()
	}
	if database.observed != nil && view.EngineState == "" {
		view.EngineState = database.observed.State
	}
	row, _ := classify(profile, database)
	switch row {
	case rowUnknown:
		view.Names = api.Unit{State: api.UnitNotLoaded, Mark: api.Mark{Kind: api.MarkNone}}
		view.Counts = "not known yet"
	default:
		reasons := namesReasons(profile, database)
		view.Names = unitView(database.names, reasons.stale, reasons.partial)
		view.Counts = countsWording(database.names)
	}
	return view
}

// namesViewLocked shows the tree of a database: each object of the latest name
// list, with its detail's state when one is held. An object that is gone is
// shown only where it is open (section 4.2).
func (c *Core) namesViewLocked(profile *profileState, database *databaseState) api.NamesView {
	view := api.NamesView{Database: c.databaseViewLocked(profile, database)}
	decision, _ := classify(profile, database)
	if decision == rowUnknown {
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
