package mysql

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

	mysqldrv "github.com/go-sql-driver/mysql"
)

// This file owns the socket. The driver is given our own dial function and a
// TLS configuration made for each login, so that the adapter records what the
// socket and the certificate check did during that login (the only evidence
// errors.go uses to name a failure, §2 R2), refuses any address but the
// profile's, and can close a socket whose call has passed its deadline (§5.1).

// transport is shared by every session of one Conn: one address, one TLS
// policy.
type transport struct {
	host        string // as given in the profile; never "localhost" (checkProfile)
	port        int
	tlsName     string
	policy      tlsPolicy
	rootCAs     *x509.CertPool
	dialTimeout time.Duration
	sockets     socketRegistry

	mu          sync.Mutex
	firstUsePin string // SHA-256 of the leaf accepted on first use in this Conn

	hooks testHooks // see hook.go; empty outside tests
}

func newTransport(host string, port int, tlsName string, policy tlsPolicy, rootCAs *x509.CertPool, dialTimeout time.Duration, hooks testHooks) *transport {
	return &transport{host: host, port: port, tlsName: tlsName, policy: policy, rootCAs: rootCAs, dialTimeout: dialTimeout, hooks: hooks}
}

func (t *transport) address() string { return net.JoinHostPort(t.host, strconv.Itoa(t.port)) }

// ---------------------------------------------------------------- connector

// connector logs in for one pool. Every login gets a driver configuration of
// its own, whose TLS check and dial function report to that login's attempt.
type connector struct {
	transport    *transport
	config       *mysqldrv.Config // see driverConfig (session.go); never holds a TLS config
	loginTimeout time.Duration    // for logins database/sql starts without a deadline
}

func (c *connector) Driver() driver.Driver { return mysqldrv.MySQLDriver{} }

// Connect performs one login. It records the attempt for the caller (see
// attemptSlot) and closes the socket if the context ends during the login.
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
	config := c.config.Clone()
	config.TLS = c.transport.tlsConfigFor(attempt)
	config.DialFunc = func(dialCtx context.Context, network, address string) (net.Conn, error) {
		return c.transport.dial(dialCtx, attempt, network, address)
	}
	driverSide, err := mysqldrv.NewConnector(config)
	if err != nil {
		return nil, err
	}

	stopWatching := context.AfterFunc(ctx, func() {
		if socket := attempt.socketOpened(); socket != nil {
			socket.Close()
		}
		c.transport.hooks.call(c.transport.hooks.loginWatchRan)
	})
	driverConn, err := driverSide.Connect(ctx)
	watchStopped := stopWatching()
	if err != nil {
		if socket := attempt.socketOpened(); socket != nil {
			socket.Close()
		}
		return nil, err
	}
	if !watchStopped {
		// The context ended as the login finished; the socket is already closed.
		driverConn.Close()
		return nil, ctx.Err()
	}
	socket := attempt.socketOpened()
	if socket == nil {
		driverConn.Close()
		return nil, errors.New("the driver logged in without the adapter's socket")
	}
	socket.link = attempt.linkEvidence()
	c.transport.sockets.add(driverConn, socket)
	return driverConn, nil
}

// ---------------------------------------------------------------- dialer

var errOtherAddress = errors.New("the driver was asked to connect to another address than the profile's; refused")

// dial opens the TCP connection of one login. A DNS name reaches the system
// resolver unchanged and an IP literal is dialled exactly as written (§3.1).
func (t *transport) dial(ctx context.Context, attempt *loginAttempt, network, address string) (net.Conn, error) {
	if !strings.HasPrefix(network, "tcp") || !sameHostPort(address, t.address()) {
		attempt.recordDialFailure(errOtherAddress)
		return nil, errOtherAddress
	}
	netDialer := net.Dialer{Timeout: t.dialTimeout, KeepAlive: 15 * time.Second}
	socket, err := netDialer.DialContext(ctx, "tcp", t.address())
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

	mu          sync.Mutex
	link        linkEvidence
	dialFailure error
	dialed      bool
	socket      *watchedSocket
	tlsChecked  bool  // the server offered TLS and the handshake reached our check
	tlsRefusal  error // set by our own certificate check (tls.go)
}

func (a *loginAttempt) recordDialFailure(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.dialFailure = err
}

// recordDialed makes the socket known to the login's watcher (Connect) and
// returns an error when the login's context has already ended. One of the two
// always sees the socket, whichever comes first.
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
	a.tlsChecked = true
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

// linkEvidence describes the connection under one session. It is kept with
// that session's socket, never with the transport: sessions opened at
// different times can lead to different servers (§3.1).
type linkEvidence struct {
	peer       string // the address TCP connected to
	certSHA256 string // empty when the session is not encrypted
	tlsVersion uint16 // 0 when the session is not encrypted
}

// loginEvidence is a copy of an attempt's record, read by classify.
type loginEvidence struct {
	dialed        bool
	dialFailure   error
	tlsChecked    bool
	tlsRefusal    error
	presentedCert string // SHA-256 of the leaf the server presented, if any
	bytesReceived int64
	socketFailure error
}

func (a *loginAttempt) evidence() loginEvidence {
	a.mu.Lock()
	defer a.mu.Unlock()
	e := loginEvidence{dialed: a.dialed, dialFailure: a.dialFailure, tlsChecked: a.tlsChecked, tlsRefusal: a.tlsRefusal, presentedCert: a.link.certSHA256}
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
// write failure. The failed channel lets a call in progress end at once.
type watchedSocket struct {
	net.Conn
	bytesRead    atomic.Int64
	firstFailure atomic.Pointer[error]
	failOnce     sync.Once
	failed       chan struct{} // closed on the first failure
	closeOnce    sync.Once
	onClose      func()

	// Set once the login has completed, or on the session's first use (see
	// serverFacts in session.go); used only by the call that holds the
	// session, so they need no lock.
	link  linkEvidence
	facts *serverFacts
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
