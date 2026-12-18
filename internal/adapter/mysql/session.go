package mysql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"strings"
	"time"

	mysqldrv "github.com/go-sql-driver/mysql"

	"troth/internal/model"
)

// Sessions (§8). On MySQL and MariaDB one login can read every database, so
// the catalog sessions are one small pool per Conn, logged in without a
// database and shared by all reads (Options.PoolSize). Every statement names
// the database it reads, and every row it returns names the database it
// belongs to, which the decoders check (read.go). Idle sessions are released
// after Options.CatalogIdleTimeout. A query tab has a login of its own
// (query.go), which never reads structure.

// discardLogger keeps the driver quiet. Its messages can hold the server's
// text, which is never logged (§8).
type discardLogger struct{}

func (discardLogger) Print(...any) {}

// programName is sent as a connection attribute, so that a server's process
// list says which program a session belongs to.
const programName = "troth"

// driverConfig builds the driver settings for logins to database ("" for
// none). It is never turned into a DSN, so the password appears in no text
// that an error could echo. The TLS configuration and the dial function are
// set for each login (transport.go).
//
// Settings that are not left to the driver's defaults:
//   - cleartext and old-password authentication are off, and without TLS the
//     server's RSA key is never asked for (plainkey.go): someone posing as the
//     server cannot read the password. Over TLS caching_sha2_password sends
//     it inside the encryption, so under trust-unverified whoever holds the
//     accepted certificate can read it;
//   - LOCAL INFILE: no file is ever allowed (AllowAllFiles off, and the
//     adapter registers none), so a server that asks for a local file gets
//     none;
//   - a server without TLS is accepted only under trust-unverified (tls.go);
//   - several statements per call only on catalog sessions, whose statements
//     are this adapter's own; query sessions send one statement per call
//     (query.go);
//   - values stay text: no time parsing.
func (c *conn) driverConfig(database string, catalog bool) *mysqldrv.Config {
	config := mysqldrv.NewConfig()
	config.Net = "tcp"
	config.Addr = c.transport.address()
	config.User = c.profile.User
	config.Passwd = c.password
	config.DBName = database
	config.Timeout = c.opts.DialTimeout
	config.AllowCleartextPasswords = false
	config.AllowOldPasswords = false
	config.AllowAllFiles = false
	config.AllowFallbackToPlaintext = c.transport.policy.allowsPlaintext()
	if config.AllowFallbackToPlaintext {
		if registerUnreadableKey() == nil {
			config.ServerPubKey = unreadableKeyName
		} else {
			config.AllowFallbackToPlaintext = false // no key: no login without TLS
		}
	}
	config.ParseTime = false
	config.MultiStatements = catalog
	config.InterpolateParams = catalog
	config.ConnectionAttributes = "program_name:" + programName
	config.Logger = discardLogger{}
	return config
}

// newPool prepares logins to database over the connection's transport. It
// does no I/O.
func (c *conn) newPool(database string, catalog bool) *sql.DB {
	return sql.OpenDB(&connector{transport: c.transport, config: c.driverConfig(database, catalog), loginTimeout: c.opts.CallTimeout})
}

func (o Options) configureCatalogPool(pool *sql.DB) {
	pool.SetMaxOpenConns(o.PoolSize)
	pool.SetMaxIdleConns(o.PoolSize)
	pool.SetConnMaxIdleTime(o.CatalogIdleTimeout)
}

// checkout reports reuse so only an idle session needs the shorter deadline.
func (c *conn) checkout(ctx context.Context, pool *sql.DB) (*sql.Conn, bool, error) {
	if c.isClosed() {
		return nil, false, errConnectionClosed
	}
	slot := &attemptSlot{}
	session, err := pool.Conn(context.WithValue(ctx, attemptSlotKey{}, slot))
	if err != nil {
		return nil, false, classify(ctx, err, phaseConnect, slot.get(), c.password)
	}
	return session, slot.get() == nil, nil
}

var errConnectionClosed = &model.Error{Kind: model.ErrOther, Message: "the connection is closed"}

// withSession runs read on a catalog session and returns a classified error.
// Every public call uses exactly one session, so the default deadline set
// here is the one deadline of that call. After any error the session is
// closed rather than kept: a read may have left a transaction open.
func (c *conn) withSession(ctx context.Context, read func(context.Context, *sql.Conn, *serverFacts) error) error {
	ctx, cancel := c.withDefaultDeadline(ctx)
	defer cancel()
	session, facts, err := c.preparedSession(ctx, c.catalog, c.catalogSettings)
	if err != nil {
		return err
	}
	err = c.runOn(ctx, session, func(ctx context.Context, session *sql.Conn) error { return read(ctx, session, facts) })
	if err != nil {
		return err
	}
	return session.Close() // back to the pool, still open
}

// idleSessionAnswersWithin is how long a session that was kept open gets to
// answer before it is taken for dead. The settings it is asked to make need no
// lock and read nothing.
const idleSessionAnswersWithin = 5 * time.Second

// preparedSession takes a session from the pool, which logs in if there is
// none, learns which server it reached (once per session) and makes its
// settings. That also shows whether a kept session still works: it may have
// died unnoticed, for example while the computer slept. Nothing has been read
// at that point, so a dead one is replaced by a new login, once. The caller
// closes the session.
func (c *conn) preparedSession(ctx context.Context, pool *sql.DB, settings func(*serverFacts) string) (*sql.Conn, *serverFacts, error) {
	for firstTry := true; ; firstTry = false {
		session, wasKept, err := c.checkout(ctx, pool)
		if err != nil {
			return nil, nil, err
		}
		limit, cancel := ctx, context.CancelFunc(func() {})
		if wasKept {
			limit, cancel = context.WithTimeout(ctx, idleSessionAnswersWithin)
		}
		var facts *serverFacts
		err = c.runOn(limit, session, func(ctx context.Context, session *sql.Conn) error {
			var err error
			if facts, err = c.factsOf(ctx, session); err != nil {
				return err
			}
			_, err = readAll(ctx, session, settings(facts))
			return err
		})
		cancel()
		if err == nil {
			return session, facts, nil
		}
		if !wasKept || !firstTry || ctx.Err() != nil {
			return nil, nil, err
		}
	}
}

// serverFacts is what a session learned about the server it reached, on its
// first use. It stays with that session's socket: the same address can lead
// to another server later.
type serverFacts struct {
	mariaDB      bool
	version      string // VERSION()
	comment      string // @@version_comment
	hostname     string
	port         int64
	datadir      string
	serverUUID   string // MySQL only
	connectionID int64
}

// identity names the server for the evidence of its databases (§3.2). MySQL
// gives every data directory a random UUID when it is initialised
// (@@server_uuid), which is strong: a new or re-created server has another
// one, a copied data directory keeps it. MariaDB has no such value. The best
// it offers is the host name, the port and the data directory, which is
// weaker: in a container the host name is the container's id, so a new
// container is told apart, but a server re-initialised in the same place, or
// a copy started on another machine with the same name, path and port, is
// not.
func (f *serverFacts) identity() string {
	if f.mariaDB {
		return fmt.Sprintf("mariadb:%s:%d:%s", f.hostname, f.port, f.datadir)
	}
	return f.serverUUID
}

// snapshotHolds says whether a consistent snapshot also holds for the
// information_schema views. Measured (consistency_test.go, doc.go): on MySQL
// 8.4 they read the transactional data dictionary and keep to the snapshot;
// on MariaDB 11 they read the live table definitions and do not.
func (f *serverFacts) snapshotHolds() bool { return !f.mariaDB }

// readMethod is how a catalog read is made consistent on this server.
func (f *serverFacts) readMethod() model.ReadMethod {
	if f.snapshotHolds() {
		return model.ReadSnapshot
	}
	return model.ReadTwoPass
}

// factsOf returns the facts of a session's server, asking on its first use.
func (c *conn) factsOf(ctx context.Context, session *sql.Conn) (*serverFacts, error) {
	socket := c.socketOf(session)
	if socket != nil && socket.facts != nil {
		return socket.facts, nil
	}
	sets, err := readAll(ctx, session, factsSQL)
	if err != nil {
		return nil, err
	}
	if len(sets) != 1 || len(sets[0].rows) != 1 {
		return nil, invalidRead("the server facts returned %d result sets", len(sets))
	}
	f := fieldsOf("facts", sets[0], 0)
	facts := &serverFacts{
		version: f.text("version"), comment: f.text("version_comment"), hostname: f.text("hostname"),
		port: f.integer("port"), datadir: f.text("datadir"), connectionID: f.integer("connection_id"),
	}
	if f.err != nil {
		return nil, f.err
	}
	facts.mariaDB = strings.Contains(facts.version, "MariaDB")
	if !facts.mariaDB {
		sets, err := readAll(ctx, session, serverUUIDSQL)
		if err != nil {
			return nil, err
		}
		if len(sets) != 1 || len(sets[0].rows) != 1 {
			return nil, invalidRead("the server UUID returned %d result sets", len(sets))
		}
		f := fieldsOf("server_uuid", sets[0], 0)
		if facts.serverUUID = f.text("server_uuid"); f.err != nil {
			return nil, f.err
		}
	}
	if socket != nil {
		socket.facts = facts
	}
	return facts, nil
}

// catalogSettings are sent before every use of a catalog session.
func (c *conn) catalogSettings(facts *serverFacts) string {
	return catalogSettingsSQL(facts.mariaDB, int(c.opts.LockTimeout/time.Second), c.opts.CallTimeout)
}

// runOn does work on a session and returns a classified error. It ends at
// ctx's deadline plus Options.Grace whatever the network does: past that, the
// socket is closed and the session discarded (§5.1). After an error the
// session is closed; after success it is the caller's.
func (c *conn) runOn(ctx context.Context, session *sql.Conn, work func(context.Context, *sql.Conn) error) error {
	socket := c.socketOf(session)
	workCtx, stopWork := context.WithCancel(ctx)
	defer stopWork()
	if socket != nil {
		go endWorkOnSocketFailure(workCtx, stopWork, socket)
	}
	done := make(chan error, 1)
	go func() { done <- work(workCtx, session) }()

	select {
	case err := <-done:
		return c.closeAfterError(ctx, session, socket, err)
	case <-ctx.Done():
	}
	select {
	case err := <-done:
		return c.closeAfterError(ctx, session, socket, err)
	case <-time.After(c.opts.Grace):
	}
	// The driver did not end the work in time: close the socket under it.
	if socket != nil {
		socket.Close()
	}
	go func() {
		<-done
		discardSession(session)
		session.Close()
	}()
	return &model.Error{Kind: model.ErrDeadline, Message: "the call did not finish before its deadline; the session was closed"}
}

func (c *conn) withDefaultDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, c.opts.CallTimeout)
}

// socketOf finds the watched socket under a pooled session.
func (c *conn) socketOf(session *sql.Conn) *watchedSocket {
	var socket *watchedSocket
	_ = session.Raw(func(driverConn any) error {
		socket = c.transport.sockets.find(driverConn)
		return nil
	})
	return socket
}

// endWorkOnSocketFailure cancels the work as soon as the socket fails, so a
// call does not wait for its deadline on a connection that is gone.
func endWorkOnSocketFailure(workCtx context.Context, stopWork context.CancelFunc, socket *watchedSocket) {
	select {
	case <-socket.failed:
		stopWork()
	case <-workCtx.Done():
	}
}

// closeAfterError classifies an error, closes the session and makes sure it
// is not used again.
func (c *conn) closeAfterError(ctx context.Context, session *sql.Conn, socket *watchedSocket, err error) error {
	if err == nil {
		return nil
	}
	if failure := socket.failure(); failure != nil && ctx.Err() == nil {
		err = callErrors{err, failure} // the driver may not have reported it
	}
	classified := classify(ctx, err, phaseRead, nil, c.password)
	discardSession(session)
	session.Close()
	return classified
}

// discardSession makes database/sql close the session instead of pooling it.
func discardSession(session *sql.Conn) {
	_ = session.Raw(func(any) error { return driver.ErrBadConn })
}
