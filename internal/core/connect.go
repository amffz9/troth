package core

import (
	"context"
	"errors"
	"fmt"

	"troth/internal/api"
	m "troth/internal/model"
)

// Connect opens the connection and reads the server unit. The databases are
// then checked and loaded in the background (open.go).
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
	engine, _ := m.EngineOf(profile.settings.Engine)
	if _, err := validateHost(profile.settings.Host); err != nil && !engine.FileBased {
		profile.message = err.Error()
		view := c.connectionViewLocked(profile)
		c.mu.Unlock()
		return view, err
	}
	account := accountOf(profile.settings) // what the typed password is meant for
	c.mu.Unlock()

	profile.operationMu.Lock()
	defer profile.operationMu.Unlock()

	// Files and Windows integrated authentication do not use stored passwords.
	sessionPassword := ""
	if !engine.FileBased && !account.windowsAuth {
		var askView api.ConnectionView
		sessionPassword, askView, err = c.passwordFor(profile, account, password)
		if err != nil || sessionPassword == "" {
			return askView, err
		}
	}

	conn, opened, err := c.openSession(ctx, profile, account, sessionPassword)
	if err == errProfileGone || err == ErrClosed || err == errAccountChanged {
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
	if password != "" && !account.windowsAuth {
		profile.password = password
	}
	profile.conn = conn
	c.mu.Unlock()

	c.readServerAndOpen(ctx, profile, opened.session)

	c.mu.Lock()
	view := c.connectionViewLocked(profile)
	c.mu.Unlock()
	return view, nil
}

// ConnectAtStart connects what the user chose to have connected when Troth
// starts, each in the background. One that needs a password which is not saved
// stays as it is, and says so as when the user connects.
func (c *Core) ConnectAtStart(context.Context) int {
	c.mu.Lock()
	var chosen []m.ProfileID
	for id, profile := range c.profiles {
		if profile.settings.ConnectAtStart {
			chosen = append(chosen, id)
		}
	}
	c.mu.Unlock()
	for _, id := range chosen {
		go func() { _, _ = c.Connect(c.root, id, "") }() // the outcome is in its view
	}
	return len(chosen)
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
// there to open, and with errAccountChanged when the password is not for the
// host and login the profile has now.
func (c *Core) openSession(ctx context.Context, profile *profileState, passwordIsFor account, password string) (m.Conn, openedSession, error) {
	c.mu.Lock()
	if err := c.stillCurrentLocked(profile); err != nil {
		c.mu.Unlock()
		return nil, openedSession{}, err
	}
	if accountOf(profile.settings) != passwordIsFor {
		c.mu.Unlock()
		return nil, openedSession{}, errAccountChanged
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

// openFailedLocked records why the connection could not be opened. A refused
// login forgets the session password, so the next attempt asks again.
func (c *Core) openFailedLocked(profile *profileState, err error) {
	profile.transport, profile.message = transportFor(profile.settings.Engine, err)
	profile.noteRefusedCertificateLocked(err)
	profile.since = c.clock.Now()
	var modelErr *m.Error
	if errors.As(err, &modelErr) && modelErr.Kind == m.ErrLoginRefused {
		profile.password = ""
		profile.needsPassword = !profile.settings.WindowsAuth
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
	c.queriesEndedLocked(profile)
	c.emitLocked(profile.settings.ID, "", nil)
	return conn
}

// RefreshServer reads the server unit again on the open connection.
func (c *Core) RefreshServer(ctx context.Context, profileID m.ProfileID) (api.ConnectionView, error) {
	c.touch(profileID)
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
	c.readServerAndOpen(ctx, profile, session)
	c.mu.Lock()
	view := c.connectionViewLocked(profile)
	c.mu.Unlock()
	return view, nil
}

// readServerAndOpen reads the server unit and, if the server answered, starts
// checking and loading its databases.
func (c *Core) readServerAndOpen(ctx context.Context, profile *profileState, session uint64) {
	if !c.serverUnit(ctx, profile, session) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if profile.session == session {
		c.openAllLocked(profile)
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
	if answered := c.serverUnit(ctx, profile, session); answered {
		c.probe(ctx, profile, session, databaseID, true)
	}
}

// serverUnit reads the server unit and updates the registry. It returns
// whether the server answered in this session. Results from a replaced session
// change nothing.
func (c *Core) serverUnit(ctx context.Context, profile *profileState, session uint64) (answered bool) {
	c.mu.Lock()
	conn := profile.conn
	if profile.session != session || conn == nil {
		c.mu.Unlock()
		return false
	}
	profile.serverSeq++
	seq, settings := profile.serverSeq, profile.settings
	c.mu.Unlock()

	callCtx, cancel := c.callCtx(ctx)
	info, observations, err := conn.Server(callCtx)
	if err != nil {
		err = c.normalise(callCtx, err)
	} else {
		err = pinnedCertProblem(settings, info.CertSHA256)
	}
	// The caller gave up, or the program is closing: the read was cut short
	// by this side, which says nothing about the server.
	abandoned := err != nil && errors.Is(ctx.Err(), context.Canceled)
	cancel()

	c.mu.Lock()
	// Like gate rule 2: a server read that started earlier than one that
	// already finished changes nothing (review 24).
	supersededByLaterRead := seq < profile.serverFinished
	if profile.session != session || supersededByLaterRead {
		c.mu.Unlock()
		return false
	}
	if abandoned && profile.transport == api.Connected {
		c.mu.Unlock()
		return false // a connection that worked is left as it was
	}
	profile.serverFinished = seq
	if err != nil && profile.transport == api.Connected && serverRefusedOnlyTheRead(err) {
		// The server answered, with an error about this one read. That says
		// nothing against the connection, whose databases stay as they are.
		profile.listProblem = "The server's list of databases could not be read again: " + errorMessage(err)
		c.emitLocked(profile.settings.ID, "", nil)
		c.mu.Unlock()
		return true
	}
	if err != nil {
		toClose := c.loseConnectionLocked(profile, err)
		c.mu.Unlock()
		if toClose != nil {
			toClose.Close()
		}
		return false
	}
	defer c.mu.Unlock()
	c.acceptServerInfoLocked(profile, info)
	if problem := duplicateObservation(observations); problem != "" {
		// Review 44: a list that names a database twice is not used at all.
		profile.listProblem = problem
		c.emitLocked(profile.settings.ID, "", nil)
		return true
	}
	profile.listProblem = ""
	c.updateRegistryLocked(profile, observations, info.ServerName)
	c.emitLocked(profile.settings.ID, "", nil)
	return true
}

// serverRefusedOnlyTheRead reports an error that the server itself gave for
// the read of its list: it has a number or a code of the engine, or is one of
// the kinds that only an answering server causes. A deadline, a cancelled
// call and a changed certificate are not among them.
func serverRefusedOnlyTheRead(err error) bool {
	var modelErr *m.Error
	if !errors.As(err, &modelErr) {
		return false
	}
	switch modelErr.Kind {
	case m.ErrLockTimeout, m.ErrInvalidRead, m.ErrNotFound:
		return true
	case m.ErrOther:
		return modelErr.Code != 0 || modelErr.State != ""
	}
	return false
}

// acceptServerInfoLocked records what the server said about itself and
// reacts to a changed principal.
func (c *Core) acceptServerInfoLocked(profile *profileState, info m.ServerInfo) {
	previousPrincipal := profile.principal()
	profile.server = &info
	if profile.transport != api.Connected {
		profile.since = c.clock.Now()
	}
	profile.transport = api.Connected
	profile.message = ""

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

// pinnedCertProblem returns an error when the session saw another certificate
// than the remembered one (section 3.1). The adapter refuses such a server
// before the login is sent; this makes sure of it.
func pinnedCertProblem(settings m.Profile, certificate string) error {
	pinned := settings.TLSPolicy == m.TLSPinFirstUse && settings.PinnedCert != ""
	if !pinned || certificate == settings.PinnedCert {
		return nil
	}
	return &m.Error{Kind: m.ErrTLS, PresentedCert: certificate,
		Message: fmt.Sprintf("the server's certificate changed (remembered %s, now %s)", short(settings.PinnedCert), short(orNone(certificate)))}
}

// duplicateObservation says why a server list cannot be used, or "" when every
// name appears once. Two databases may share a GUID: copying a database's files
// and attaching them does that.
func duplicateObservation(observations []m.DatabaseEvidence) string {
	names := map[string]bool{}
	for _, evidence := range observations {
		if names[evidence.Name] {
			return fmt.Sprintf("the server list named database %q twice, so it was not used", evidence.Name)
		}
		names[evidence.Name] = true
	}
	return ""
}
