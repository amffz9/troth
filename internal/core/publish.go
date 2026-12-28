package core

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// applyLocked carries out the gate's verdict on a finished read (section
// 5.3). It returns a connection to close after the lock is released, if the
// connection was lost.
func (c *Core) applyLocked(profile *profileState, database *databaseState, inFlight *flight, decision verdict, reason string, result outcome, read payload, start, end time.Time) m.Conn {
	unit := inFlight.unit
	if decision == vDiscard || profile == nil || database == nil {
		return nil
	}
	noteFinishedLocked(inFlight)
	switch decision {
	case vIdentity:
		c.identityFailedLocked(profile, database, unit, api.IdentityState(result.evidence.identity), reason)
	case vPrincipal:
		c.principalChangedLocked(profile, database, unit, reason)
	case vFail:
		return c.readFailedLocked(profile, database, unit, result.err, reason)
	case vExhausted:
		c.failUnitLocked(unit, reason, true)
	case vMoved:
		text := "Moved or renamed since the names were read: " + reason
		if !automaticReadAllowedLocked(profile, database) {
			text += movedNotReread
		}
		c.failUnitLocked(unit, text, false)
	case vPublish:
		c.publishLocked(profile, database, unit, read, start, end)
	}
	return nil
}

// noteFinishedLocked records that a read finished, so that an earlier request
// for the same unit no longer counts (gate rule 2).
func noteFinishedLocked(inFlight *flight) {
	inFlight.unit.lastFinished = max(inFlight.unit.lastFinished, inFlight.ticket.seq)
}

// identityFailedLocked records that a read's evidence showed a different or
// unverifiable database. Reads in flight are invalidated and everything held
// is stale until the evidence is reviewed (rule R1).
func (c *Core) identityFailedLocked(profile *profileState, database *databaseState, unit *unitState, identity api.IdentityState, reason string) {
	database.comparison = evidenceComparison{identity: identity, diffs: []string{reason},
		reason: reason + "; refresh the server to see which database it is"}
	database.invalidateLocked()
	c.staleDBLocked(profile, database, "Identity check failed during a read: "+reason)
	c.failUnitLocked(unit, reason, false)
}

// principalChangedLocked records that the login's principal changed during
// a read. Every held unit was read under a principal that may no longer
// apply; the reason stays until each is read again (review 25).
func (c *Core) principalChangedLocked(profile *profileState, database *databaseState, unit *unitState, reason string) {
	database.availability = api.AvailUnknown
	database.availabilityMessage = "the login's principal changed; visibility will be probed again"
	database.coverage = m.CoverageUnproven
	database.invalidateLocked()
	c.staleDBLocked(profile, database, "Principal changed during a read: "+reason)
	c.failUnitLocked(unit, reason, false)
}

// readFailedLocked records a failed read. A detail or source the server says
// is not found or not visible has its held content withheld (review 3).
func (c *Core) readFailedLocked(profile *profileState, database *databaseState, unit *unitState, err error, reason string) m.Conn {
	var modelErr *m.Error
	kind := m.ErrOther
	if errors.As(err, &modelErr) {
		kind = modelErr.Kind
	}
	if endsOneSession(err) {
		c.sessionEndedLocked(profile, database, modelErr.Message)
		c.failUnitLocked(unit, reason, false)
		return nil
	}
	if connectionLost(kind) {
		c.failUnitLocked(unit, reason, false)
		return c.loseConnectionLocked(profile, err)
	}
	switch kind {
	case m.ErrNotFound:
		if unit.ref.kind != kindNames {
			for _, held := range []*unitState{database.details[unit.ref.key], database.sources[unit.ref.key]} {
				if held != nil && (held == unit || held.hasData) {
					withholdLocked(held, api.UnitNoLongerListed, "Not found or not visible to this login: "+modelErr.Message+
						" The held content is not shown; refresh the names to see whether it moved.")
				}
			}
			return nil
		}
	case m.ErrNotReady:
		database.availability = api.AvailNotReady
		database.availabilityMessage = modelErr.Message
		c.staleDBLocked(profile, database, "Not ready: "+modelErr.Message)
	case m.ErrLockTimeout:
		database.availability = api.AvailBlocked
		database.availabilityMessage = "timed out waiting for a lock"
		if modelErr.Blocker != "" {
			database.availabilityMessage += "; blocked by session " + modelErr.Blocker
		}
		c.staleDBLocked(profile, database, "Catalog blocked: "+database.availabilityMessage)
		reason = database.availabilityMessage
	case m.ErrDeadline:
		reason = "no answer within the limit: " + modelErr.Message
	case m.ErrOther:
		reason += notUnderstoodHint(profile, modelErr)
	}
	c.failUnitLocked(unit, reason, false)
	unit.notOpen = kind == m.ErrNotReady
	return nil
}

// sessionEndedLocked records that a session in one database ended. Whether the
// connection is lost too is settled by afterSessionEnded.
func (c *Core) sessionEndedLocked(profile *profileState, database *databaseState, message string) {
	database.availability = api.AvailUnknown
	database.availabilityMessage = "the session in this database ended: " + message
	c.staleDBLocked(profile, database, "The session in this database ended: "+message)
}

// noteCoverageLocked acts on the coverage just seen for a database. If it is no
// longer full, the login may see less than it did: reads in flight are
// invalidated, and everything held is stale until it is read again.
func (c *Core) noteCoverageLocked(profile *profileState, database *databaseState, seen m.Coverage) {
	if database.coverage != m.CoverageFull || seen == m.CoverageFull {
		return
	}
	database.coverage = m.CoverageUnproven
	database.invalidateLocked()
	c.staleDBLocked(profile, database, "This login may see less now than when this was read.")
}

// publishLocked makes an accepted read the unit's content.
func (c *Core) publishLocked(profile *profileState, database *databaseState, unit *unitState, read payload, start, end time.Time) {
	coverage := read.evidence.Stamp.Coverage
	if coverage == "" {
		coverage = m.CoverageUnproven
	}
	c.noteCoverageLocked(profile, database, coverage) // before publishing, which clears this unit's own reasons
	switch unit.ref.kind {
	case kindNames:
		c.publishNamesLocked(profile, database, unit, read.names, read.evidence, coverage, start, end)
	case kindDetail:
		c.publishCommon(unit, read.evidence, coverage, start, end)
		unit.detail = read.detail
		noteReadsDisagreeLocked(database, unit, database.sources[unit.ref.key])
		noteForeignKeysDifferLocked(database, unit)
		noteColumnsDifferLocked(database, unit)
	case kindSource:
		c.publishCommon(unit, read.evidence, coverage, start, end)
		unit.source = read.source
		noteReadsDisagreeLocked(database, unit, database.details[unit.ref.key])
	}
}

// noteReadsDisagreeLocked compares the modification date in a detail or source
// just published with the object's other unit and with the name list. Where two
// differ, the content read earlier is old, whichever of them was published last.
func noteReadsDisagreeLocked(database *databaseState, published, other *unitState) {
	object, _ := heldObjectOf(published)
	if database.names != nil && database.names.hasData {
		noteModifiedLocked(database, published, object, database.names.readStart)
	}
	if other == nil || !other.hasData {
		return
	}
	otherObject, _ := heldObjectOf(other)
	datesKnown := object.ModifiedHint != "" && otherObject.ModifiedHint != ""
	if !datesKnown || object.ModifiedHint == otherObject.ModifiedHint {
		return
	}
	if other.readStart.Before(published.readStart) {
		other.addStale(modifiedSinceReason)
	} else {
		published.addStale(modifiedSinceReason)
	}
}

// publishCommon records what every accepted read replaces: the state, the
// reasons the old content was stale, Verify's findings and the evidence.
func (c *Core) publishCommon(unit *unitState, readEvidence m.ReadEvidence, coverage m.Coverage, start, end time.Time) {
	unit.hasData = true
	unit.generation++
	unit.state = api.UnitRead
	unit.stale = nil
	unit.errorText = ""
	unit.notOpen = false
	unit.inconsistent = false
	unit.verify = nil
	unit.readStart, unit.readEnd = start, end
	unit.evidence = readEvidence
	unit.coverage = coverage
	unit.lastUsed = end
}

// failUnitLocked records a failed read. Content already held stays, marked
// stale with the reason; a unit with nothing held is failed.
func (c *Core) failUnitLocked(unit *unitState, reason string, inconsistent bool) {
	unit.errorText = reason
	unit.notOpen = false
	unit.inconsistent = inconsistent
	if unit.hasData {
		unit.state = api.UnitStale
		unit.addStale(reason)
	} else {
		unit.state = api.UnitFailed
	}
}

// loseConnectionLocked records a lost connection. Units stay, marked stale;
// reconnecting does not clear that.
func (c *Core) loseConnectionLocked(profile *profileState, err error) m.Conn {
	conn := profile.conn
	profile.conn = nil
	profile.session++
	transport, message := transportFor(profile.settings.Engine, err)
	profile.transport = transport
	profile.message = message
	profile.noteRefusedCertificateLocked(err)
	profile.since = c.clock.Now()
	for _, database := range profile.databases {
		database.availability = api.AvailUnknown
	}
	c.staleProfileLocked(profile, fmt.Sprintf("Connection lost at %s: %s.", timeText(profile.since), errorMessage(err)))
	c.queriesEndedLocked(profile)
	c.emitLocked(profile.settings.ID, "", nil)
	return conn
}

// publishNamesLocked replaces the names-and-edges unit and applies rule 5. The
// new list replaces the old one whole: an object it does not have is in no list
// any more, so a table that was dropped and created again is listed once.
func (c *Core) publishNamesLocked(profile *profileState, database *databaseState, unit *unitState, names *m.NamesAndEdges, readEvidence m.ReadEvidence, coverage m.Coverage, start, end time.Time) {
	previous := unit.names
	position := make(map[m.ObjectKey]int, len(names.Objects))
	for i, object := range names.Objects {
		position[object.Key] = i
	}
	// "Dropped" needs full coverage in this read and the one before it (section 4.2).
	absent := api.UnitNoLongerListed
	if previous != nil && unit.coverage == m.CoverageFull && coverage == m.CoverageFull {
		absent = api.UnitDropped
	}
	// The revision advances only when the list changed. A request joins a
	// read already in flight only if both were made under the same revision
	// (sameCapture).
	listChanged := previous == nil || !reflect.DeepEqual(previous.Schemas, names.Schemas) ||
		!reflect.DeepEqual(previous.Objects, names.Objects) || !reflect.DeepEqual(previous.Edges, names.Edges)
	if listChanged {
		database.namesRevision++
	}
	c.publishCommon(unit, readEvidence, coverage, start, end)
	unit.names = names
	unit.index = position
	unit.edgeGaps = edgeGapsByObject(names.Edges)
	database.coverage = coverage

	// Rule 5, for detail and source units alike (review 4).
	for _, units := range []map[m.ObjectKey]*unitState{database.details, database.sources} {
		for _, held := range units {
			if heldObject, ok := heldObjectOf(held); ok {
				noteModifiedLocked(database, held, heldObject, start)
				noteColumnsDifferLocked(database, held)
				c.reconcileHeldLocked(profile, database, units, held, heldObject, absent)
			}
		}
	}
}

// noteForeignKeysDifferLocked compares the foreign keys a table's detail saw
// with those of the name list, which the object's page shows. Where they differ,
// whichever was read earlier is old.
func noteForeignKeysDifferLocked(database *databaseState, detailUnit *unitState) {
	names := database.names
	if names == nil || !names.hasData {
		return
	}
	object := detailUnit.detail.Object
	inNames := map[m.ForeignKeyID]bool{}
	for _, edge := range names.names.Edges {
		if edge.From.State == m.EndResolved && edge.From.Key == object.Key {
			inNames[m.ForeignKeyID{ID: edge.Key.ID, Name: edge.Name}] = true
		}
	}
	same := len(inNames) == len(detailUnit.detail.ForeignKeys)
	for _, key := range detailUnit.detail.ForeignKeys {
		same = same && inNames[key]
	}
	if !same {
		olderOf(names, detailUnit).addStale(fmt.Sprintf("The foreign keys of %s.%s changed on the server since this was read.", object.Schema, object.Name))
	}
}

// noteColumnsDifferLocked compares the columns and parameters a detail saw with
// those of the name list. Where they differ, whichever was read earlier is old.
// This needs no modification date, which not every change moves.
func noteColumnsDifferLocked(database *databaseState, detailUnit *unitState) {
	names := database.names
	if names == nil || !names.hasData || detailUnit.detail == nil {
		return
	}
	object := detailUnit.detail.Object
	if _, listed := database.lookup(object.Key); !listed {
		return
	}
	if !sameColumns(*detailUnit.detail, names.names.Outlines[object.Key]) {
		olderOf(names, detailUnit).addStale(fmt.Sprintf("The columns or parameters of %s.%s changed on the server since this was read.", object.Schema, object.Name))
	}
}

// sameColumns reports whether a detail has the columns and parameters of an
// outline, in the same order.
func sameColumns(detail m.ObjectDetail, outline m.Outline) bool {
	columns := slices.SortedFunc(slices.Values(detail.Columns), func(a, b m.Column) int { return a.Ordinal - b.Ordinal })
	return slices.EqualFunc(columns, outline.Columns, func(column m.Column, listed m.OutlineColumn) bool {
		return column.Name == listed.Name && column.Type == listed.Type && column.Nullable == listed.Nullable
	}) && slices.Equal(detail.Parameters, outline.Parameters)
}

// olderOf returns whichever of two units was read earlier.
func olderOf(names, detailUnit *unitState) *unitState {
	if detailUnit.readStart.Before(names.readStart) {
		return detailUnit
	}
	return names
}

const modifiedSinceReason = "Modified on the server since it was read."

// noteModifiedLocked marks a detail or source old when a name list read after
// it gives the object another modification date. An unchanged date proves
// nothing and changes nothing: not every change moves it.
func noteModifiedLocked(database *databaseState, unit *unitState, held m.Object, namesReadStart time.Time) {
	listed, ok := database.lookup(unit.ref.key)
	datesKnown := ok && listed.ModifiedHint != "" && held.ModifiedHint != ""
	if datesKnown && listed.ModifiedHint != held.ModifiedHint && unit.readStart.Before(namesReadStart) {
		unit.addStale(modifiedSinceReason)
	}
}

// heldObjectOf returns the object a held detail or source was read for.
func heldObjectOf(unit *unitState) (m.Object, bool) {
	switch {
	case !unit.hasData:
		return m.Object{}, false
	case unit.detail != nil:
		return unit.detail.Object, true
	case unit.source != nil:
		return unit.source.Object, true
	}
	return m.Object{}, false
}

// reconcileHeldLocked applies rule 5 to one held detail or source unit. A unit
// whose object keeps its key, schema and name stays. One that is not shown is
// released. For a shown one: moved or renamed is marked stale; dropped under
// full coverage keeps its content, marked dropped; no longer listed has its
// content withheld (section 4.2, review 3). absent says which of the two an
// object missing from the new list is. One already marked dropped stays so,
// whatever a later list can prove (review 36).
func (c *Core) reconcileHeldLocked(profile *profileState, database *databaseState, units map[m.ObjectKey]*unitState, unit *unitState, held m.Object, absent api.UnitState) {
	key := unit.ref.key
	current, listed := database.lookup(key)
	unchanged := listed && current.Schema == held.Schema && current.Name == held.Name
	if unchanged {
		return
	}
	if !database.displayed[key] {
		c.cancelUnitLocked(unit)
		delete(units, key)
		return
	}
	switch {
	case listed:
		why := fmt.Sprintf("Moved or renamed since it was read: now %s.%s.", current.Schema, current.Name)
		unit.errorText = why
		unit.addStale(why)
		unit.state = api.UnitStale
	case absent == api.UnitDropped || unit.state == api.UnitDropped:
		unit.errorText = droppedReason
		unit.addStale(droppedReason)
		unit.state = api.UnitDropped
	default:
		withholdLocked(unit, api.UnitNoLongerListed, noLongerListedReason+" The held content is not shown.")
	}
	c.emitLocked(profile.settings.ID, database.id, &key)
}
