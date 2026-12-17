package core

import (
	"context"
	"errors"
	"fmt"

	"troth/internal/api"
	m "troth/internal/model"
)

// Connect opens the connection, reads the server unit and probes readiness.
func (c *Core) Connect(ctx context.Context, profileID m.ProfileID, password string) (api.ConnectionView, error) {
	if err := c.enter(); err != nil {
		return api.ConnectionView{}, err
	}
	defer c.leave()
	ctx, cancel := c.opCtx(ctx)
	defer cancel()

	c.mu.Lock()
	profile, err := c.profLocked(profileID)
	if err != nil {
		c.mu.Unlock()
		return api.ConnectionView{}, err
	}
	if _, err := validateHost(profile.settings.Host); err != nil {
		profile.message = err.Error()
		view := c.connectionViewLocked(profile)
		c.mu.Unlock()
		return view, err
	}
	c.mu.Unlock()

	profile.operationMu.Lock()
	defer profile.operationMu.Unlock()

	sessionPassword, askView, err := c.passwordFor(profile, password)
	if err != nil || sessionPassword == "" {
		return askView, err
	}

	conn, opened, err := c.openSession(ctx, profile, sessionPassword)
	if err == errProfileGone || err == ErrClosed {
		return api.ConnectionView{}, err
	}

	c.mu.Lock()
	// The opening is installed only if nothing replaced its session and the
	// profile still has the route it was opened with (review 1, 27).
	replaced := profile.session != opened.session || c.closed || c.profiles[profileID] != profile || !sameRoute(profile.settings, opened.settings)
	if replaced {
		c.mu.Unlock()
		if conn != nil {
			conn.Close()
		}
		c.mu.Lock()
		view := c.connectionViewLocked(profile)
		c.mu.Unlock()
		return view, nil
	}
	if err != nil {
		c.openFailedLocked(profile, err)
		view := c.connectionViewLocked(profile)
		c.mu.Unlock()
		return view, nil
	}
	if password != "" {
		profile.password = password
	}
	profile.conn = conn
	c.mu.Unlock()

	c.serverRead(ctx, profile, opened.session)

	c.mu.Lock()
	view := c.connectionViewLocked(profile)
	c.mu.Unlock()
	return view, nil
}

// openedSession is the session an opening belongs to and the settings it
// was opened with.
type openedSession struct {
	session  uint64
	settings m.Profile
}

// openSession ends the current session, marks the profile connecting and
// opens the new connection under its own session number. It fails with
// errProfileGone or ErrClosed, before any I/O, when the profile is no longer
// there to open.
func (c *Core) openSession(ctx context.Context, profile *profileState, password string) (m.Conn, openedSession, error) {
	c.mu.Lock()
	if err := c.stillCurrentLocked(profile); err != nil {
		c.mu.Unlock()
		return nil, openedSession{}, err
	}
	previous := c.disconnectLocked(profile, "reconnecting")
	profile.transport = api.Connecting
	profile.message = ""
	profile.refusedCert = ""
	profile.since = c.clock.Now()
	profile.needsPassword = false
	opened := openedSession{session: profile.session, settings: profile.settings}
	c.mu.Unlock()
	if previous != nil {
		previous.Close()
	}

	openCtx, cancelOpen := context.WithTimeout(ctx, c.limits.OpenTimeout)
	defer cancelOpen()
	conn, err := c.adapter.Open(openCtx, opened.settings, password)
	if err != nil {
		err = c.normalise(openCtx, err)
	}
	return conn, opened, err
}

// passwordFor finds the password to open with: the one typed now, the one
// kept for this session, or the stored one. When there is none it returns ""
// and the connection view that asks for one.
func (c *Core) passwordFor(profile *profileState, typed string) (string, api.ConnectionView, error) {
	c.mu.Lock()
	if err := c.stillCurrentLocked(profile); err != nil {
		c.mu.Unlock()
		return "", api.ConnectionView{}, err
	}
	password := typed
	if password == "" {
		password = profile.password
	}
	profileID := profile.settings.ID
	c.mu.Unlock()
	if password != "" {
		return password, api.ConnectionView{}, nil
	}

	stored, found, err := c.creds.Get(profileID)
	if err == nil && found {
		return stored, api.ConnectionView{}, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	profile.needsPassword = true
	if err != nil {
		profile.message = "the credential store is not available; enter the password for this session"
	} else {
		profile.message = "a password is needed"
	}
	return "", c.connectionViewLocked(profile), nil
}

// openFailedLocked records why the connection could not be opened. A refused
// login forgets the session password, so the next attempt asks again.
func (c *Core) openFailedLocked(profile *profileState, err error) {
	profile.transport, profile.message = transportFor(err)
	profile.noteRefusedCertificateLocked(err)
	profile.since = c.clock.Now()
	var modelErr *m.Error
	if errors.As(err, &modelErr) && modelErr.Kind == m.ErrLoginRefused {
		profile.password = ""
		profile.needsPassword = true
	}
	c.emitLocked(profile.settings.ID, "", nil)
}

// Disconnect closes the connection. Held units stay, marked stale.
func (c *Core) Disconnect(ctx context.Context, profileID m.ProfileID) error {
	if err := c.enter(); err != nil {
		return err
	}
	defer c.leave()
	c.mu.Lock()
	profile, err := c.profLocked(profileID)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	toClose := c.disconnectLocked(profile, "disconnected by the user")
	c.mu.Unlock()
	if toClose != nil {
		toClose.Close()
	}
	return nil
}

// disconnectLocked ends the session and returns its connection for the
// caller to close outside the lock. Advancing the session number makes every
// read captured under it discard its result (gate rule 1).
func (c *Core) disconnectLocked(profile *profileState, why string) m.Conn {
	conn := profile.conn
	profile.conn = nil
	profile.session++
	if profile.transport != api.Disconnected {
		profile.since = c.clock.Now()
	}
	profile.transport = api.Disconnected
	profile.message = why
	for _, database := range profile.databases {
		database.availability = api.AvailUnknown
	}
	if conn != nil {
		c.staleProfileLocked(profile, fmt.Sprintf("Disconnected at %s: %s.", timeText(profile.since), why))
	}
	c.emitLocked(profile.settings.ID, "", nil)
	return conn
}

// RefreshServer reads the server unit again on the open connection.
func (c *Core) RefreshServer(ctx context.Context, profileID m.ProfileID) (api.ConnectionView, error) {
	if err := c.enter(); err != nil {
		return api.ConnectionView{}, err
	}
	defer c.leave()
	ctx, cancel := c.opCtx(ctx)
	defer cancel()
	c.mu.Lock()
	profile, err := c.profLocked(profileID)
	if err != nil {
		c.mu.Unlock()
		return api.ConnectionView{}, err
	}
	c.mu.Unlock()
	profile.operationMu.Lock()
	defer profile.operationMu.Unlock()
	c.mu.Lock()
	if err := c.stillCurrentLocked(profile); err != nil {
		c.mu.Unlock()
		return api.ConnectionView{}, err
	}
	connected := profile.conn != nil && profile.transport == api.Connected
	if !connected {
		view := c.connectionViewLocked(profile)
		c.mu.Unlock()
		return view, nil
	}
	session := profile.session
	c.mu.Unlock()
	c.serverRead(ctx, profile, session)
	c.mu.Lock()
	view := c.connectionViewLocked(profile)
	c.mu.Unlock()
	return view, nil
}

// serverRead reads the server unit, updates the registry and probes every
// approved, matching database.
func (c *Core) serverRead(ctx context.Context, profile *profileState, session uint64) {
	unlisted, answered := c.serverUnit(ctx, profile, session)
	if !answered {
		return
	}
	// Databases named by hand that the login could not list: their evidence
	// comes from a session opened in them.
	for _, databaseID := range unlisted {
		c.probeEvidence(ctx, profile, session, databaseID)
	}
	if aSessionEnded := c.probeAll(ctx, profile, session); aSessionEnded {
		c.serverUnit(ctx, profile, session)
	}
}

// afterSessionEnded finds out what a session that ended in one database says
// about the rest. The session alone proves nothing: the server may have closed
// it for that database only. So the server is asked again. If it does not
// answer, the connection is lost; if it does, only this database is probed.
// A caller that gives up does not end the check, or giving up would look like
// a lost connection.
func (c *Core) afterSessionEnded(profile *profileState, session uint64, databaseID m.DatabaseID) {
	ctx, cancel := c.opCtx(context.Background())
	defer cancel()
	if _, answered := c.serverUnit(ctx, profile, session); answered {
		c.probe(ctx, profile, session, databaseID, true)
	}
}

// serverUnit reads the server unit and updates the registry. It returns the
// databases named by hand that the server did not list, and whether the server
// answered in this session. Results from a replaced session change nothing.
func (c *Core) serverUnit(ctx context.Context, profile *profileState, session uint64) (unlisted []m.DatabaseID, answered bool) {
	c.mu.Lock()
	conn := profile.conn
	if profile.session != session || conn == nil {
		c.mu.Unlock()
		return nil, false
	}
	profile.serverSeq++
	seq := profile.serverSeq
	c.mu.Unlock()

	callCtx, cancel := c.callCtx(ctx)
	info, observations, err := conn.Server(callCtx)
	if err != nil {
		err = c.normalise(callCtx, err)
	}
	cancel()

	c.mu.Lock()
	// Like gate rule 2: a server read that started earlier than one that
	// already finished changes nothing (review 24).
	supersededByLaterRead := seq < profile.serverFinished
	if profile.session != session || supersededByLaterRead {
		c.mu.Unlock()
		return nil, false
	}
	profile.serverFinished = seq
	if err != nil {
		toClose := c.loseConnectionLocked(profile, err)
		c.mu.Unlock()
		if toClose != nil {
			toClose.Close()
		}
		return nil, false
	}
	defer c.mu.Unlock()
	c.acceptServerInfoLocked(profile, info)
	if problem := duplicateObservation(observations); problem != "" {
		// Review 44: a list that names a database twice is not used at all.
		profile.listProblem = problem
		c.emitLocked(profile.settings.ID, "", nil)
		return nil, true
	}
	profile.listProblem = ""
	unlisted = c.updateRegistryLocked(profile, observations, info.ServerName)
	c.emitLocked(profile.settings.ID, "", nil)
	return unlisted, true
}

// acceptServerInfoLocked records what the server said about itself and
// reacts to a changed certificate or principal.
func (c *Core) acceptServerInfoLocked(profile *profileState, info m.ServerInfo) {
	previousPrincipal := profile.principal()
	previousCertProblem := profile.certProblem
	profile.server = &info
	if profile.transport != api.Connected {
		profile.since = c.clock.Now()
	}
	profile.transport = api.Connected
	profile.message = ""

	profile.certProblem = pinnedCertProblem(profile.settings, info.CertSHA256)
	newCertProblem := profile.certProblem != "" && profile.certProblem != previousCertProblem
	if newCertProblem {
		for _, database := range profile.databases {
			database.invalidateLocked()
		}
	}

	profile.principalNote = ""
	if profile.settings.Principal != "" && info.Principal != profile.settings.Principal {
		profile.principalNote = fmt.Sprintf("connected as %s; approvals were made as %s; visibility is probed again", info.Principal, profile.settings.Principal)
	}
	principalChanged := previousPrincipal != "" && previousPrincipal != info.Principal
	if principalChanged {
		// What was visible to the old principal says nothing about the new
		// one: everything held must be read again before it is current (review 2).
		why := fmt.Sprintf("The login's principal changed from %s to %s; this was read under the old principal.", previousPrincipal, info.Principal)
		for _, database := range profile.databases {
			database.coverage = m.CoverageUnproven
			database.invalidateLocked()
			c.staleDBLocked(profile, database, why)
		}
	}
}

// pinnedCertProblem says why a remembered certificate no longer matches, or
// "" when none is remembered or it matches (section 3.1).
func pinnedCertProblem(settings m.Profile, certificate string) string {
	pinned := settings.TLSPolicy == m.TLSPinFirstUse && settings.PinnedCert != ""
	if !pinned || certificate == settings.PinnedCert {
		return ""
	}
	if certificate == "" {
		certificate = "not reported"
	}
	return fmt.Sprintf("the server's certificate changed (remembered %s, now %s); review before use", short(settings.PinnedCert), short(certificate))
}

// duplicateObservation says why a server list cannot be used, or "" when
// every name and every GUID appears once.
func duplicateObservation(observations []m.DatabaseEvidence) string {
	names := map[string]bool{}
	guids := map[string]bool{}
	for _, evidence := range observations {
		if names[evidence.Name] {
			return fmt.Sprintf("the server list named database %q twice, so it was not used", evidence.Name)
		}
		names[evidence.Name] = true
		if evidence.GUID != nil {
			if guids[*evidence.GUID] {
				return fmt.Sprintf("the server list gave GUID %s to two databases, so it was not used", short(*evidence.GUID))
			}
			guids[*evidence.GUID] = true
		}
	}
	return ""
}
