package core

import (
	"context"
	"fmt"
	"slices"
	"sort"

	"troth/internal/api"
	"troth/internal/dialect/pgsql"
	"troth/internal/dialect/tsql"
	m "troth/internal/model"
)

// generatedSource builds DDL from the held detail, reading it first if needed.
func (c *Core) generatedSource(ctx context.Context, profileID m.ProfileID, key m.ObjectKey) (api.SourceView, error) {
	c.mu.Lock()
	profile, database, err := c.dbLocked(profileID, key.DB)
	if err != nil {
		c.mu.Unlock()
		return api.SourceView{}, err
	}
	unit := database.details[key]
	have := unit != nil && unit.hasData
	c.mu.Unlock()
	if !have {
		if _, err := c.readDetail(ctx, profileID, key, false, byUser); err != nil {
			return api.SourceView{}, err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if profile.databases[key.DB] != database {
		return api.SourceView{}, fmt.Errorf("the database entry was removed")
	}
	return c.generatedViewLocked(profile, database, key), nil
}

// generatedViewLocked shows DDL generated from the held detail. No I/O.
func (c *Core) generatedViewLocked(profile *profileState, database *databaseState, key m.ObjectKey) api.SourceView {
	row, why := classify(profile, database)
	if row == rowUnknown {
		return api.SourceView{Unit: api.Unit{State: api.UnitNotLoaded, Error: why}, Generated: true}
	}
	unit := database.details[key]
	reasons := objectReasons(profile, database, key, unit)
	view := api.SourceView{Generated: true}
	if unit != nil && unit.hasData && unit.detail != nil {
		switch key.Class {
		case m.ClassTable:
			view.Definition, view.Incomplete = generateTable(profile.settings.Engine, database, *unit)
		case m.ClassSynonym:
			view.Definition, view.Incomplete = generateSynonym(*unit.detail)
		case m.ClassSequence:
			view.Definition, view.Incomplete = generateSequence(*unit.detail)
		}
		if beyondStandingLimits(view.Incomplete) {
			reasons.partial = append(reasons.partial, "Generated DDL is incomplete.")
		}
	}
	view.Unit = unitView(unit, reasons.stale, reasons.partial)
	return view
}

// beyondStandingLimits reports whether the list says more than the subset
// statement every generated table carries.
func beyondStandingLimits(incomplete []string) bool {
	for _, reason := range incomplete {
		if reason != tsql.Subset && reason != pgsql.TableSubset {
			return true
		}
	}
	return false
}

// generateTable combines the held detail with the foreign keys from the name
// list. The two units are read at different times; a foreign key is included
// only when both reads agree about it, and every disagreement and every stale
// part is listed (review 6). Coverage is the weaker of the two reads (review 7).
func generateTable(engine string, database *databaseState, detailUnit unitState) (m.Definition, []string) {
	detail := *detailUnit.detail
	var notes []string
	var foreignKeys []m.Edge
	coverage := detailUnit.coverage
	names := database.names
	namesHeld := names != nil && names.hasData && names.names != nil
	if !namesHeld {
		notes = append(notes, "Foreign keys are not included: the name list has not been read.")
		coverage = m.CoverageUnproven
	} else {
		if names.coverage != m.CoverageFull {
			coverage = m.CoverageUnproven
		}
		for _, why := range append(append([]string(nil), names.stale...), names.verify...) {
			notes = append(notes, "The foreign keys come from a name list that is not current: "+why)
		}
		columns := map[string]bool{}
		for _, column := range detail.Columns {
			columns[column.Name] = true
		}
		inNames := map[m.ForeignKeyID]bool{}
		for _, edge := range names.names.Edges {
			if edge.From.State != m.EndResolved || edge.From.Key != detail.Object.Key {
				continue
			}
			inNames[m.ForeignKeyID{ID: edge.Key.ID, Name: edge.Name}] = true
			if disagreement := readsDisagree(edge, detail, columns); disagreement != "" {
				notes = append(notes, fmt.Sprintf("Foreign key %s is not included: %s (names read at %s, detail read at %s).",
					tsql.QuoteIdent(edge.Name), disagreement, timeText(names.readStart), timeText(detailUnit.readStart)))
				continue
			}
			foreignKeys = append(foreignKeys, cloneEdge(edge))
		}
		for _, key := range detail.ForeignKeys {
			if !inNames[key] {
				notes = append(notes, fmt.Sprintf("Foreign key %s is not included: the name list does not have it (names read at %s, detail read at %s).",
					tsql.QuoteIdent(key.Name), timeText(names.readStart), timeText(detailUnit.readStart)))
			}
		}
	}
	sort.Slice(foreignKeys, func(i, j int) bool { return foreignKeys[i].Name < foreignKeys[j].Name })
	if engine == m.EnginePostgres {
		text, incomplete := pgsql.CreateTable(pgsql.TableInput{Detail: detail, ForeignKeys: foreignKeys, Coverage: coverage})
		return m.Definition{State: m.DefPresent, Text: text}, append(incomplete, notes...)
	}
	result := tsql.CreateTable(tsql.Input{Detail: detail, ForeignKeys: foreignKeys, Coverage: coverage})
	return m.Definition{State: m.DefPresent, Text: result.SQL}, append(result.Incomplete, notes...)
}

// readsDisagree says how a foreign key from the name list disagrees with the
// table's detail, or "" when they agree.
func readsDisagree(edge m.Edge, detail m.ObjectDetail, columns map[string]bool) string {
	if edge.From.Schema != detail.Object.Schema || edge.From.Name != detail.Object.Name {
		return fmt.Sprintf("the name list calls its table %s.%s, the detail %s.%s", edge.From.Schema, edge.From.Name, detail.Object.Schema, detail.Object.Name)
	}
	if !slices.Contains(detail.ForeignKeys, m.ForeignKeyID{ID: edge.Key.ID, Name: edge.Name}) {
		return "the detail read does not have it"
	}
	for _, column := range edge.From.Columns {
		if column != "" && !columns[column] {
			return fmt.Sprintf("it uses column %s, which the detail read does not have", tsql.QuoteIdent(column))
		}
	}
	return ""
}

// generateSynonym writes CREATE SYNONYM from the detail. Every feature the
// read could not describe is listed as missing from the text.
func generateSynonym(detail m.ObjectDetail) (m.Definition, []string) {
	notShown := notIncluded(detail.NotShown)
	if detail.SynonymFor == "" {
		return m.Definition{State: m.DefHidden}, append([]string{"the synonym's target was not returned"}, notShown...)
	}
	text := fmt.Sprintf("CREATE SYNONYM %s FOR %s;\n", tsql.Qualified(detail.Object.Schema, detail.Object.Name), detail.SynonymFor)
	return m.Definition{State: m.DefPresent, Text: text}, notShown
}

// sequenceNotGenerated is why a sequence has no DDL: its settings arrive as
// properties in the engine's words, whose names the contract does not fix,
// so text built from them could be wrong without anyone noticing.
const sequenceNotGenerated = "DDL for a sequence is not generated in this version; its settings are listed as properties in the object's detail."

func generateSequence(detail m.ObjectDetail) (m.Definition, []string) {
	return m.Definition{State: m.DefAbsent}, append([]string{sequenceNotGenerated}, notIncluded(detail.NotShown)...)
}

func notIncluded(notShown []string) []string {
	var reasons []string
	for _, sentence := range notShown {
		reasons = append(reasons, "Not included: "+sentence)
	}
	return reasons
}
