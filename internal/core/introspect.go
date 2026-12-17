package core

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// Introspection reads the detail and the source of every object of a database
// after its names were read. It works in batches of up to MaxObjectsPerRead
// objects, one batch at a time, on its own goroutine.
//
// It has no rules of its own about what may be shown: every object in a batch
// has its own flight and ticket, and passes the gate like an object the user
// opened. Someone who opens an object while its batch is being read waits for
// that read instead of starting another.

// introspection is one run over a database. All fields are used under c.mu.
type introspection struct {
	from    origin
	session uint64 // the connection it started on; it does not move to another
	// rereadBefore: content read before this moment is read again. When zero,
	// only what is missing or known to be out of date is read.
	rereadBefore time.Time
	todo         []unitRef
	putBack      map[unitRef]bool // read once more after its first read was discarded
	stopAsked    bool
	timeoutsLeft int
	ended        string // why it ended early; empty when everything was tried
}

// timeoutsPerIntrospection bounds how often a run splits a batch that timed
// out, so that a database full of locks cannot keep it waiting for hours.
const timeoutsPerIntrospection = 20

// Introspect reads what is missing or out of date in a database whose names
// are held, for instance after the user stopped an earlier run.
func (c *Core) Introspect(ctx context.Context, profileID m.ProfileID, databaseID m.DatabaseID) error {
	if err := c.enter(); err != nil {
		return err
	}
	defer c.leave()
	ctx, cancel := c.opCtx(ctx)
	defer cancel()
	c.mu.Lock()
	defer c.mu.Unlock()
	profile, database, err := c.dbLocked(profileID, databaseID)
	if err != nil {
		return err
	}
	if !c.readyForReadLocked(ctx, profile, database) {
		return errors.New(may(api.ActRead, profile, database).Reason)
	}
	if database.names == nil || !database.names.hasData {
		return errors.New("load the names first")
	}
	c.startIntrospectionLocked(profile, database, byUser, time.Time{})
	return nil
}

// StopIntrospection ends a run after the batch being read now. What was read
// stays.
func (c *Core) StopIntrospection(ctx context.Context, profileID m.ProfileID, databaseID m.DatabaseID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, database, err := c.dbLocked(profileID, databaseID)
	if err != nil {
		return err
	}
	if database.introspection != nil {
		database.introspection.stopAsked = true
		c.emitLocked(profileID, databaseID, nil)
	}
	return nil
}

// startIntrospectionLocked starts a run and lets it replace one in progress,
// whose list of objects may be older than the names just read. An automatic
// run does not start again what the user stopped.
func (c *Core) startIntrospectionLocked(profile *profileState, database *databaseState, from origin, rereadBefore time.Time) {
	previous := database.introspection
	stoppedByUser := database.introspectionStopped || (previous != nil && previous.stopAsked)
	if c.closed || !c.introspects || (from == automatic && stoppedByUser) {
		return
	}
	if previous != nil && !previous.stopAsked {
		// What the previous run still had to read again is still to be read again.
		if previous.rereadBefore.After(rereadBefore) {
			rereadBefore = previous.rereadBefore
		}
		if previous.from == byUser {
			from = byUser
		}
	}
	run := &introspection{from: from, session: profile.session, rereadBefore: rereadBefore, todo: unitsToIntrospect(profile, database),
		putBack: map[unitRef]bool{}, timeoutsLeft: timeoutsPerIntrospection}
	database.introspection = run
	database.introspectionNote = ""
	database.introspectionStopped = false
	c.wg.Add(1)
	go c.runIntrospection(profile, database, run)
	c.emitLocked(profile.settings.ID, database.id, nil)
}

// partsOf lists what is read of an object. Constraints come with their table.
func partsOf(class m.Class) []unitKind {
	switch {
	case class == m.ClassConstraint:
		return nil
	case sourceIsGenerated(class):
		return []unitKind{kindDetail}
	}
	return []unitKind{kindDetail, kindSource}
}

// unitsToIntrospect lists every detail and then every source, each with the
// objects on screen first.
func unitsToIntrospect(profile *profileState, database *databaseState) []unitRef {
	var units []unitRef
	for _, kind := range []unitKind{kindDetail, kindSource} {
		start := len(units)
		for _, object := range database.names.names.Objects {
			for _, part := range partsOf(object.Key.Class) {
				if part == kind {
					units = append(units, unitRef{profile: profile.settings.ID, database: database.id, kind: kind, key: object.Key})
				}
			}
		}
		ofKind := units[start:]
		sort.SliceStable(ofKind, func(i, j int) bool {
			return database.displayed[ofKind[i].key] && !database.displayed[ofKind[j].key]
		})
	}
	return units
}

// wants reports whether the run still has to read a unit.
func (run *introspection) wants(unit *unitState) bool {
	return unit == nil || !isCurrent(unit) || unit.readStart.Before(run.rereadBefore)
}

// isCurrent reports whether a unit's content is held and nothing is known that
// makes it old.
func isCurrent(unit *unitState) bool {
	return unit.hasData && unit.state == api.UnitRead && len(unit.stale) == 0 && len(unit.verify) == 0
}

// runIntrospection reads batch after batch until the list is empty or the run
// may not go on.
func (c *Core) runIntrospection(profile *profileState, database *databaseState, run *introspection) {
	defer c.wg.Done()
	for {
		c.mu.Lock()
		batch := c.nextBatchLocked(profile, database, run)
		c.mu.Unlock()
		if len(batch) == 0 {
			break
		}
		c.readBatch(profile, database, run, batch)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if database.introspection != run {
		return // a newer run took over
	}
	database.introspection = nil
	database.introspectionNote = run.ended
	database.introspectionStopped = run.stopAsked
	c.emitLocked(profile.settings.ID, database.id, nil)
}

// whyIntrospectionEndsLocked says why a run may not read on, or nothing.
func (c *Core) whyIntrospectionEndsLocked(profile *profileState, database *databaseState, run *introspection) string {
	switch {
	case run.ended != "":
		return run.ended
	case c.closed, profile.databases[database.id] != database, database.introspection != run:
		return "The run was replaced or its database removed."
	case run.stopAsked:
		return "Stopped."
	case profile.session != run.session:
		return "The connection ended."
	}
	if row, why := classify(profile, database); row != rowOK {
		return why
	}
	if run.from == automatic && !automaticReadAllowedLocked(profile, database) {
		return "Automatic reads are not allowed in this database."
	}
	return ""
}

// nextBatchLocked takes the next units of one kind off the list and opens a
// flight for each. It returns none when the run is over.
func (c *Core) nextBatchLocked(profile *profileState, database *databaseState, run *introspection) []*flight {
	if len(run.todo) == 0 {
		return nil
	}
	if run.ended = c.whyIntrospectionEndsLocked(profile, database, run); run.ended != "" {
		return nil
	}
	var batch []*flight
	for len(run.todo) > 0 && len(batch) < m.MaxObjectsPerRead {
		ref := run.todo[0]
		if len(batch) > 0 && ref.kind != batch[0].ticket.unit.kind {
			break
		}
		units := database.unitsOf(ref.kind)
		unit := units[ref.key]
		if _, listed := database.lookup(ref.key); listed && run.wants(unit) {
			if unit == nil {
				if c.heldUnitsLocked() >= c.limits.MaxHeldUnits {
					run.ended = fmt.Sprintf("Troth holds at most %d objects and sources at once. The rest are read when you open them.", c.limits.MaxHeldUnits)
					break
				}
				unit = c.newUnitLocked(ref)
				units[ref.key] = unit
			}
			inFlight := c.newFlightLocked(profile, database, unit)
			inFlight.background = true
			batch = append(batch, inFlight)
		}
		run.todo = run.todo[1:]
	}
	return batch
}

// readBatch reads a batch, in halves if it times out: then only the objects
// that are really locked stay unread.
func (c *Core) readBatch(profile *profileState, database *databaseState, run *introspection, batch []*flight) {
	c.mu.Lock()
	timeoutsLeft, approved := run.timeoutsLeft, approvedEvidenceLocked(database)
	c.mu.Unlock()
	inHalvesOnTimeout(batch, &timeoutsLeft, func(part []*flight, last bool) (timedOut bool) {
		start := c.clock.Now()
		reads, err := c.readTogether(part, approved)
		if isTimeout(err) && !last {
			return true
		}
		c.settleBatch(profile, database, run, part, reads, err, start, c.clock.Now())
		return false
	})
	c.mu.Lock()
	run.timeoutsLeft = timeoutsLeft
	if timeoutsLeft == 0 && run.ended == "" {
		run.ended = "Too many reads timed out; another session may hold locks in this database."
	}
	c.mu.Unlock()
}

// inHalvesOnTimeout calls read with all items. When it reports a timeout, the
// two halves are read on their own, and so on, for as long as timeoutsLeft
// lasts. last tells read that it will not be asked again for these items.
func inHalvesOnTimeout[T any](items []T, timeoutsLeft *int, read func(items []T, last bool) (timedOut bool)) {
	last := len(items) == 1 || *timeoutsLeft == 0
	if timedOut := read(items, last); last || !timedOut {
		return
	}
	*timeoutsLeft--
	half := len(items) / 2
	inHalvesOnTimeout(items[:half], timeoutsLeft, read)
	inHalvesOnTimeout(items[half:], timeoutsLeft, read)
}

func isTimeout(err error) bool {
	var modelErr *m.Error
	return errors.As(err, &modelErr) && (modelErr.Kind == m.ErrLockTimeout || modelErr.Kind == m.ErrDeadline)
}

// batchRead is what one object of a batch came back as, already examined.
type batchRead struct {
	result  outcome
	content payload
}

// readTogether reads the objects of a batch in one adapter call. The error
// concerns the whole call; it is in every result too.
func (c *Core) readTogether(batch []*flight, approved *m.DatabaseEvidence) ([]batchRead, error) {
	first := batch[0].ticket // all flights of a batch were opened in the same state
	keys := make([]m.ObjectKey, len(batch))
	for i, inFlight := range batch {
		keys[i] = inFlight.ticket.unit.key
	}
	answers, err := c.callAdapterForMany(c.root, first.conn, first.ref, first.unit.kind, keys)
	reads := make([]batchRead, len(batch))
	for i, inFlight := range batch {
		reads[i].result, reads[i].content = examine(inFlight.ticket, approved, answers[i])
	}
	return reads, err
}

// callAdapterForMany reads objects in one adapter call with a deadline. It
// returns an answer for each key. An error of the whole call is returned and is
// also in every answer. Errors are normalised.
func (c *Core) callAdapterForMany(ctx context.Context, conn m.Conn, ref m.DatabaseRef, kind unitKind, keys []m.ObjectKey) ([]adapterAnswer, error) {
	callCtx, cancel := c.callCtx(ctx)
	defer cancel()
	var answers []adapterAnswer
	var evidence m.ReadEvidence
	var err error
	switch {
	case conn == nil:
		err = errNoConnection
	case kind == kindDetail:
		var results []m.DetailResult
		results, evidence, err = conn.Details(callCtx, ref, keys)
		for _, result := range results {
			answers = append(answers, detailAnswer(result.Detail, result.Evidence, result.Err))
		}
	default:
		var results []m.SourceResult
		results, evidence, err = conn.Sources(callCtx, ref, keys)
		for _, result := range results {
			answers = append(answers, sourceAnswer(result.Source, result.Evidence, result.Err))
		}
	}
	if err == nil && len(answers) != len(keys) {
		err = &m.Error{Kind: m.ErrInvalidRead, Message: fmt.Sprintf("%d results for %d objects", len(answers), len(keys))}
	}
	if err != nil {
		err = c.normalise(callCtx, err)
		answers = make([]adapterAnswer, len(keys))
		for i := range answers {
			answers[i] = adapterAnswer{read: payload{evidence: cloneReadEvidence(evidence)}, err: err}
		}
		return answers, err
	}
	for i := range answers {
		if answers[i].err != nil {
			answers[i].err = c.normalise(callCtx, answers[i].err)
		}
	}
	return answers, nil
}

// settleBatch passes every object of a batch through the gate and carries out
// the verdicts. An object whose two passes differed is read again on its own.
func (c *Core) settleBatch(profile *profileState, database *databaseState, run *introspection, batch []*flight, reads []batchRead, err error, start, end time.Time) {
	c.mu.Lock()
	var toClose m.Conn
	var readAgain, finished []*flight
	callFailed := err != nil && !isTimeout(err)
	callFailureRecorded := false
	for i, inFlight := range batch {
		result := reads[i].result
		result.attemptsLeft = true
		currentProfile, currentDatabase, now := c.gateNowLocked(inFlight)
		decision, reason := gate{}.judge(inFlight.ticket, now, result)
		if decision == vRetry {
			readAgain = append(readAgain, inFlight)
			continue
		}
		switch {
		case decision == vFail && isTimeout(err):
			// One locked object does not block the catalog: the rest could be read.
			noteFinishedLocked(inFlight)
			c.failUnitLocked(inFlight.unit, "Not read: "+errorMessage(err), false)
		case decision == vFail && callFailureRecorded:
			// What one failed call means for the database and the connection is
			// recorded once. Every object it was to read still looks old.
			noteFinishedLocked(inFlight)
			c.failUnitLocked(inFlight.unit, reason, false)
		default:
			callFailureRecorded = callFailureRecorded || (decision == vFail && callFailed)
			if closing := c.applyLocked(currentProfile, currentDatabase, inFlight, decision, reason, result, reads[i].content, start, end); closing != nil {
				toClose = closing
			}
		}
		inFlight.verdict, inFlight.reason = decision, reason
		finished = append(finished, inFlight)
	}
	if callFailed && run.ended == "" {
		run.ended = "The read failed: " + errorMessage(err)
	}
	if endsOneSession(err) {
		// As for a single read: ask the server before the waiters are told.
		c.mu.Unlock()
		c.afterSessionEnded(profile, run.session, database.id)
		c.mu.Lock()
	}
	for _, inFlight := range finished {
		c.finishBackgroundFlightLocked(database, run, inFlight)
	}
	approved := approvedEvidenceLocked(database)
	for _, inFlight := range readAgain {
		ctx, cancel := context.WithCancel(c.root)
		inFlight.cancel = cancel
		c.wg.Add(1)
		go c.run(ctx, inFlight, approved)
	}
	c.evictLocked()
	c.emitLocked(profile.settings.ID, database.id, nil)
	c.mu.Unlock()
	if toClose != nil {
		toClose.Close()
	}
	for _, inFlight := range readAgain {
		<-inFlight.done
	}
}

// finishBackgroundFlightLocked ends one flight of a batch. The batch sends one
// event for the database; an object on screen, or one somebody waits for, also
// gets its own. A discarded read is tried once more: its unit may have been
// closed and still be missing.
func (c *Core) finishBackgroundFlightLocked(database *databaseState, run *introspection, inFlight *flight) {
	ref := inFlight.ticket.unit
	c.endFlightLocked(database, inFlight, inFlight.verdict, inFlight.reason)
	if inFlight.verdict == vDiscard && !run.putBack[ref] {
		run.putBack[ref] = true
		run.todo = append(run.todo, ref)
	}
	if database.displayed[ref.key] || inFlight.waiters > 1 {
		c.emitLocked(ref.profile, ref.database, &ref.key)
	}
}

// introspectionView counts objects by what is held of them now, so the numbers
// stay true after a run: content that became old no longer counts.
func introspectionView(database *databaseState) api.Introspection {
	run := database.introspection
	view := api.Introspection{Running: run != nil, Stopping: run != nil && run.stopAsked}
	if database.names == nil || !database.names.hasData {
		return view
	}
	for _, object := range database.names.names.Objects {
		parts := partsOf(object.Key.Class)
		if len(parts) == 0 {
			continue
		}
		view.Total++
		current, failed := true, false
		for _, part := range parts {
			unit := database.unitsOf(part)[object.Key]
			current = current && unit != nil && isCurrent(unit)
			failed = failed || (unit != nil && unit.state == api.UnitFailed)
		}
		if current {
			view.Current++
		}
		if failed {
			view.Failed++
		}
	}
	if view.Current < view.Total {
		view.Note = database.introspectionNote
	}
	return view
}
