package core

import (
	"fmt"

	"troth/internal/api"
	m "troth/internal/model"
)

// This file is the one place that says why an assembled view is not simply
// "read" (section 6.3, reviews 5, 6, 31, 32). Names, object, source and search
// views all take their reasons from here:
//
//   - stale reasons: the decision row, and the stale, failed or inconsistent
//     state of every unit the view is built from;
//   - partial reasons: what is known to be missing from the content.

// viewReasons are the reasons a view's mark carries besides its own unit's.
type viewReasons struct {
	stale   []string
	partial []string
}

func (reasons *viewReasons) add(other viewReasons) {
	reasons.stale = append(reasons.stale, other.stale...)
	reasons.partial = append(reasons.partial, other.partial...)
}

// namesReasons are the reasons for the names unit itself: the decision row
// and what the name list is known to miss. The unit's own stale reasons are
// added by markFor.
func namesReasons(profile *profileState, database *databaseState) viewReasons {
	return viewReasons{stale: staleForRow(profile, database), partial: namesPartial(database.names)}
}

// namesPrefix marks a reason that concerns the names unit, not the object's own.
const namesPrefix = "Names and foreign keys: "

// withoutSharedCauses leaves out the names unit's reasons that the object's
// own unit already gives: one lost connection is one reason, not two.
func withoutSharedCauses(fromNames, own []string) []string {
	given := map[string]bool{}
	for _, reason := range own {
		given[namesPrefix+reason] = true
	}
	var rest []string
	for _, reason := range fromNames {
		if !given[reason] {
			rest = append(rest, reason)
		}
	}
	return rest
}

// edgeReasons says why foreign keys and names taken from the names unit are
// not simply current, for views built partly from another unit: an object's
// detail with its foreign keys, a tree row, a generated statement.
func edgeReasons(names *unitState) viewReasons {
	if names == nil || !names.hasData || names.names == nil {
		return viewReasons{partial: []string{"Foreign keys are not shown: the name list has not been read."}}
	}
	var reasons viewReasons
	for _, why := range names.stale {
		reasons.stale = append(reasons.stale, namesPrefix+why)
	}
	for _, why := range names.verify {
		reasons.stale = append(reasons.stale, namesPrefix+why)
	}
	return reasons
}

// objectReasons are the reasons for a view of one object built from its
// detail (or source) unit and the names unit: the decision row, the names
// unit's state, and what is known to be missing from both.
func objectReasons(profile *profileState, database *databaseState, key m.ObjectKey, held *unitState) viewReasons {
	reasons := viewReasons{stale: staleForRow(profile, database)}
	fromNames := edgeReasons(database.names)
	if held != nil {
		fromNames.stale = withoutSharedCauses(fromNames.stale, held.stale)
	}
	reasons.add(fromNames)
	var names *m.NamesAndEdges
	if database.names != nil && database.names.hasData {
		names = database.names.names
	}
	reasons.partial = append(reasons.partial, detailPartial(held, names, key)...)
	return reasons
}

func countReason(out *[]string, count int, what string) {
	if count > 0 {
		*out = append(*out, fmt.Sprintf("%d %s.", count, what))
	}
}

// namesPartial lists what is known to be missing from a name list.
func namesPartial(unit *unitState) []string {
	if unit == nil || !unit.hasData || unit.names == nil {
		return nil
	}
	var out []string
	noLongerListed := 0
	for _, goneEntry := range unit.gone {
		if goneEntry.state != api.UnitDropped {
			noLongerListed++
		}
	}
	countReason(&out, noLongerListed, "object(s) no longer listed since an earlier read; they may be hidden from this login or removed")
	notAccessible, unresolved, unreadableColumns := edgeGaps(unit.names.Edges, nil)
	countReason(&out, notAccessible, "foreign key target(s) not accessible: a table this login cannot see")
	countReason(&out, unresolved, "foreign key target(s) cannot be resolved")
	countReason(&out, unreadableColumns, "foreign key(s) with a column that could not be read")
	for _, kind := range unit.names.NotRead {
		switch {
		case kind.Count < 0:
			out = append(out, fmt.Sprintf("%s not read (number unknown). %s", kind.Kind, kind.Note))
		case kind.Count > 0:
			out = append(out, fmt.Sprintf("%d %s not read. %s", kind.Count, kind.Kind, kind.Note))
		}
	}
	return out
}

// edgeGaps counts unresolved ends and unreadable columns, over every edge or,
// with from set, over the edges of one referencing object.
func edgeGaps(edges []m.Edge, from *m.ObjectKey) (notAccessible, unresolved, unreadableColumns int) {
	for _, edge := range edges {
		if from != nil && (edge.From.State != m.EndResolved || edge.From.Key != *from) {
			continue
		}
		switch edge.To.State {
		case m.EndNotAccessible:
			notAccessible++
		case m.EndUnknown:
			unresolved++
		}
		if hasUnreadableColumn(edge) {
			unreadableColumns++
		}
	}
	return notAccessible, unresolved, unreadableColumns
}

func hasUnreadableColumn(edge m.Edge) bool {
	for _, column := range append(append([]string(nil), edge.From.Columns...), edge.To.Columns...) {
		if column == "" {
			return true
		}
	}
	return false
}

// detailPartial lists what is known to be missing from a detail and from the
// foreign keys shown with it.
func detailPartial(unit *unitState, names *m.NamesAndEdges, key m.ObjectKey) []string {
	var out []string
	if unit != nil && unit.hasData && unit.detail != nil {
		hiddenDefaults, hiddenComputed, hiddenChecks, hiddenFilters, inaccessibleParts := 0, 0, 0, 0, 0
		for _, column := range unit.detail.Columns {
			if column.Default.State == m.DefHidden {
				hiddenDefaults++
			}
			if column.Computed.State == m.DefHidden {
				hiddenComputed++
			}
		}
		for _, check := range unit.detail.Checks {
			if check.Definition.State == m.DefHidden {
				hiddenChecks++
			}
		}
		for _, index := range unit.detail.Indexes {
			if index.Filter.State == m.DefHidden {
				hiddenFilters++
			}
			for _, part := range index.Parts {
				if part.Kind == m.PartNotAccessible {
					inaccessibleParts++
				}
			}
		}
		countReason(&out, hiddenDefaults, "default(s) hidden")
		countReason(&out, hiddenComputed, "computed column definition(s) hidden")
		countReason(&out, hiddenChecks, "check definition(s) hidden")
		countReason(&out, hiddenFilters, "index filter(s) hidden")
		countReason(&out, inaccessibleParts, "index part(s) not accessible")
	}
	if names != nil {
		notAccessible, unresolved, unreadableColumns := edgeGaps(names.Edges, &key)
		countReason(&out, notAccessible, "foreign key target(s) not accessible: a table this login cannot see")
		countReason(&out, unresolved, "foreign key target(s) cannot be resolved")
		countReason(&out, unreadableColumns, "foreign key(s) with a column that could not be read")
	}
	return out
}
