package core

import (
	"context"
	"errors"
	"fmt"

	"troth/internal/api"
	"troth/internal/config"
	m "troth/internal/model"
)

// startReadLocked captures a ticket before any I/O and starts (or joins) a
// flight. fresh requests never join: a user's refresh reads after the click.
func (c *Core) startReadLocked(profile *profileState, database *databaseState, unit *unitState, fresh bool) *flight {
	captured := ticket{
		unit:          unit.ref,
		session:       profile.session,
		approval:      database.approvalRev(),
		principal:     profile.principal(),
		namesRevision: database.namesRevision,
		validity:      database.validity,
		epoch:         unit.epoch,
		ref:           database.ref(profile.settings.ID),
		conn:          profile.conn,
	}
	if unit.ref.kind != kindNames {
		if object, ok := database.lookup(unit.ref.key); ok {
			captured.expect = &object
		}
	}
	if !fresh {
		for _, inFlight := range unit.flights {
			if !inFlight.cancelled && sameCapture(inFlight.ticket, captured) {
				inFlight.waiters++
				return inFlight
			}
		}
	}
	unit.seq++
	captured.seq = unit.seq
	ctx, cancel := context.WithCancel(c.root)
	inFlight := &flight{ticket: captured, unit: unit, waiters: 1, fresh: fresh, cancel: cancel, done: make(chan struct{})}
	unit.flights = append(unit.flights, inFlight)
	if unit.attempt == 0 {
		unit.attempt = 1
	}
	var approved *m.DatabaseEvidence
	if database.approval != nil {
		evidence := config.CloneEvidence(database.approval.Evidence)
		approved = &evidence
	}
	c.wg.Add(1)
	go c.run(ctx, inFlight, approved)
	c.emitLocked(profile.settings.ID, database.id, keyPtr(unit.ref))
	return inFlight
}

// keyPtr is the key an event names for a unit: none for a names unit.
func keyPtr(ref unitRef) *m.ObjectKey {
	if ref.kind == kindNames {
		return nil
	}
	key := ref.key
	return &key
}

// sameCapture reports whether a request may join a read already in flight:
// only if both were made in the same world (gate rule 1) and expect the same
// object.
func sameCapture(a, b ticket) bool {
	if a.session != b.session || a.approval != b.approval || a.principal != b.principal || a.epoch != b.epoch || a.namesRevision != b.namesRevision || a.validity != b.validity {
		return false
	}
	if (a.expect == nil) != (b.expect == nil) {
		return false
	}
	return a.expect == nil || *a.expect == *b.expect
}

// wait blocks until the flight ends or ctx ends, and returns the flight's
// verdict, read under the lock (review 28). A caller that gives up gets
// vDiscard; a read nobody waits for any more is cancelled.
func (c *Core) wait(ctx context.Context, inFlight *flight) verdict {
	select {
	case <-inFlight.done:
	case <-ctx.Done():
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-inFlight.done:
		return inFlight.verdict
	default:
	}
	inFlight.waiters--
	if inFlight.waiters <= 0 {
		inFlight.cancelled = true
		inFlight.cancel()
	}
	return vDiscard
}

// payload is the content of one accepted attempt, with its evidence.
type payload struct {
	names    *m.NamesAndEdges
	detail   *m.ObjectDetail
	source   *m.SourceText
	evidence m.ReadEvidence
}

// run performs the attempts of one flight on its own goroutine.
func (c *Core) run(ctx context.Context, inFlight *flight, approved *m.DatabaseEvidence) {
	defer c.wg.Done()
	defer inFlight.cancel()
	for attempt := 1; ; attempt++ {
		start := c.clock.Now()
		result, read := c.attempt(ctx, inFlight.ticket, approved)
		end := c.clock.Now()

		c.mu.Lock()
		result.attemptsLeft = attempt < c.limits.MaxAttempts
		profile, database, now := c.gateNowLocked(inFlight)
		decision, reason := gate{}.judge(inFlight.ticket, now, result)
		if decision == vRetry {
			inFlight.unit.attempt = attempt + 1
			c.emitLocked(inFlight.ticket.unit.profile, inFlight.ticket.unit.database, keyPtr(inFlight.ticket.unit))
			c.mu.Unlock()
			continue
		}
		if decision == vExhausted {
			reason = fmt.Sprintf("catalog changing, %d attempts failed (%s)", attempt, reason)
		}
		toClose := c.applyLocked(profile, database, inFlight, decision, reason, result, read, start, end)
		if decision == vFail && endsOneSession(result.err) {
			// The waiters hear about this read only after the server was
			// asked, so what they are shown next is already settled.
			c.mu.Unlock()
			c.afterSessionEnded(profile, inFlight.ticket.session, inFlight.ticket.unit.database)
			c.mu.Lock()
		}
		c.finishFlightLocked(database, inFlight, decision, reason)
		c.mu.Unlock()
		if toClose != nil {
			toClose.Close()
		}
		return
	}
}

// gateNowLocked reads the current values the gate compares against. A unit
// that is no longer held counts as cancelled.
func (c *Core) gateNowLocked(inFlight *flight) (*profileState, *databaseState, gateNow) {
	ref := inFlight.ticket.unit
	now := gateNow{cancelled: inFlight.cancelled || c.closed}
	profile, ok := c.profiles[ref.profile]
	if !ok {
		now.cancelled = true
		return nil, nil, now
	}
	database, ok := profile.databases[ref.database]
	if !ok {
		now.cancelled = true
		return profile, nil, now
	}
	var current *unitState
	switch ref.kind {
	case kindNames:
		current = database.names
	case kindDetail:
		current = database.details[ref.key]
	case kindSource:
		current = database.sources[ref.key]
	}
	if current != inFlight.unit {
		now.cancelled = true
	}
	now.session = profile.session
	now.approval = database.approvalRev()
	now.principal = profile.principal()
	now.validity = database.validity
	now.epoch = inFlight.unit.epoch
	now.lastFinished = inFlight.unit.lastFinished
	if database.names != nil && database.names.names != nil {
		now.lookup = database.lookup
	}
	return profile, database, now
}

// attempt does one adapter call with a deadline, then the checks that need
// no state: the stamps (rule R1), the two passes (section 5.2) and the
// content's own consistency. No lock is held.
func (c *Core) attempt(ctx context.Context, captured ticket, approved *m.DatabaseEvidence) (outcome, payload) {
	if captured.conn == nil {
		return outcome{err: &m.Error{Kind: m.ErrInterrupted, Message: "no connection"}}, payload{}
	}
	callCtx, cancel := c.callCtx(ctx)
	defer cancel()
	read, returned, err := callAdapter(callCtx, captured)
	if err != nil {
		// The answer may say which database gave it even if its content could
		// not be used: "object not found" from a replaced database is first of
		// all a replaced database. Without evidence only the error counts.
		problem := checkStamps(read.evidence, approved, captured.ref, captured.principal)
		if problem != nil && problem.kind != problemInvalid {
			return outcome{evidence: problem}, payload{}
		}
		return outcome{err: c.normalise(callCtx, err)}, payload{}
	}
	result := outcome{returned: returned}
	if problem := checkStamps(read.evidence, approved, captured.ref, captured.principal); problem != nil {
		result.evidence = problem
		return result, payload{}
	}
	if !read.evidence.PassesMatched {
		result.mismatch = "the two passes differ"
		if read.evidence.Mismatch != "" {
			result.mismatch += " in " + read.evidence.Mismatch
		}
		return result, payload{}
	}
	checked, mismatch, invalid := checkContent(read, captured)
	result.err, result.mismatch = invalid, mismatch
	if invalid != nil || mismatch != "" {
		return result, payload{}
	}
	return result, checked
}

// callAdapter reads the unit's content. Everything received is copied, so
// nothing the adapter keeps can change what is held. For a detail or source
// it also returns the object as read, for gate rule 3.
func callAdapter(ctx context.Context, captured ticket) (payload, *m.Object, error) {
	var (
		read     payload
		err      error
		returned *m.Object
	)
	switch captured.unit.kind {
	case kindNames:
		var names m.NamesAndEdges
		names, read.evidence, err = captured.conn.Names(ctx, captured.ref)
		names = cloneNames(names)
		read.names = &names
	case kindDetail:
		var detail m.ObjectDetail
		detail, read.evidence, err = captured.conn.Detail(ctx, captured.ref, captured.unit.key)
		detail = cloneDetail(detail)
		read.detail = &detail
		object := detail.Object
		returned = &object
	case kindSource:
		var source m.SourceText
		source, read.evidence, err = captured.conn.Source(ctx, captured.ref, captured.unit.key)
		read.source = &source
		object := source.Object
		returned = &object
	}
	read.evidence = cloneReadEvidence(read.evidence)
	return read, returned, err
}

// checkContent runs the checks of validate.go on the content read. A names
// read may come back rewritten (validateNames).
func checkContent(read payload, captured ticket) (payload, string, error) {
	statement := read.evidence.StatementID
	switch captured.unit.kind {
	case kindNames:
		checked, mismatch, invalid := validateNames(*read.names, captured.ref, read.evidence.Header.Coverage, statement)
		if invalid != nil || mismatch != "" {
			return payload{}, mismatch, invalid
		}
		read.names = &checked
	case kindDetail:
		if invalid := validateDetail(*read.detail, captured.ref, captured.unit.key, statement); invalid != nil {
			return payload{}, "", invalid
		}
	case kindSource:
		if invalid := validateSource(*read.source, captured.ref, statement); invalid != nil {
			return payload{}, "", invalid
		}
	}
	return read, "", nil
}

// normalise turns context endings and foreign errors into *model.Error.
func (c *Core) normalise(ctx context.Context, err error) error {
	var modelErr *m.Error
	if errors.As(err, &modelErr) {
		return modelErr
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return &m.Error{Kind: m.ErrDeadline, Message: fmt.Sprintf("no answer within %s", c.limits.CallTimeout), Err: err}
	}
	if errors.Is(err, context.Canceled) {
		return &m.Error{Kind: m.ErrOther, Message: "cancelled", Err: err}
	}
	return &m.Error{Kind: m.ErrOther, Message: unknownErrorText(err), Err: err}
}

// errorMessage is the text shown for an error: a model error's own message,
// which may come from the server and is shown but never logged, or a fixed
// sentence for anything else.
func errorMessage(err error) string {
	var modelErr *m.Error
	if errors.As(err, &modelErr) {
		return modelErr.Message
	}
	return unknownErrorText(err)
}

// unknownErrorText describes an error of a type the core does not know. Its
// text could carry a connection string or a password, so it is never shown or
// logged; only its Go type is (review 41).
func unknownErrorText(err error) string {
	return fmt.Sprintf("an unexpected error occurred (%T)", err)
}

// endsOneSession reports whether err says that the session a call used ended.
// That is evidence about one database, not about the connection.
func endsOneSession(err error) bool {
	var modelErr *m.Error
	return errors.As(err, &modelErr) && modelErr.Kind == m.ErrInterrupted
}

// connectionLost reports whether an error means the server could not be
// reached or logged in to at all.
func connectionLost(kind m.ErrorKind) bool {
	switch kind {
	case m.ErrUnreachable, m.ErrEngineSilent, m.ErrTLS, m.ErrLoginRefused:
		return true
	}
	return false
}

// transportFor describes a connection failure for the connection view.
func transportFor(err error) (api.Transport, string) {
	var modelErr *m.Error
	if !errors.As(err, &modelErr) {
		return api.Unreachable, "unreachable: " + unknownErrorText(err)
	}
	text := func(prefix string) string {
		if modelErr.Message == "" {
			return prefix
		}
		return prefix + ": " + modelErr.Message
	}
	switch modelErr.Kind {
	case m.ErrEngineSilent:
		return api.EngineSilent, text("the port answers but no database engine does")
	case m.ErrLoginRefused:
		return api.LoginRefused, text("login refused")
	case m.ErrTLS:
		return api.CertificateRefused, text("certificate refused")
	case m.ErrInterrupted:
		return api.Unreachable, text("connection lost")
	case m.ErrDeadline:
		return api.Unreachable, text("no answer within the limit")
	}
	return api.Unreachable, text("unreachable")
}

// finishFlightLocked ends a flight, wakes its waiters and releases units
// beyond the memory limit.
func (c *Core) finishFlightLocked(database *databaseState, inFlight *flight, decision verdict, reason string) {
	unit := inFlight.unit
	for i, other := range unit.flights {
		if other == inFlight {
			unit.flights = append(unit.flights[:i], unit.flights[i+1:]...)
			break
		}
	}
	if len(unit.flights) == 0 {
		unit.attempt = 0
	}
	inFlight.verdict, inFlight.reason = decision, reason
	close(inFlight.done)
	if database == nil {
		return
	}
	// Eviction runs after the flight is gone, so the unit just published is a
	// candidate too (review 35).
	defer c.evictLocked()
	// A unit that holds nothing and is no longer wanted is released.
	if !unit.hasData && len(unit.flights) == 0 && unit.state == api.UnitNotLoaded {
		switch unit.ref.kind {
		case kindDetail:
			if database.details[unit.ref.key] == unit && !database.displayed[unit.ref.key] {
				delete(database.details, unit.ref.key)
			}
		case kindSource:
			if database.sources[unit.ref.key] == unit && !database.displayed[unit.ref.key] {
				delete(database.sources, unit.ref.key)
			}
		}
	}
	c.emitLocked(unit.ref.profile, unit.ref.database, keyPtr(unit.ref))
}
