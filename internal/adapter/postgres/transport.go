package postgres

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"troth/internal/model"
)

// This file owns the socket. pgconn is given our own dialer so that the
// adapter records what the socket did during a login (the only evidence
// errors.go uses to name a failure, §2 R2), refuses any address but the
// profile's, and can close a socket whose call has passed its deadline (§5.1).

// transport is shared by every session of one Conn: one address, one TLS
// policy, one driver configuration.
type transport struct {
	host        string // as given in the profile; never "localhost" (checkProfile)
	port        int
	tlsName     string
	policy      tlsPolicy
	rootCAs     *x509.CertPool
	dialTimeout time.Duration
	grace       time.Duration
	base        *pgconn.Config // parsed once; copied for every login

	mu          sync.Mutex
	firstUsePin string // SHA-256 of the leaf accepted on first use in this Conn

	hooks testHooks // see hook.go; empty outside tests
}

// newTransport parses the driver's base configuration. pgconn insists that a
// configuration comes from ParseConfig, which also reads the PG* environment
// variables and the password file. Everything those can set is overwritten in
// configFor, so neither can change where the adapter connects or how; the text
// parsed here names an explicit value for every setting that would otherwise
// be looked up, and holds no login or password.
func newTransport(host string, port int, tlsName string, policy tlsPolicy, rootCAs *x509.CertPool, dialTimeout, grace time.Duration, hooks testHooks) (*transport, error) {
	base, err := pgconn.ParseConfig("host=127.0.0.1 port=5432 user=troth dbname=troth sslmode=disable connect_timeout=0 target_session_attrs=any")
	if err != nil {
		return nil, err
	}
	return &transport{host: host, port: port, tlsName: tlsName, policy: policy, rootCAs: rootCAs,
		dialTimeout: dialTimeout, grace: grace, base: base, hooks: hooks}, nil
}

// runtimeParams are sent in the startup message. They take precedence over
// settings of the role and the database, so values come back as the same text
// whatever those say: UTF-8, ISO dates, every digit of a float.
func runtimeParams() map[string]string {
	return map[string]string{
		"application_name":            appName,
		"client_encoding":             "UTF8",
		"DateStyle":                   "ISO, YMD",
		"IntervalStyle":               "postgres",
		"extra_float_digits":          "3",
		"standard_conforming_strings": "on", // quoteLiteral relies on it
		"bytea_output":                "hex",
	}
}

const appName = "troth"

// configFor builds the driver settings for one login.
func (t *transport) configFor(database, user, password string, attempt *loginAttempt, withTLS bool) *pgconn.Config {
	config := t.base.Copy()
	config.Host, config.Port = t.host, uint16(t.port)
	config.Database, config.User, config.Password = database, user, password
	config.TLSConfig = nil
	if withTLS {
		config.TLSConfig = t.tlsConfigFor(attempt)
	}
	attempt.tlsRequested = withTLS
	config.Fallbacks = nil // one address, one TLS setting: never a silent second try
	config.DialFunc = t.dialFor(attempt)
	config.LookupFunc = func(_ context.Context, host string) ([]string, error) {
		// A DNS name reaches the dialer unresolved, and an IP literal is
		// dialled exactly as written (§3.1).
		return []string{host}, nil
	}
	config.RuntimeParams = runtimeParams()
	config.ConnectTimeout = 0 // deadlines come from the call's context
	config.SSLNegotiation = "postgres"
	config.SSLCertMode = "disable"
	config.ChannelBinding = "prefer"
	config.RequireAuth = ""
	if !withTLS {
		// Without TLS anyone on the way can read what is sent and pose as the
		// server, so the password is never sent: a request for it in clear
		// text or as an MD5 hash is refused. SCRAM proves it without sending
		// it, and a server that asks for nothing gets nothing.
		config.RequireAuth = plainRequireAuth
	}
	config.MinProtocolVersion, config.MaxProtocolVersion = "3.0", "3.0"
	config.KerberosSrvName, config.KerberosSpn = "", ""
	config.OAuthTokenProvider = nil
	config.ValidateConnect, config.AfterConnect, config.AfterNetConnect = nil, nil, nil
	config.OnNotice, config.OnNotification = nil, nil
	return config
}

// plainRequireAuth is require_auth for a login without TLS.
const plainRequireAuth = "!password,!md5"

// connect logs in to database. Under trust-unverified a server that answers
// that it has no TLS is logged in to again without it, never sending the
// password (plainRequireAuth), which the session's link evidence records;
// under the other policies that answer is refused. The login ends at ctx's deadline plus the grace period, whatever the
// network does.
func (t *transport) connect(ctx context.Context, database, user, password string) (*session, *loginAttempt, error) {
	attempt := &loginAttempt{ctx: ctx}
	pg, err := t.connectOnce(ctx, t.configFor(database, user, password, attempt, true), attempt)
	if err != nil && t.policy.mode == model.TLSTrustAnyway && attempt.evidence().answeredTLSRequest == 'N' && ctx.Err() == nil {
		attempt = &loginAttempt{ctx: ctx}
		pg, err = t.connectOnce(ctx, t.configFor(database, user, password, attempt, false), attempt)
		attempt.mu.Lock()
		attempt.link.plain = err == nil
		attempt.mu.Unlock()
	}
	if err != nil {
		return nil, attempt, err
	}
	return &session{pg: pg, socket: attempt.socketOpened(), link: attempt.linkEvidence(), database: database}, attempt, nil
}

func (t *transport) connectOnce(ctx context.Context, config *pgconn.Config, attempt *loginAttempt) (*pgconn.PgConn, error) {
	type outcome struct {
		pg  *pgconn.PgConn
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		pg, err := pgconn.ConnectConfig(ctx, config)
		done <- outcome{pg, err}
	}()
	select {
	case result := <-done:
		return result.pg, result.err
	case <-ctx.Done():
	}
	select {
	case result := <-done:
		return result.pg, result.err
	case <-time.After(t.grace):
	}
	// The driver did not give up in time: close the socket under it.
	if socket := attempt.socketOpened(); socket != nil {
		socket.Close()
	}
	go func() {
		if result := <-done; result.pg != nil {
			result.pg.Close(context.Background())
		}
	}()
	return nil, ctx.Err()
}

// ---------------------------------------------------------------- dialer

var errRedirectRefused = errors.New("the driver was asked to connect to a different address; refused")

// dialFor returns the dial function of one login. pgconn also uses it for the
// connection that carries a cancel request.
func (t *transport) dialFor(attempt *loginAttempt) pgconn.DialFunc {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		expected := net.JoinHostPort(t.host, strconv.Itoa(t.port))
		// A cancel request is sent to the address the session's socket is
		// connected to, which is an IP even when the profile names a host.
		ownPeer := attempt.linkEvidence().peer
		if !strings.HasPrefix(network, "tcp") || !sameHostPort(address, expected) && (ownPeer == "" || !sameHostPort(address, ownPeer)) {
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

// loginAttempt records what the socket and the TLS check did during one login.
type loginAttempt struct {
	ctx          context.Context // the login's context, for recordDialed
	tlsRequested bool            // set before the login starts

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

// recordDialed keeps the login's socket and returns an error when the login's
// context has already ended, so that the caller closes it. A login dials once;
// a later socket carries a cancel request for the finished session, and the
// login's context has nothing to say about it.
func (a *loginAttempt) recordDialed(socket *watchedSocket) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.socket != nil {
		return nil
	}
	a.dialed = true
	a.socket = socket
	a.link.peer = socket.RemoteAddr().String()
	return a.ctx.Err()
}

// recordTLSCheck records the certificate check's result; refusal is nil when
// the certificate was accepted.
func (a *loginAttempt) recordTLSCheck(certSHA256 string, tlsVersion uint16, refusal error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.link.certSHA256 != "" {
		return // a cancel request's connection; the login's own check is kept
	}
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
// that session, never with the transport: sessions opened at different times
// can lead to different servers (§3.1).
type linkEvidence struct {
	peer       string // the address TCP connected to
	certSHA256 string
	tlsVersion uint16
	plain      bool // no TLS: the server has none, and the profile trusts unverified connections
}

// loginEvidence is a copy of an attempt's record, read by classify.
type loginEvidence struct {
	dialed             bool
	dialFailure        error
	tlsRefusal         error
	presentedCert      string // SHA-256 of the leaf the server presented, if any
	bytesReceived      int64
	answeredTLSRequest byte // the first byte the server sent: 'S', 'N' or something else
	tlsRequested       bool
	socketFailure      error
	redirectRefusedTo  string
}

func (a *loginAttempt) evidence() loginEvidence {
	a.mu.Lock()
	defer a.mu.Unlock()
	e := loginEvidence{dialed: a.dialed, dialFailure: a.dialFailure, tlsRefusal: a.tlsRefusal, presentedCert: a.link.certSHA256,
		tlsRequested: a.tlsRequested, redirectRefusedTo: a.redirectRefusedTo}
	if a.socket != nil {
		e.bytesReceived = a.socket.bytesRead.Load()
		e.answeredTLSRequest = byte(a.socket.firstByte.Load())
		e.socketFailure = a.socket.failure()
	}
	return e
}

// ---------------------------------------------------------------- socket

// watchedSocket counts what the server sent, keeps the first byte (the answer
// to the SSLRequest) and records the first read or write failure.
type watchedSocket struct {
	net.Conn
	bytesRead    atomic.Int64
	firstByte    atomic.Int32
	firstFailure atomic.Pointer[error]
	failOnce     sync.Once
	failed       chan struct{} // closed on the first failure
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
	if n > 0 && w.bytesRead.Add(int64(n)) == int64(n) {
		w.firstByte.Store(int32(b[0]))
	}
	if err != nil && !isTimeout(err) {
		// A timeout is the driver's own deadline, set when a context ends; the
		// socket itself is still sound.
		w.recordFailure(err)
	}
	return n, err
}

func (w *watchedSocket) Write(b []byte) (int, error) {
	n, err := w.Conn.Write(b)
	if err != nil && !isTimeout(err) {
		w.recordFailure(err)
	}
	return n, err
}
