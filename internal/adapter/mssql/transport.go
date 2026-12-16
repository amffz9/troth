package mssql

import (
	"context"
	"crypto/x509"
	"database/sql/driver"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	mssqldrv "github.com/microsoft/go-mssqldb"
)

// This file owns the socket. The driver is given our own dialer and our own
// connector so that the adapter records what the socket did during a login
// (the only evidence errors.go uses to name a failure, §2 R2), refuses any
// address but the profile's, and can close a socket whose call has passed
// its deadline (§5.1: a call ends at its deadline whatever the network does).

// transport is shared by every pool of one Conn: one address, one TLS
// policy, one login at a time.
type transport struct {
	host        string // as given in the profile; never "localhost" (checkProfile)
	port        int
	tlsName     string
	policy      tlsPolicy
	rootCAs     *x509.CertPool
	dialTimeout time.Duration
	sockets     socketRegistry

	// loginTurn lets one login run at a time, so that the TLS evidence
	// recorded during a login belongs to that login's attempt.
	loginTurn chan struct{}

	mu             sync.Mutex
	currentAttempt *loginAttempt
	firstUsePin    string // SHA-256 of the leaf accepted on first use in this Conn

	hooks testHooks // see hook.go; empty outside tests
}

func newTransport(host string, port int, tlsName string, policy tlsPolicy, rootCAs *x509.CertPool, dialTimeout time.Duration, hooks testHooks) *transport {
	return &transport{
		hooks:       hooks,
		host:        host,
		port:        port,
		tlsName:     tlsName,
		policy:      policy,
		rootCAs:     rootCAs,
		dialTimeout: dialTimeout,
		loginTurn:   make(chan struct{}, 1),
	}
}

func (t *transport) attemptInProgress() *loginAttempt {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.currentAttempt
}

// ---------------------------------------------------------------- connector

// connector wraps the driver's connector for one database's pool.
type connector struct {
	transport    *transport
	driverSide   *mssqldrv.Connector
	loginTimeout time.Duration // for logins database/sql starts without a deadline
}

func (c *connector) Driver() driver.Driver { return c.driverSide.Driver() }

// Connect performs one login. It records the attempt for the caller (see
// attemptSlot), waits for its turn, and closes the socket if the context
// ends during the login: the driver bounds login reads only by its own
// connection timeout, which the adapter leaves off.
func (c *connector) Connect(ctx context.Context) (driver.Conn, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.loginTimeout)
		defer cancel()
	}
	attempt := &loginAttempt{ctx: ctx}
	if slot, ok := ctx.Value(attemptSlotKey{}).(*attemptSlot); ok {
		slot.set(attempt)
	}

	release, err := c.takeLoginTurn(ctx, attempt)
	if err != nil {
		return nil, err
	}
	defer release()

	stopWatching := context.AfterFunc(ctx, func() {
		if socket := attempt.socketOpened(); socket != nil {
			socket.Close()
		}
		// No socket yet: recordDialed sees that the context has ended.
		c.transport.hooks.call(c.transport.hooks.loginWatchRan)
	})
	driverConn, err := c.driverSide.Connect(ctx)
	watchStopped := stopWatching()
	if err != nil {
		// The driver returns a typed nil on most failures; close only a real one.
		if opened, ok := driverConn.(*mssqldrv.Conn); ok && opened != nil {
			opened.Close()
		}
		return nil, err
	}
	if !watchStopped {
		// The context ended as the login finished; the socket is already closed.
		driverConn.Close()
		return nil, ctx.Err()
	}
	if socket := attempt.socketOpened(); socket != nil {
		socket.link = attempt.linkEvidence()
		c.transport.sockets.add(driverConn, socket)
	}
	return driverConn, nil
}

// takeLoginTurn waits for the transport's single login turn and makes
// attempt the one that TLS and dial evidence is recorded against.
func (c *connector) takeLoginTurn(ctx context.Context, attempt *loginAttempt) (release func(), err error) {
	t := c.transport
	select {
	case t.loginTurn <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	t.mu.Lock()
	t.currentAttempt = attempt
	t.mu.Unlock()
	return func() {
		t.mu.Lock()
		if t.currentAttempt == attempt {
			t.currentAttempt = nil
		}
		t.mu.Unlock()
		<-t.loginTurn
	}, nil
}

// ---------------------------------------------------------------- dialer

// dialer implements the driver's HostDialer so that a DNS name reaches us
// unresolved and an IP literal is dialled exactly as written (§3.1).
type dialer struct{ transport *transport }

func (d dialer) HostName() string { return d.transport.host }

var errRedirectRefused = errors.New("the server asked the driver to connect to a different address; refused")

func (d dialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	t := d.transport
	attempt := t.attemptInProgress()
	if attempt == nil {
		attempt = &loginAttempt{ctx: ctx}
	}
	expected := net.JoinHostPort(t.host, strconv.Itoa(t.port))
	if !strings.HasPrefix(network, "tcp") || !sameHostPort(address, expected) {
		// The driver was asked, for example by a routing reply, to go elsewhere.
		attempt.recordRedirect(address)
		return nil, errRedirectRefused
	}
	netDialer := net.Dialer{Timeout: t.dialTimeout, KeepAlive: 15 * time.Second}
	socket, err := netDialer.DialContext(ctx, "tcp", address)
	if err != nil {
		attempt.recordDialFailure(err)
		return nil, err
	}
	t.hooks.call(t.hooks.dialed)
	watched := newWatchedSocket(socket)
	if err := attempt.recordDialed(watched); err != nil {
		watched.Close()
		return nil, err
	}
	return watched, nil
}

// sameHostPort compares two host:port strings; IP literals compare as
// addresses, names without regard to case.
func sameHostPort(a, b string) bool {
	hostA, portA, errA := net.SplitHostPort(a)
	hostB, portB, errB := net.SplitHostPort(b)
	if errA != nil || errB != nil || portA != portB {
		return false
	}
	if ipA, ipB := net.ParseIP(hostA), net.ParseIP(hostB); ipA != nil && ipB != nil {
		return ipA.Equal(ipB)
	}
	return strings.EqualFold(hostA, hostB)
}

// ---------------------------------------------------------------- login evidence

// loginAttempt records what the socket and the TLS check did during one
// login.
type loginAttempt struct {
	ctx context.Context // the login's context, for recordDialed

	mu                sync.Mutex
	link              linkEvidence
	dialFailure       error
	dialed            bool
	socket            *watchedSocket
	tlsRefusal        error // set by our own certificate check (tls.go)
	redirectRefusedTo string
}

func (a *loginAttempt) recordRedirect(address string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.redirectRefusedTo = address
}

func (a *loginAttempt) recordDialFailure(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.dialFailure = err
}

// recordDialed makes the socket known to the login's watcher (Connect) and
// returns an error when the login's context has already ended. The watcher
// runs once; if it ran before the socket was recorded it closed nothing, so
// the context is checked here, after recording, and the caller closes the
// socket. One of the two always sees the socket, whichever comes first.
func (a *loginAttempt) recordDialed(socket *watchedSocket) error {
	a.mu.Lock()
	a.dialed = true
	a.socket = socket
	a.link.peer = socket.RemoteAddr().String()
	a.mu.Unlock()
	return a.ctx.Err()
}

// recordTLSCheck records the certificate check's result; refusal is nil when
// the certificate was accepted.
func (a *loginAttempt) recordTLSCheck(certSHA256 string, tlsVersion uint16, refusal error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tlsRefusal = refusal
	a.link.certSHA256 = certSHA256
	a.link.tlsVersion = tlsVersion
}

func (a *loginAttempt) linkEvidence() linkEvidence {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.link
}

func (a *loginAttempt) socketOpened() *watchedSocket {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.socket
}

// linkEvidence describes the encrypted connection under one session. It is
// kept with that session's socket, never with the transport: sessions opened
// at different times can lead to different servers (§3.1).
type linkEvidence struct {
	peer       string // the address TCP connected to
	certSHA256 string
	tlsVersion uint16
}

// loginEvidence is a copy of an attempt's record, read by classify.
type loginEvidence struct {
	dialed            bool
	dialFailure       error
	tlsRefusal        error
	presentedCert     string // SHA-256 of the leaf the server presented, if any
	bytesReceived     int64
	socketFailure     error
	redirectRefusedTo string
}

func (a *loginAttempt) evidence() loginEvidence {
	a.mu.Lock()
	defer a.mu.Unlock()
	e := loginEvidence{dialed: a.dialed, dialFailure: a.dialFailure, tlsRefusal: a.tlsRefusal, presentedCert: a.link.certSHA256, redirectRefusedTo: a.redirectRefusedTo}
	if a.socket != nil {
		e.bytesReceived = a.socket.bytesRead.Load()
		e.socketFailure = a.socket.failure()
	}
	return e
}

// attemptSlot is put in the context given to database/sql so that the
// caller can find the login attempt made on its behalf.
type attemptSlot struct {
	mu   sync.Mutex
	last *loginAttempt
}

type attemptSlotKey struct{}

func (s *attemptSlot) set(attempt *loginAttempt) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last = attempt
}

func (s *attemptSlot) get() *loginAttempt {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

// ---------------------------------------------------------------- socket

// watchedSocket counts what the server sent and records the first read or
// write failure. The failed channel lets a read in progress end at once:
// the driver does not always report a socket failure to a batch read in
// message mode (found by live test F2).
type watchedSocket struct {
	net.Conn
	bytesRead    atomic.Int64
	firstFailure atomic.Pointer[error]
	failOnce     sync.Once
	failed       chan struct{} // closed on the first failure
	closeOnce    sync.Once
	onClose      func()

	// Set once the login has completed; used only by the call that holds
	// the session, so they need no lock.
	link     linkEvidence
	features map[string]bool // see sessionFeatures (batch.go); nil until asked
}

func newWatchedSocket(socket net.Conn) *watchedSocket {
	return &watchedSocket{Conn: socket, failed: make(chan struct{})}
}

func (w *watchedSocket) recordFailure(err error) {
	w.failOnce.Do(func() {
		w.firstFailure.Store(&err)
		close(w.failed)
	})
}

// failure returns the first socket failure, or nil. Safe on a nil socket.
func (w *watchedSocket) failure() error {
	if w == nil {
		return nil
	}
	if err := w.firstFailure.Load(); err != nil {
		return *err
	}
	return nil
}

func (w *watchedSocket) Read(b []byte) (int, error) {
	n, err := w.Conn.Read(b)
	w.bytesRead.Add(int64(n))
	if err != nil {
		w.recordFailure(err)
	}
	return n, err
}

func (w *watchedSocket) Write(b []byte) (int, error) {
	n, err := w.Conn.Write(b)
	if err != nil {
		w.recordFailure(err)
	}
	return n, err
}

func (w *watchedSocket) Close() error {
	w.closeOnce.Do(func() {
		if w.onClose != nil {
			w.onClose()
		}
	})
	return w.Conn.Close()
}

// socketRegistry pairs driver connections with their sockets, so that a
// session taken from the pool can be watched and, at its deadline, closed.
type socketRegistry struct {
	mu       sync.Mutex
	byDriver map[driver.Conn]*watchedSocket
}

func (r *socketRegistry) add(driverConn driver.Conn, socket *watchedSocket) {
	r.mu.Lock()
	if r.byDriver == nil {
		r.byDriver = map[driver.Conn]*watchedSocket{}
	}
	r.byDriver[driverConn] = socket
	r.mu.Unlock()
	socket.onClose = func() {
		r.mu.Lock()
		delete(r.byDriver, driverConn)
		r.mu.Unlock()
	}
}

// find returns the socket of a driver connection given by sql.Conn.Raw.
func (r *socketRegistry) find(driverConn any) *watchedSocket {
	key, ok := driverConn.(driver.Conn)
	if !ok {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.byDriver[key]
}
