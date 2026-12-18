package mssql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"net"
	"net/url"
	"strconv"
	"time"

	mssqldrv "github.com/microsoft/go-mssqldb"
	"github.com/microsoft/go-mssqldb/msdsn"

	"troth/internal/model"
)

// Sessions (§8): one per database, logged in to that database directly, never
// switched with USE, and reused until idle. Calls for the
// same database take turns on it. Its options are set again before every use
// (statements.go sessionSettingsSQL), so nothing a read relies on is carried
// over from the last use.

// poolFor returns the pool for database, creating it on first use.
func (c *conn) poolFor(database string) (*sql.DB, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errConnectionClosed
	}
	if pool, ok := c.pools[database]; ok {
		return pool, nil
	}
	pool, err := c.newPool(database)
	if err != nil {
		return nil, err
	}
	c.opts.configureCatalogPool(pool)
	c.pools[database] = pool
	return pool, nil
}

func (o Options) configureCatalogPool(pool *sql.DB) {
	pool.SetMaxOpenConns(o.PoolSize)
	pool.SetMaxIdleConns(o.PoolSize)
	pool.SetConnMaxIdleTime(o.CatalogIdleTimeout)
}

// checkout reports reuse so only an idle session needs the shorter deadline.
func (c *conn) checkout(ctx context.Context, pool *sql.DB) (*sql.Conn, bool, error) {
	slot := &attemptSlot{}
	session, err := pool.Conn(context.WithValue(ctx, attemptSlotKey{}, slot))
	if err != nil {
		return nil, false, classify(ctx, err, phaseConnect, slot.get(), c.password)
	}
	return session, slot.get() == nil, nil
}

// newPool prepares logins to database over the connection's transport. It does
// no I/O.
func (c *conn) newPool(database string) (*sql.DB, error) {
	config, err := c.driverConfig(database)
	if err != nil {
		return nil, err
	}
	driverConnector := mssqldrv.NewConnectorConfig(config)
	driverConnector.Dialer = dialer{c.transport}
	return sql.OpenDB(&connector{transport: c.transport, driverSide: driverConnector, loginTimeout: c.opts.CallTimeout}), nil
}

const appName = "troth"

// driverConfig builds the driver settings. The settings string parsed here
// holds no login, password or database name; those are set on the struct
// afterwards, so no text that could be echoed in an error ever contains them.
func (c *conn) driverConfig(database string) (msdsn.Config, error) {
	settings := url.Values{}
	settings.Set("app name", appName)
	settings.Set("encrypt", "true")
	settings.Set("trustservercertificate", "false")
	settings.Set("dial timeout", strconv.Itoa(int(c.opts.DialTimeout/time.Second)))
	settings.Set("connection timeout", "0") // deadlines come from the call's context
	settings.Set("disableretry", "true")
	settings.Set("protocol", "tcp")
	if c.profile.WindowsAuth {
		settings.Set("authenticator", "winsspi")
	}
	address := url.URL{Scheme: "sqlserver", Host: net.JoinHostPort(c.profile.Host, strconv.Itoa(c.profile.Port)), RawQuery: settings.Encode()}
	config, err := msdsn.Parse(address.String())
	if err != nil {
		return config, &model.Error{Kind: model.ErrOther, Message: "driver settings rejected: " + err.Error()}
	}
	config.User = c.profile.User
	config.Password = c.password
	config.Database = database
	config.AppName = appName
	config.Encryption = msdsn.EncryptionRequired
	config.TrustServerCertificate = false
	config.TLSConfig = c.transport.tlsConfig()
	config.HostInCertificateProvided = true // a routing reply must not change the name checked
	config.DisableRetry = true
	config.Protocols = []string{"tcp"}
	config.FailOverPartner = ""
	config.ConnTimeout = 0
	return config, nil
}

// withSession runs read on database's session and returns a classified error.
// Every public call uses exactly one session, so the default deadline set here
// is the one deadline of that call.
func (c *conn) withSession(ctx context.Context, database string, read func(context.Context, *sql.Conn) error) error {
	pool, err := c.poolFor(database)
	if err != nil {
		return err
	}
	ctx, cancel := c.withDefaultDeadline(ctx)
	defer cancel()

	if c.transport.hooks.checkout != nil {
		deadline, _ := ctx.Deadline()
		c.transport.hooks.call(func() { c.transport.hooks.checkout(database, deadline) })
	}
	session, err := c.preparedSession(ctx, pool)
	if err != nil {
		return err
	}
	if err := c.runOn(ctx, session, read); err != nil {
		return err
	}
	return session.Close() // back to the pool, still open
}

// idleSessionAnswersWithin is how long a session that was kept open gets to
// answer before it is taken for dead. The settings it is asked to make need no
// lock and read nothing.
const idleSessionAnswersWithin = 5 * time.Second

// preparedSession takes a session from the pool, which logs in if there is
// none, and makes its settings. That also shows whether a kept session still
// works: it may have died unnoticed, for example while the computer slept.
// Nothing has been read at that point, so a dead one is replaced by a new
// login, once. The caller closes the session.
func (c *conn) preparedSession(ctx context.Context, pool *sql.DB) (*sql.Conn, error) {
	makeSettings := func(ctx context.Context, session *sql.Conn) error {
		_, err := readAll(ctx, session, sessionSettingsSQL(c.lockTimeoutMS()))
		return err
	}
	for firstTry := true; ; firstTry = false {
		session, wasKept, err := c.checkout(ctx, pool)
		if err != nil {
			return nil, err
		}
		limit, cancel := ctx, context.CancelFunc(func() {})
		if wasKept {
			limit, cancel = context.WithTimeout(ctx, idleSessionAnswersWithin)
		}
		err = c.runOn(limit, session, makeSettings)
		cancel()
		if err == nil {
			return session, nil
		}
		if !wasKept || !firstTry || ctx.Err() != nil {
			return nil, err
		}
	}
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
		go endReadOnSocketFailure(workCtx, stopWork, socket)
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

// endReadOnSocketFailure cancels the read as soon as the socket fails: in
// message mode the driver does not always report the failure itself, and
// the read would then wait for the deadline (found by live test F2).
func endReadOnSocketFailure(readCtx context.Context, stopRead context.CancelFunc, socket *watchedSocket) {
	select {
	case <-socket.failed:
		stopRead()
	case <-readCtx.Done():
	}
}

// closeAfterError classifies an error and closes the session. It goes back to
// the pool only when it is known to be clean: after a lock timeout, an object
// not found, or another engine error, all of which leave the session usable.
// Anything else may have left it mid-batch, so it is discarded.
func (c *conn) closeAfterError(ctx context.Context, session *sql.Conn, socket *watchedSocket, err error) error {
	if err == nil {
		return nil
	}
	defer session.Close()
	if failure := socket.failure(); failure != nil && ctx.Err() == nil {
		err = batchErrors{err, failure} // the driver may not have reported it
	}
	classified := classify(ctx, err, phaseRead, nil, c.password)
	answered := classified.Kind == model.ErrLockTimeout || classified.Kind == model.ErrNotFound || classified.Code != 0
	if !answered || classified.Kind == model.ErrInterrupted {
		discardSession(session)
	}
	return classified
}

// discardSession makes database/sql close the session instead of pooling it.
func discardSession(session *sql.Conn) {
	_ = session.Raw(func(any) error { return driver.ErrBadConn })
}
