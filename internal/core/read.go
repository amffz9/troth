package core

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"troth/internal/api"
	"troth/internal/config"
	m "troth/internal/model"
)

// startReadLocked captures a ticket before any I/O and starts (or joins) a
// flight. fresh requests never join: a user's refresh reads after the click.
func (c *Core) startReadLocked(profile *profileState, database *databaseState, unit *unitState, fresh bool) *flight {
	if !fresh {
		captured := captureLocked(profile, database, unit)
		for _, inFlight := range unit.flights {
			if !inFlight.cancelled && sameCapture(inFlight.ticket, captured) {
				inFlight.waiters++
				return inFlight
			}
		}
	}
	inFlight := c.newFlightLocked(profile, database, unit)
	ctx, cancel := context.WithCancel(c.root)
	inFlight.cancel = cancel
	c.wg.Add(1)
	go c.run(ctx, inFlight, knownEvidenceLocked(database))
	c.emitLocked(profile.settings.ID, database.id, keyPtr(unit.ref))
	return inFlight
}

// newFlightLocked registers a read of a unit, with its ticket. The caller does
// the reading, and sets cancel if the read can be cancelled.
func (c *Core) newFlightLocked(profile *profileState, database *databaseState, unit *unitState) *flight {
	captured := captureLocked(profile, database, unit)
	unit.seq++
	captured.seq = unit.seq
	inFlight := &flight{ticket: captured, unit: unit, waiters: 1, cancel: func() {}, done: make(chan struct{})}
	unit.flights = append(unit.flights, inFlight)
	if unit.attempt == 0 {
		unit.attempt = 1
	}
	return inFlight
}

// captureLocked records the state a request is made in. The ticket has no
// sequence number yet.
func captureLocked(profile *profileState, database *databaseState, unit *unitState) ticket {
	captured := ticket{
		unit:          unit.ref,
		session:       profile.session,
		revision:      database.knownRevision(),
		principal:     profile.principal(),
		namesRevision: database.namesRevision,
		validity:      database.validity,
		epoch:         unit.epoch,
		ref:           database.ref(profile.settings.ID),
		conn:          profile.conn,
	}
	captured.engine, _ = m.EngineOf(profile.settings.Engine)
	if unit.ref.kind != kindNames {
		if object, ok := database.lookup(unit.ref.key); ok {
			captured.expect = &object
		}
	}
	return captured
}

// knownEvidenceLocked is a copy of the evidence remembered of a database.
func knownEvidenceLocked(database *databaseState) *m.DatabaseEvidence {
	if database.known == nil {
		return nil
	}
	evidence := config.CloneEvidence(database.known.Evidence)
	return &evidence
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
	if a.session != b.session || a.revision != b.revision || a.principal != b.principal || a.epoch != b.epoch || a.namesRevision != b.namesRevision || a.validity != b.validity {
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
func (c *Core) run(ctx context.Context, inFlight *flight, known *m.DatabaseEvidence) {
	defer c.wg.Done()
	defer inFlight.cancel()
	for attempt := 1; ; attempt++ {
		start := c.clock.Now()
		result, read := c.attempt(ctx, inFlight.ticket, known)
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
	now.revision = database.knownRevision()
	now.principal = profile.principal()
	now.validity = database.validity
	now.epoch = inFlight.unit.epoch
	now.lastFinished = inFlight.unit.lastFinished
	if database.names != nil && database.names.names != nil {
		now.lookup = database.lookup
	}
	return profile, database, now
}

// attempt does one adapter call with a deadline and examines the answer. No
// lock is held.
func (c *Core) attempt(ctx context.Context, captured ticket, known *m.DatabaseEvidence) (outcome, payload) {
	if captured.conn == nil {
		return outcome{err: errNoConnection}, payload{}
	}
	callCtx, cancel := c.callCtx(ctx)
	defer cancel()
	answer := callAdapter(callCtx, captured)
	if answer.err != nil {
		answer.err = c.normalise(callCtx, answer.err)
	}
	return examine(captured, known, answer)
}

var errNoConnection = &m.Error{Kind: m.ErrInterrupted, Message: "no connection"}

// adapterAnswer is what the adapter said about one unit. Everything in it is
// copied, so nothing the adapter keeps can change what is held. For a detail or
// source, returned is the object as read, for gate rule 3.
type adapterAnswer struct {
	read     payload
	returned *m.Object
	err      error
}

// examine runs the checks on an answer that need no state: the stamp (rule
// R1), the two passes (section 5.2) and the content's own consistency. The
// error in the answer is already normalised.
func examine(captured ticket, known *m.DatabaseEvidence, answer adapterAnswer) (outcome, payload) {
	read := answer.read
	if answer.err != nil {
		// The answer may say which database gave it even if its content could
		// not be used: "object not found" from a replaced database is first of
		// all a replaced database. Without evidence only the error counts.
		problem := checkStamp(read.evidence.Stamp, known, captured.ref, captured.principal)
		if problem != nil && problem.kind != problemInvalid {
			return outcome{evidence: problem}, payload{}
		}
		return outcome{err: answer.err}, payload{}
	}
	result := outcome{returned: answer.returned}
	if problem := checkStamp(read.evidence.Stamp, known, captured.ref, captured.principal); problem != nil {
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

// callAdapter reads one unit.
func callAdapter(ctx context.Context, captured ticket) adapterAnswer {
	switch captured.unit.kind {
	case kindDetail:
		return detailAnswer(captured.conn.Detail(ctx, captured.ref, captured.unit.key))
	case kindSource:
		return sourceAnswer(captured.conn.Source(ctx, captured.ref, captured.unit.key))
	}
	names, evidence, err := captured.conn.Names(ctx, captured.ref)
	names = cloneNames(names)
	return adapterAnswer{read: payload{names: &names, evidence: cloneReadEvidence(evidence)}, err: err}
}

func detailAnswer(detail m.ObjectDetail, evidence m.ReadEvidence, err error) adapterAnswer {
	detail = cloneDetail(detail)
	object := detail.Object
	return adapterAnswer{read: payload{detail: &detail, evidence: cloneReadEvidence(evidence)}, returned: &object, err: err}
}

func sourceAnswer(source m.SourceText, evidence m.ReadEvidence, err error) adapterAnswer {
	object := source.Object
	return adapterAnswer{read: payload{source: &source, evidence: cloneReadEvidence(evidence)}, returned: &object, err: err}
}

// checkContent runs the checks of validate.go on the content read. A names
// read may come back rewritten (validateNames).
func checkContent(read payload, captured ticket) (payload, string, error) {
	statement := read.evidence.StatementID
	switch captured.unit.kind {
	case kindNames:
		checked, mismatch, invalid := validateNames(*read.names, captured.ref, read.evidence.Stamp.Coverage, statement)
		if invalid != nil || mismatch != "" {
			return payload{}, mismatch, invalid
		}
		read.names = &checked
	case kindDetail:
		if invalid := validateDetail(*read.detail, captured.ref, captured.engine, statement); invalid != nil {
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

// transportFor describes a connection failure for the connection view. An
// engine without a server has no port: there, "engine silent" means that the
// file is there but holds no database of the kind, or an encrypted one.
func transportFor(engineID string, err error) (api.Transport, string) {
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
		if engine, _ := m.EngineOf(engineID); engine.FileBased {
			return api.EngineSilent, fileNotDatabase(engine, modelErr.Message)
		}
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

// fileNotDatabase words "engine silent" for a file. The adapter's message
// already says it when it says "not a"; otherwise it follows the core's words.
func fileNotDatabase(engine m.EngineInfo, message string) string {
	words := "the file is not a " + engine.Name + " database, or it is encrypted"
	switch {
	case message == "":
		return words
	case strings.Contains(message, "not a "+engine.Name+" database"):
		return message
	}
	return words + ": " + message
}

// finishFlightLocked ends a flight, releases units beyond the memory limit and
// tells the window.
func (c *Core) finishFlightLocked(database *databaseState, inFlight *flight, decision verdict, reason string) {
	c.endFlightLocked(database, inFlight, decision, reason)
	if database == nil {
		return
	}
	// Eviction runs after the flight is gone, so the unit just published is a
	// candidate too (review 35).
	c.evictLocked()
	ref := inFlight.ticket.unit
	c.emitLocked(ref.profile, ref.database, keyPtr(ref))
}

// endFlightLocked takes a flight off its unit and wakes its waiters.
func (c *Core) endFlightLocked(database *databaseState, inFlight *flight, decision verdict, reason string) {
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
}
