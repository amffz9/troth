// Connection methods of api.Core: list, save, delete, connect, disconnect,
// re-read the server, and the refresh on window focus.

package fakecore

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"troth/internal/api"
	m "troth/internal/model"
)

func (f *Fake) Connections(ctx context.Context) []api.ConnectionView {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]api.ConnectionView, 0, len(f.conns))
	for _, c := range f.conns {
		out = append(out, f.connView(c))
	}
	return out
}

// Engines lists the engines of the model, as the real core does.
func (f *Fake) Engines(ctx context.Context) []m.EngineInfo { return m.Engines() }

func (f *Fake) SaveConnection(ctx context.Context, input api.ProfileInput) (api.ConnectionView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	profile := input.Profile
	profile.Label = strings.TrimSpace(profile.Label)
	profile.Host = strings.TrimSpace(profile.Host)
	engine, known := m.EngineOf(profile.Engine)
	switch {
	case profile.Label == "":
		return api.ConnectionView{}, errors.New("A label is required.")
	case profile.Colour == "" || profile.Glyph == "":
		return api.ConnectionView{}, errors.New("A colour and a glyph are required.")
	case !known:
		return api.ConnectionView{}, fmt.Errorf("The engine %q is not known to this version.", profile.Engine)
	case profile.IdleMinutes < 0 || profile.IdleMinutes > m.MaxIdleMinutes:
		return api.ConnectionView{}, fmt.Errorf("The idle time must be between 1 and %d minutes, or empty to stay connected.", m.MaxIdleMinutes)
	case engine.FileBased:
		file, err := fileOf(profile.File)
		if err != nil {
			return api.ConnectionView{}, err
		}
		profile.File, profile.Host, profile.Port, profile.User, profile.TLSName, profile.TLSPolicy = file, "", 0, "", "", ""
	case strings.EqualFold(profile.Host, "localhost"):
		return api.ConnectionView{}, errors.New("\"localhost\" is refused, because a listener on the other address family can answer it. Use 127.0.0.1.")
	case profile.Host == "":
		return api.ConnectionView{}, errors.New("An address is required.")
	case profile.Port < 1 || profile.Port > 65535:
		return api.ConnectionView{}, errors.New("The port must be between 1 and 65535.")
	case profile.User == "" && !profile.WindowsAuth:
		return api.ConnectionView{}, errors.New("A login is required.")
	}
	profile.Engine = engine.ID
	if profile.WindowsAuth {
		if engine.ID != m.EngineSQLServer {
			return api.ConnectionView{}, errors.New("Windows authentication requires SQL Server.")
		}
		profile.User, input.Password, input.SavePassword = "", "", false
	}
	if profile.TLSPolicy == "" && !engine.FileBased {
		profile.TLSPolicy = m.TLSPinFirstUse
	}
	if profile.ID != "" {
		conn, err := f.conn(profile.ID)
		if err != nil {
			return api.ConnectionView{}, err
		}
		routeChanged := !sameRoute(conn.profile, profile)
		otherAccount := profile.Engine != conn.profile.Engine || profile.Host != conn.profile.Host ||
			profile.User != conn.profile.User || profile.WindowsAuth != conn.profile.WindowsAuth
		switch {
		case input.RemoveStoredPassword:
			conn.savedPassword = false
			conn.needsPassword = input.Password == ""
		case input.Password != "":
			conn.savedPassword = input.SavePassword
		case otherAccount:
			conn.savedPassword = false
			conn.needsPassword = true
		}
		conn.profile = profile
		conn.needsPassword = conn.needsPassword && !engine.FileBased && !profile.WindowsAuth
		if routeChanged && (conn.transport == api.Connected || conn.transport == api.Connecting) {
			f.disconnect(conn, "the connection settings changed")
		}
		f.emit(api.Event{Profile: profile.ID})
		return f.connView(conn), nil
	}
	f.nextID++
	profile.ID = m.ProfileID(fmt.Sprintf("profile-new-%d", f.nextID))
	conn := &fakeConnection{profile: profile, transport: api.Disconnected, since: f.now(), needsPassword: !engine.FileBased && !profile.WindowsAuth,
		savedPassword: input.SavePassword && !input.RemoveStoredPassword && !engine.FileBased && input.Password != "", onConnect: connectNewProfile}
	f.conns = append(f.conns, conn)
	f.emit(api.Event{Profile: profile.ID})
	return f.connView(conn), nil
}

// fileOf checks the path of a file-based connection as the real core does:
// it must be whole.
func fileOf(typed string) (string, error) {
	file := strings.TrimSpace(typed)
	switch {
	case file == "":
		return "", errors.New("A file is required.")
	case !filepath.IsAbs(file) && !strings.HasPrefix(file, "/") && !isDrivePath(file):
		return "", errors.New("Give the whole path of the file, from the drive or the root folder.")
	}
	return file, nil
}

// isDrivePath accepts a Windows path such as C:\data\shop.db on every system,
// so that the demo answers alike everywhere.
func isDrivePath(file string) bool {
	return len(file) > 2 && file[1] == ':' && (file[2] == '\\' || file[2] == '/')
}

// sameRoute reports whether two profiles reach the same server in the same way.
func sameRoute(a, b m.Profile) bool {
	return a.Engine == b.Engine && a.File == b.File && a.Host == b.Host && a.Port == b.Port && a.WindowsAuth == b.WindowsAuth && a.User == b.User && a.TLSName == b.TLSName && a.TLSPolicy == b.TLSPolicy
}

func (f *Fake) DeleteConnection(ctx context.Context, id m.ProfileID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, conn := range f.conns {
		if conn.profile.ID == id {
			f.conns = append(f.conns[:i], f.conns[i+1:]...)
			f.emit(api.Event{Profile: id})
			return nil
		}
	}
	return errors.New("no such connection")
}

// ConnectAtStart connects nothing: the demo's connections are there from the
// start. It counts those.
func (f *Fake) ConnectAtStart(context.Context) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	connected := 0
	for _, conn := range f.conns {
		if conn.transport == api.Connected {
			connected++
		}
	}
	return connected
}

// Connect asks for a password when none is saved, shows the connection as
// connecting for a moment, then runs the connection's scripted outcome. The
// names of its databases are there at once; the real core loads them after it.
func (f *Fake) Connect(ctx context.Context, id m.ProfileID, password string) (api.ConnectionView, error) {
	f.mu.Lock()
	conn, err := f.conn(id)
	if err != nil {
		f.mu.Unlock()
		return api.ConnectionView{}, err
	}
	if conn.needsPassword && !conn.savedPassword && password == "" {
		view := f.connView(conn)
		f.mu.Unlock()
		return view, errors.New("A password is needed for this session.")
	}
	conn.transport, conn.since, conn.message = api.Connecting, f.now(), ""
	conn.session++
	session := conn.session
	f.emit(api.Event{Profile: id})
	f.mu.Unlock()

	f.sleep(ctx, 2)

	f.mu.Lock()
	defer f.mu.Unlock()
	if conn.session != session {
		return f.connView(conn), nil // disconnected or connected anew meanwhile
	}
	if conn.onConnect != nil {
		conn.onConnect(f, conn, password)
	} else {
		conn.transport, conn.since = api.Connected, f.now()
	}
	if conn.transport == api.Connected {
		for _, db := range conn.dbs {
			if conn.profile.LoadsAutomatically(db.name) && db.identity == api.Matching && db.availability == api.AvailOnline {
				f.readNames(db)
			}
		}
	}
	f.emit(api.Event{Profile: id})
	return f.connView(conn), nil
}

// Disconnect ends the session. Reads in progress publish nothing, and what is
// held becomes stale and stays so after connecting again, until it is read
// again (design §5.4).
func (f *Fake) Disconnect(ctx context.Context, id m.ProfileID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	conn, err := f.conn(id)
	if err != nil {
		return err
	}
	f.disconnect(conn, "")
	f.emit(api.Event{Profile: id})
	return nil
}

// disconnect ends the session of a connection, also one still being opened.
func (f *Fake) disconnect(conn *fakeConnection, message string) {
	conn.session++
	conn.transport, conn.since, conn.message = api.Disconnected, f.now(), message
	for _, ended := range f.Engine.ConnectionEnded(conn.profile.ID) {
		f.emit(api.Event{Profile: conn.profile.ID, Query: ended})
	}
	for _, db := range conn.dbs {
		db.endSession()
	}
}

// endSession cancels the reads in progress and marks what is held stale.
func (d *fakeDatabase) endSession() {
	const reason = "Disconnected since this was read. Read it again to know."
	d.cancelRead()
	if d.loaded && d.names.State == api.UnitRead {
		d.names = api.Unit{State: api.UnitStale, Mark: staleSince(d.names.Mark, reason)}
	}
	for _, object := range d.objects {
		object.cancelRead()
		if object.state == api.UnitRead {
			object.state, object.mark = api.UnitStale, staleSince(object.mark, reason)
		}
		if object.source != nil {
			object.source = &api.Unit{State: api.UnitStale, Mark: staleSince(object.source.Mark, reason)}
		}
	}
}

// staleSince keeps the time of the read and replaces the mark.
func staleSince(mark api.Mark, reason string) api.Mark {
	return api.Mark{Kind: api.MarkStale, At: mark.At, Reasons: []string{reason}}
}

func (f *Fake) RefreshServer(ctx context.Context, id m.ProfileID) (api.ConnectionView, error) {
	f.mu.Lock()
	conn, err := f.conn(id)
	f.mu.Unlock()
	if err != nil {
		return api.ConnectionView{}, err
	}
	f.sleep(ctx, 1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if conn.transport == api.Connected {
		conn.message = "" // the server unit is re-read; nothing else changes in the demo
	}
	f.emit(api.Event{Profile: id})
	return f.connView(conn), nil
}

// AcceptCertificate remembers the certificate the server presented, if it is
// the one the user was shown. It does not connect and accepts no database.
func (f *Fake) AcceptCertificate(ctx context.Context, id m.ProfileID, presented string) (api.ConnectionView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	conn, err := f.conn(id)
	if err != nil {
		return api.ConnectionView{}, err
	}
	if presented == "" || presented != conn.refusedCert {
		return f.connView(conn), errors.New("the certificate changed since it was shown; connect again and review it")
	}
	conn.profile.PinnedCert, conn.refusedCert = presented, ""
	conn.transport, conn.since = api.Disconnected, f.now()
	conn.message = "the new certificate was accepted; connect to check the databases behind it"
	f.emit(api.Event{Profile: id})
	return f.connView(conn), nil
}

// FocusGained re-reads loaded names when the window gains focus, but only for
// dev and staging databases (design §5.4: live and unset are never refreshed
// automatically).
func (f *Fake) FocusGained(ctx context.Context) {
	// The demo refreshes only names that are already loaded and online, where
	// the connection asks for it.
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, conn := range f.conns {
		for _, db := range conn.dbs {
			if !conn.profile.RefreshesOnFocus(db.name) {
				continue
			}
			if db.loaded && conn.transport == api.Connected && db.identity == api.Matching && db.availability == api.AvailOnline && db.names.State == api.UnitRead {
				at := f.now()
				db.names.Mark = namesMark(db, at)
				f.emit(api.Event{Profile: conn.profile.ID, Database: db.id})
			}
		}
	}
}

// connectNewProfile is the outcome for connections saved in the demo: they
// connect, with no databases.
func connectNewProfile(f *Fake, c *fakeConnection, _ string) {
	if c.profile.File != "" {
		c.transport, c.since, c.message = api.Unreachable, f.now(), "The file "+c.profile.File+" was not found. This demo has no files."
		return
	}
	c.transport, c.since, c.message = api.Unreachable, f.now(), "Connection refused by "+c.profile.Host+":"+fmt.Sprint(c.profile.Port)+". This demo has no server there."
}

// connectRestarted is restarted-dev's outcome: a container that was started
// again. It is refused until its new certificate is accepted. Then its
// databases are compared with what is remembered: Tickets is the same,
// and Metrics was made anew.
func connectRestarted(fake *Fake, conn *fakeConnection, _ string) {
	if conn.profile.PinnedCert != restartedCert {
		conn.transport, conn.since, conn.refusedCert = api.CertificateRefused, fake.now(), restartedCert
		conn.message = "The server's certificate is not the one remembered. No login was sent."
		return
	}
	conn.transport, conn.since, conn.message = api.Connected, fake.now(), ""
	conn.server = &m.ServerInfo{ServerName: "c41d9e7702ab", Version: "16.00.4165", Edition: "Developer Edition (64-bit)", Principal: "sa", IsSysadmin: true,
		PeerAddress: "127.0.0.1:1470", TLSState: "Encrypted. Certificate remembered on first use; it matches.", CertSHA256: restartedCert, CanListAll: true}
	if metrics, err := conn.db("p-restarted/metrics"); err == nil && metrics.identity == api.Matching {
		metrics.identity = api.Changed
		metrics.observed = evidenceOf("Metrics", "c0de0000-0000-4f00-9a1b-00000000f002", "2026-12-16T13:20:11.000", "ONLINE", "c41d9e7702ab")
		metrics.differences = []string{"GUID c0de0000… (new), created 2026-12-16T13:20:11.000"}
	}
}

// connectStaging is staging-copy's outcome, the keyboard walk-through of
// row U2: the password "wrong" is refused; any other connects and finds two
// new databases.
func connectStaging(fake *Fake, conn *fakeConnection, password string) {
	if password == "wrong" {
		conn.transport, conn.since, conn.message = api.LoginRefused, fake.now(), "Login refused by the server. The server did not say why."
		return
	}
	conn.transport, conn.since, conn.message = api.Connected, fake.now(), ""
	conn.server = &m.ServerInfo{ServerName: "stg-sql-7", Version: "16.00.4165", Edition: "Developer Edition (64-bit)", Principal: "sa", IsSysadmin: true,
		PeerAddress: "127.0.0.1:1450", TLSState: "Encrypted. Certificate remembered on first use; it matches.", CanListAll: true}
	if len(conn.dbs) > 0 {
		return
	}
	for _, name := range []string{"Crm", "Ops"} {
		db := conn.addDB(strings.ToLower(name), name, m.CoverageFull, fake.now())
		db.observed.CreateDate = "2026-12-16T12:01:09.553"
		db.generate = smallTenant
	}
}
