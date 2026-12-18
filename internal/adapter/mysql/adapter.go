package mysql

import (
	"context"
	"crypto/x509"
	"database/sql"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"troth/internal/model"
)

// Options tune the adapter. Zero values take the defaults shown.
type Options struct {
	// LockTimeout bounds waits for metadata and row locks on every catalog
	// session (lock_wait_timeout, innodb_lock_wait_timeout). The server counts
	// whole seconds; default 5s.
	LockTimeout time.Duration
	// CallTimeout bounds a call whose context has no deadline. Default 30s.
	CallTimeout time.Duration
	// DialTimeout bounds the TCP connection request. Default 10s.
	DialTimeout time.Duration
	// Grace is how long a call waits after its deadline for the driver to
	// stop cleanly before the socket is closed. Default 1s.
	Grace time.Duration
	// PoolSize is how many catalog sessions the connection keeps. One session
	// reads every database, so they are shared by all of them. Default 3, the
	// number of databases the core loads at once.
	PoolSize int
	// CatalogIdleTimeout releases unused catalog sessions. Default 10m. Query
	// tabs own separate sessions and never use this timeout.
	CatalogIdleTimeout time.Duration
	// RootCAs replaces the system roots for the verify policy. Nil uses the
	// system pool.
	RootCAs *x509.CertPool
}

func (o Options) withDefaults() Options {
	if o.LockTimeout < time.Second {
		o.LockTimeout = 5 * time.Second
	}
	if o.CallTimeout <= 0 {
		o.CallTimeout = 30 * time.Second
	}
	if o.DialTimeout <= 0 {
		o.DialTimeout = 10 * time.Second
	}
	if o.Grace <= 0 {
		o.Grace = time.Second
	}
	if o.PoolSize <= 0 {
		o.PoolSize = 3
	}
	if o.CatalogIdleTimeout <= 0 {
		o.CatalogIdleTimeout = 10 * time.Minute
	}
	return o
}

// Adapter opens MySQL and MariaDB connections.
type Adapter struct {
	opts  Options
	hooks testHooks // see hook.go; empty outside tests
}

var _ model.Adapter = (*Adapter)(nil)
var _ model.Conn = (*conn)(nil)

// New returns a MySQL and MariaDB adapter.
func New(opts Options) *Adapter {
	return &Adapter{opts: opts.withDefaults()}
}

// SystemDatabases are the server's own databases, in the order Server lists
// them: after every other database. A login with the rights sees them like
// any other, so they are listed rather than hidden; the core decides what to
// load.
func SystemDatabases() []string {
	return []string{"mysql", "information_schema", "performance_schema", "sys"}
}

// Open checks the profile, logs in once without a database to prove the
// route, the certificate and the login, and returns a Conn.
func (a *Adapter) Open(ctx context.Context, profile model.Profile, password string) (model.Conn, error) {
	if err := checkProfile(profile); err != nil {
		return nil, err
	}
	tlsName := profile.TLSName
	if tlsName == "" {
		tlsName = profile.Host
	}
	policy := tlsPolicy{mode: profile.TLSPolicy, pinned: strings.ToLower(profile.PinnedCert)}
	c := &conn{
		opts:      a.opts,
		profile:   profile,
		password:  password,
		transport: newTransport(profile.Host, profile.Port, tlsName, policy, a.opts.RootCAs, a.opts.DialTimeout, a.hooks),
		hooks:     a.hooks,
	}
	c.catalog = c.newPool("", true)
	c.opts.configureCatalogPool(c.catalog)
	if err := c.login(ctx); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// login takes one catalog session, which logs in, and puts it back.
func (c *conn) login(ctx context.Context) error {
	ctx, cancel := c.withDefaultDeadline(ctx)
	defer cancel()
	session, _, err := c.checkout(ctx, c.catalog)
	if err != nil {
		return err
	}
	return session.Close()
}

// checkProfile refuses a profile the adapter cannot connect to exactly as
// written (§3.1). "localhost" is refused because it can resolve to ::1 and
// reach a different listener (row F8); the driver would also take it as a
// request for a Unix socket in some configurations.
func checkProfile(profile model.Profile) *model.Error {
	refused := func(msg string) *model.Error { return &model.Error{Kind: model.ErrOther, Message: msg} }
	if profile.Engine != model.EngineMySQL {
		return refused("this adapter reads MySQL and MariaDB only, not " + strconv.Quote(profile.Engine))
	}
	host := strings.TrimSpace(profile.Host)
	if host == "" || host != profile.Host {
		return refused("the address is empty or has surrounding spaces")
	}
	if strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") {
		return refused("\"localhost\" is refused because another listener on the other address family can answer it; use 127.0.0.1")
	}
	if strings.ContainsAny(host, `\/;?#@() `) || strings.HasPrefix(host, "[") {
		return refused("the address must be a bare IP literal or DNS name, without port or brackets")
	}
	if profile.Port < 1 || profile.Port > 65535 {
		return refused("the port must be between 1 and 65535")
	}
	switch profile.TLSPolicy {
	case model.TLSVerify, model.TLSPinFirstUse, model.TLSTrustAnyway:
	default:
		return &model.Error{Kind: model.ErrTLS, Message: "no TLS policy set in the profile"}
	}
	if profile.PinnedCert != "" && profile.TLSPolicy != model.TLSPinFirstUse {
		return &model.Error{Kind: model.ErrTLS, Message: "a pinned certificate is set but the policy is not pin-first-use"}
	}
	if profile.User == "" {
		return refused("no login name in the profile")
	}
	return nil
}

// conn is one profile's connection: one small pool of catalog sessions that
// read every database (session.go), and the sessions of query tabs.
type conn struct {
	opts      Options
	profile   model.Profile
	password  string
	transport *transport
	catalog   *sql.DB
	hooks     testHooks

	mu      sync.Mutex
	queries map[*querySession]bool // sessions of query tabs (query.go)
	closed  bool
}

func (c *conn) Close() error {
	for _, query := range c.close() {
		query.Close()
	}
	return nil
}

// close ends the catalog sessions and returns the query sessions, which take
// the lock themselves when they close.
func (c *conn) close() []*querySession {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed && c.catalog != nil {
		c.catalog.Close()
	}
	c.closed = true
	return slices.Collect(maps.Keys(c.queries))
}

func (c *conn) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}
