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

// probe establishes readiness: ONLINE and a session in the database returned
// its own evidence, which matches what is remembered (section 6.1).
// force probes even when the server's list reports a state other than ONLINE;
// it is the user's retry. It reports whether its session ended, which the
// caller must follow up with the server (see afterSessionEnded).
func (c *Core) probe(ctx context.Context, profile *profileState, session uint64, databaseID m.DatabaseID, force bool) (sessionEnded bool) {
	c.mu.Lock()
	database, ok := profile.databases[databaseID]
	if !ok || profile.session != session || profile.conn == nil || database.known == nil || database.comparison.identity != api.Matching {
		c.mu.Unlock()
		return false
	}
	if !force && database.observed != nil && database.observed.State != "" && database.observed.State != "ONLINE" {
		c.mu.Unlock()
		return false
	}
	conn, ref, revision, principal := profile.conn, database.ref(profile.settings.ID), database.known.Revision, profile.principal()
	known := config.CloneEvidence(database.known.Evidence)
	database.probeSeq++
	seq := database.probeSeq
	c.mu.Unlock()

	callCtx, cancel := c.callCtx(ctx)
	stamp, err := conn.Probe(callCtx, ref)
	if err != nil {
		err = c.normalise(callCtx, err)
	}
	// Cut short by this side: nothing was learned about the database.
	abandoned := err != nil && errors.Is(ctx.Err(), context.Canceled)
	cancel()
	if abandoned {
		return false
	}

	c.mu.Lock()
	// Like gate rule 2: a probe that started earlier than one that already
	// finished changes nothing, success or failure (review 24).
	supersededByLaterProbe := seq < database.probeFinished
	if profile.session != session || profile.databases[databaseID] != database || database.knownRevision() != revision || profile.principal() != principal || supersededByLaterProbe {
		c.mu.Unlock()
		return false
	}
	database.probeFinished = seq
	var toClose m.Conn
	if err != nil {
		toClose = c.probeFailedLocked(profile, database, err)
	} else {
		c.probeAnsweredLocked(profile, database, ref, known, principal, stamp)
	}
	c.emitLocked(profile.settings.ID, database.id, nil)
	c.mu.Unlock()
	if toClose != nil {
		toClose.Close()
	}
	return endsOneSession(err)
}

// probeFailedLocked records a failed probe. Every outcome other than a lost
// connection leaves a stale reason on held units, which only a new read of
// each unit removes (review 25).
func (c *Core) probeFailedLocked(profile *profileState, database *databaseState, err error) m.Conn {
	var modelErr *m.Error
	if !errors.As(err, &modelErr) {
		modelErr = &m.Error{Kind: m.ErrOther, Message: unknownErrorText(err)}
	}
	switch {
	case endsOneSession(modelErr):
		c.sessionEndedLocked(profile, database, modelErr.Message)
	case connectionLost(modelErr.Kind):
		return c.loseConnectionLocked(profile, err)
	case modelErr.Kind == m.ErrNotReady:
		database.availability = api.AvailNotReady
		if database.engineState == "ONLINE" { // the server's list says so; the database does not open
			database.engineState = ""
		}
		database.availabilityMessage = modelErr.Message
		c.staleDBLocked(profile, database, "Not ready: "+modelErr.Message)
	case modelErr.Kind == m.ErrLockTimeout:
		database.availability = api.AvailBlocked
		database.availabilityMessage = "timed out waiting for a lock"
		if modelErr.Blocker != "" {
			database.availabilityMessage += "; blocked by session " + modelErr.Blocker
		}
		c.staleDBLocked(profile, database, "Catalog blocked: "+database.availabilityMessage)
	default:
		database.availability = api.AvailUnknown
		database.availabilityMessage = modelErr.Message
		c.staleDBLocked(profile, database, "Readiness could not be established: "+modelErr.Message)
	}
	return nil
}

// probeAnsweredLocked judges the evidence a session in the database returned.
// A different identity is recorded together with the evidence that showed it,
// so the window offers exactly what it describes (review 9).
func (c *Core) probeAnsweredLocked(profile *profileState, database *databaseState, ref m.DatabaseRef, known m.DatabaseEvidence, principal string, stamp m.Stamp) {
	evidence := config.CloneEvidence(stamp.Evidence)
	if evidence.ServerName == "" && profile.server != nil {
		evidence.ServerName = profile.server.ServerName
	}
	comparison := compareEvidence(&known, &evidence)
	answeredForAnotherName := evidence.Name != ref.Name
	if answeredForAnotherName {
		comparison = evidenceComparison{identity: api.Changed, diffs: comparison.diffs,
			reason: fmt.Sprintf("a session opened in %q reported %q; refresh the server to see which database it is", ref.Name, evidence.Name)}
	}
	switch {
	case comparison.identity != api.Matching:
		if !answeredForAnotherName && len(comparison.diffs) > 0 {
			comparison.reason = "a session opened in the database reported: " + strings.Join(comparison.diffs, "; ")
		}
		database.observed = &evidence
		database.comparison = comparison
		database.invalidateLocked()
		c.staleDBLocked(profile, database, identityWords(database))
	case stamp.Principal != principal:
		database.availability = api.AvailUnknown
		database.availabilityMessage = fmt.Sprintf("the session's principal %s differs from the connection's %s", stamp.Principal, principal)
		database.invalidateLocked()
		c.staleDBLocked(profile, database, "Readiness could not be established: "+database.availabilityMessage+".")
	case evidence.State != "ONLINE":
		database.availability = api.AvailNotReady
		database.engineState = evidence.State
		c.staleDBLocked(profile, database, "Not ready: "+evidence.State+".")
	default:
		database.availability = api.AvailOnline
		database.engineState = evidence.State
		database.availabilityMessage = ""
		coverage := stamp.Coverage
		if coverage == "" {
			coverage = m.CoverageUnproven
		}
		c.noteCoverageLocked(profile, database, coverage)
		database.coverage = coverage
	}
}

// probeEvidence opens a session in a database named by hand, which the login
// cannot list, to read its evidence.
func (c *Core) probeEvidence(ctx context.Context, profile *profileState, session uint64, databaseID m.DatabaseID) {
	c.mu.Lock()
	database, ok := profile.databases[databaseID]
	if !ok || profile.session != session || profile.conn == nil {
		c.mu.Unlock()
		return
	}
	conn, ref := profile.conn, database.ref(profile.settings.ID)
	c.mu.Unlock()
	callCtx, cancel := c.callCtx(ctx)
	stamp, err := conn.Probe(callCtx, ref)
	cancel()
	c.mu.Lock()
	defer c.mu.Unlock()
	if profile.session != session || profile.databases[databaseID] != database {
		return
	}
	if err != nil {
		database.observed = nil
		database.availabilityMessage = errorMessage(c.normalise(callCtx, err))
		c.recomputeIdentityLocked(profile, database)
		return
	}
	evidence := config.CloneEvidence(stamp.Evidence)
	if evidence.ServerName == "" && profile.server != nil {
		evidence.ServerName = profile.server.ServerName
	}
	// The server opened the database under the typed name, and the database
	// gives its name in other capitals. Its own spelling is the one every
	// later read is checked against (checkStamp), so the entry takes it.
	spelledOtherwise := evidence.Name != database.name && strings.EqualFold(evidence.Name, database.name)
	if spelledOtherwise && findEntry(profile, func(entry *databaseState) bool { return entry.name == evidence.Name }) == nil {
		database.name = evidence.Name
	}
	database.observed = &evidence
	c.recomputeIdentityLocked(profile, database)
	c.rememberLocked(profile)
	c.emitLocked(profile.settings.ID, database.id, nil)
}

// retryReadiness is the "retry" of rows 4 and 5: probe again before reading.
func (c *Core) retryReadiness(ctx context.Context, profile *profileState, database *databaseState) {
	c.mu.Lock()
	session := profile.session
	c.mu.Unlock()
	if sessionEnded := c.probe(ctx, profile, session, database.id, true); sessionEnded {
		c.afterSessionEnded(profile, session, database.id)
	}
}
