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

// Sessions (§8): one small pool per database, each session logged in to that
// database directly and never switched with USE. Every batch sets its own
// session options (statements.go sessionSettingsSQL), so a pooled session
// carries nothing over from its last use that the read relies on.

// poolFor returns the pool for database, creating it on first use.
func (c *conn) poolFor(database string) (*sql.DB, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, &model.Error{Kind: model.ErrOther, Message: "the connection is closed"}
	}
	if pool, ok := c.pools[database]; ok {
		return pool, nil
	}
	config, err := c.driverConfig(database)
	if err != nil {
		return nil, err
	}
	driverConnector := mssqldrv.NewConnectorConfig(config)
	driverConnector.Dialer = dialer{c.transport}
	pool := sql.OpenDB(&connector{transport: c.transport, driverSide: driverConnector, loginTimeout: c.opts.CallTimeout})
	pool.SetMaxOpenConns(c.opts.PoolSize)
	pool.SetMaxIdleConns(1)
	pool.SetConnMaxIdleTime(2 * time.Minute)
	pool.SetConnMaxLifetime(30 * time.Minute)
	c.pools[database] = pool
	return pool, nil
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

// withSession checks out a session in database, runs read on it and returns
// a classified error. Every public call uses exactly one session, so the
// default deadline set here is the one deadline of that call. The call ends
// at its deadline plus Options.Grace whatever the network does: past that,
// the socket is closed and the session discarded (§5.1).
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
	slot := &attemptSlot{}
	session, err := pool.Conn(context.WithValue(ctx, attemptSlotKey{}, slot))
	if err != nil {
		return classify(ctx, err, phaseConnect, slot.get(), c.password)
	}
	socket := c.socketOf(session)

	readCtx, stopRead := context.WithCancel(ctx)
	defer stopRead()
	if socket != nil {
		go endReadOnSocketFailure(readCtx, stopRead, socket)
	}
	done := make(chan error, 1)
	go func() { done <- read(readCtx, session) }()

	select {
	case err := <-done:
		return c.finishSession(ctx, session, socket, err)
	case <-ctx.Done():
	}
	select {
	case err := <-done:
		return c.finishSession(ctx, session, socket, err)
	case <-time.After(c.opts.Grace):
	}
	// The driver did not end the read in time: close the socket under it.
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

// finishSession classifies the read's result and returns the session to the
// pool only when it is known to be clean: after success, a lock timeout, an
// object not found, or another engine error, all of which leave the session
// usable. Anything else may have left it mid-batch, so it is discarded.
func (c *conn) finishSession(ctx context.Context, session *sql.Conn, socket *watchedSocket, err error) error {
	defer session.Close()
	if err == nil {
		return nil
	}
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
