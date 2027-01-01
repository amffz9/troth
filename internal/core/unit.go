package core

import (
	"context"
	"fmt"
	"sort"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// unit is one replaceable piece of held structure (section 4.4).
type unitState struct {
	ref          unitRef
	seq          uint64 // last issued
	lastFinished uint64 // highest seq that finished (success or failure)
	epoch        uint64 // wanted-epoch; bumped when closed or dropped
	flights      []*flight
	attempt      int

	state        api.UnitState // not-loaded, read, stale, failed, dropped, no-longer-listed
	hasData      bool
	generation   uint64   // advanced by every publish; Verify findings name the generation they checked
	stale        []string // reasons; cleared only by a new accepted read
	errorText    string
	notOpen      bool // the last read failed because the database did not open
	inconsistent bool
	verify       []string // Verify findings; cleared by a new accepted read

	readStart, readEnd time.Time // the accepted attempt's interval
	evidence           m.ReadEvidence
	coverage           m.Coverage

	names    *m.NamesAndEdges
	index    map[m.ObjectKey]int      // position in names.Objects
	edgeGaps map[m.ObjectKey]edgeGaps // by referencing object, where there are any
	detail   *m.ObjectDetail
	source   *m.SourceText

	lastUsed time.Time
}

// flight is one read in progress, shared by equivalent requests.
type flight struct {
	ticket    ticket
	unit      *unitState
	waiters   int
	cancel    context.CancelFunc
	cancelled bool
	done      chan struct{}
	verdict   verdict
	reason    string
}

func (c *Core) newUnitLocked(ref unitRef) *unitState {
	return &unitState{ref: ref, state: api.UnitNotLoaded, epoch: c.nextEpochLocked(), coverage: m.CoverageUnproven}
}

// addStale records why held content is no longer current, once per reason.
// Only a new accepted read clears it.
func (unit *unitState) addStale(reason string) {
	for _, existing := range unit.stale {
		if existing == reason {
			return
		}
	}
	unit.stale = append(unit.stale, reason)
	if unit.hasData && unit.state == api.UnitRead {
		unit.state = api.UnitStale
	}
}

// staleDBLocked marks every held unit of a database stale. Only a new read clears it.
func (c *Core) staleDBLocked(profile *profileState, database *databaseState, reason string) {
	for _, unit := range database.allUnits() {
		if unit.hasData {
			unit.addStale(reason)
		}
	}
	c.emitLocked(profile.settings.ID, database.id, nil)
}

func (c *Core) staleProfileLocked(profile *profileState, reason string) {
	for _, database := range profile.databases {
		c.staleDBLocked(profile, database, reason)
	}
}

func (database *databaseState) allUnits() []*unitState {
	var out []*unitState
	if database.names != nil {
		out = append(out, database.names)
	}
	for _, unit := range database.details {
		out = append(out, unit)
	}
	for _, unit := range database.sources {
		out = append(out, unit)
	}
	return out
}

// dropUnitsLocked forgets everything held for a database, cancelling reads.
func (c *Core) dropUnitsLocked(database *databaseState) {
	for _, unit := range database.allUnits() {
		c.cancelUnitLocked(unit)
	}
	database.names = nil
	database.details = map[m.ObjectKey]*unitState{}
	database.sources = map[m.ObjectKey]*unitState{}
	database.keepsDetails = false
	database.namesRevision++
	database.generation++
}

// cancelUnitLocked makes every in-flight read of the unit stale for the gate.
func (c *Core) cancelUnitLocked(unit *unitState) {
	unit.epoch = c.nextEpochLocked()
	for _, inFlight := range unit.flights {
		inFlight.cancelled = true
		inFlight.cancel()
	}
}

// boundedUnitsLocked counts the detail and source units that the memory limit
// is about: all but those of a database whose details are kept.
func (c *Core) boundedUnitsLocked() int {
	held := 0
	for _, profile := range c.profiles {
		for _, database := range profile.databases {
			if database.keepsDetails {
				continue
			}
			held += len(database.details) + len(database.sources)
		}
	}
	return held
}

// loading reports whether the window should show the unit as being read.
func (unit *unitState) loading() bool { return len(unit.flights) > 0 }

// evictLocked drops the least recently used detail and source units beyond
// the limit (section 4.4, review 35). Displayed objects and units with reads
// in flight are never dropped. Nor is anything of a database whose details the
// user had read all together (LoadDetails): it would undo what they asked for,
// and it is bounded by the number of objects there. Names units are
// deliberately not bounded: there is one per database, the tree displays it,
// and search, every object view and every source view need it, so dropping it
// would empty the tree; its size follows the number of objects in the database.
func (c *Core) evictLocked() {
	held := c.boundedUnitsLocked()
	if held <= c.limits.MaxHeldUnits {
		return
	}
	type candidate struct {
		units map[m.ObjectKey]*unitState // the map that holds the unit
		unit  *unitState
	}
	var candidates []candidate
	for _, profile := range c.profiles {
		for _, database := range profile.databases {
			if database.keepsDetails {
				continue
			}
			for _, units := range []map[m.ObjectKey]*unitState{database.details, database.sources} {
				for key, unit := range units {
					evictable := !database.displayed[key] && len(unit.flights) == 0
					if evictable {
						candidates = append(candidates, candidate{units, unit})
					}
				}
			}
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].unit.lastUsed.Before(candidates[j].unit.lastUsed) })
	for _, option := range candidates {
		if held <= c.limits.MaxHeldUnits {
			return
		}
		c.cancelUnitLocked(option.unit)
		delete(option.units, option.unit.ref.key)
		held--
	}
}

// Why an open object is no longer in the name list (section 4.2). Only full
// coverage in both reads shows that it was dropped.
const (
	droppedReason        = "Dropped: absent from a read with full visibility, as was the read before it."
	noLongerListedReason = "No longer listed: not in the latest name list, which shows only what this login can see."
)

// withholdLocked removes a unit's content and leaves only its state and the
// reason. Used when the object is no longer listed, or a read says it is not
// found or not visible: held content must then not be shown (section 4.2,
// review 3).
func withholdLocked(unit *unitState, state api.UnitState, reason string) {
	unit.hasData = false
	unit.detail = nil
	unit.source = nil
	unit.stale = nil
	unit.verify = nil
	unit.inconsistent = false
	unit.state = state
	unit.errorText = reason
}

// markFor computes the status mark of section 6.3. extraStale carries reasons
// that come from the decision row (not connected, not ready, blocked, identity);
// partial carries what is known to be missing from the content.
func markFor(unit *unitState, extraStale, partial []string) api.Mark {
	if unit == nil {
		if len(extraStale) > 0 {
			return api.Mark{Kind: api.MarkStale, Reasons: extraStale}
		}
		return api.Mark{Kind: api.MarkNone}
	}
	var at *time.Time
	if unit.hasData {
		when := unit.readStart
		at = &when
	}
	if len(unit.verify) > 0 {
		return api.Mark{Kind: api.MarkInconsistent, At: at, Reasons: append([]string(nil), unit.verify...)}
	}
	if unit.inconsistent && !unit.hasData {
		return api.Mark{Kind: api.MarkInconsistent, Reasons: []string{"Reads disagreed: " + unit.errorText}}
	}
	var stale []string
	seen := map[string]bool{}
	for _, reason := range append(append([]string(nil), unit.stale...), extraStale...) {
		if !seen[reason] {
			seen[reason] = true
			stale = append(stale, reason)
		}
	}
	switch unit.state {
	case api.UnitDropped, api.UnitNoLongerListed:
		if unit.errorText != "" {
			stale = append(stale, unit.errorText)
		}
	}
	if unit.hasData && len(stale) > 0 {
		return api.Mark{Kind: api.MarkStale, At: at, Reasons: stale}
	}
	if !unit.hasData {
		switch {
		case unit.state == api.UnitFailed:
			return api.Mark{Kind: api.MarkPartial, Reasons: []string{"The read failed: " + unit.errorText}}
		case unit.loading():
			return api.Mark{Kind: api.MarkPartial, Reasons: []string{"Loading."}}
		case len(stale) > 0:
			return api.Mark{Kind: api.MarkStale, Reasons: stale}
		}
		return api.Mark{Kind: api.MarkNone}
	}
	if len(partial) > 0 {
		return api.Mark{Kind: api.MarkPartial, At: at, Reasons: partial}
	}
	// Nothing is said about a read that is in order. What it does not prove is in
	// the details.
	return api.Mark{Kind: api.MarkRead, At: at}
}

func unitView(unit *unitState, extraStale, partial []string) api.Unit {
	if unit == nil {
		return api.Unit{State: api.UnitNotLoaded, Mark: markFor(nil, extraStale, nil)}
	}
	state := unit.state
	if unit.loading() {
		state = api.UnitLoading
	} else if state == api.UnitRead && (len(unit.stale) > 0 || len(extraStale) > 0) {
		state = api.UnitStale
	}
	view := api.Unit{State: state, Mark: markFor(unit, extraStale, partial), Error: unit.errorText}
	if unit.loading() && unit.attempt > 1 {
		view.Attempt = unit.attempt
		if view.Error == "" {
			view.Error = fmt.Sprintf("catalog changing, retrying (attempt %d)", unit.attempt)
		}
	}
	return view
}

func timeText(when time.Time) string { return when.Format("15:04:05") }
