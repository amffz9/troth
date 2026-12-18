package mssql

import (
	"context"
	"crypto/x509"
	"database/sql"
	"maps"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"troth/internal/model"
)

// Options tune the adapter. Zero values take the defaults shown.
type Options struct {
	// LockTimeout is set on every batch with SET LOCK_TIMEOUT. Default 5s.
	LockTimeout time.Duration
	// CallTimeout bounds a call whose context has no deadline. Default 30s.
	CallTimeout time.Duration
	// DialTimeout bounds the TCP connection request. Default 10s.
	DialTimeout time.Duration
	// Grace is how long a call waits after its deadline for the driver to
	// cancel cleanly before the socket is closed. Default 1s.
	Grace time.Duration
	// PoolSize is how many sessions are kept per database. Default 1; tests use
	// more to have two reads at once.
	PoolSize int
	// CatalogIdleTimeout releases unused catalog connections. Default 10m.
	// Query tabs own separate sessions and never use this timeout.
	CatalogIdleTimeout time.Duration
	// RootCAs replaces the system roots for the verify policy. Nil uses the
	// system pool.
	RootCAs *x509.CertPool
}

func (o Options) withDefaults() Options {
	if o.LockTimeout <= 0 {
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
		o.PoolSize = 1
	}
	if o.CatalogIdleTimeout <= 0 {
		o.CatalogIdleTimeout = 10 * time.Minute
	}
	return o
}

// Adapter opens SQL Server catalog connections.
type Adapter struct {
	opts  Options
	hooks testHooks // see hook.go; empty outside tests
}

var _ model.Adapter = (*Adapter)(nil)
var _ model.Conn = (*conn)(nil)

// New returns a SQL Server adapter.
func New(opts Options) *Adapter {
	return &Adapter{opts: opts.withDefaults()}
}

// Open checks the profile, logs in to master once to prove the route, the
// certificate and the login, and returns a Conn. No statement is sent.
func (a *Adapter) Open(ctx context.Context, profile model.Profile, password string) (model.Conn, error) {
	if err := checkProfile(profile); err != nil {
		return nil, err
	}
	if profile.WindowsAuth {
		password = ""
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
		pools:     map[string]*sql.DB{},
	}
	// The login already proves connectivity. Leave SET statements for the
	// first real catalog read, which prepares the pooled session itself.
	if err := c.login(ctx); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func (c *conn) login(ctx context.Context) error {
	pool, err := c.poolFor("master")
	if err != nil {
		return err
	}
	ctx, cancel := c.withDefaultDeadline(ctx)
	defer cancel()
	session, _, err := c.checkout(ctx, pool)
	if err != nil {
		return err
	}
	return session.Close() // return the logged-in connection to the pool
}

// checkProfile refuses a profile the adapter cannot connect to exactly as
// written (§3.1). "localhost" is refused because it can resolve to ::1 and
// reach a different listener (row F8).
func checkProfile(profile model.Profile) *model.Error {
	refused := func(msg string) *model.Error { return &model.Error{Kind: model.ErrOther, Message: msg} }
	if profile.Engine != "" && profile.Engine != "sqlserver" {
		return refused("this adapter reads SQL Server only, not " + strconv.Quote(profile.Engine))
	}
	host := strings.TrimSpace(profile.Host)
	if host == "" || host != profile.Host {
		return refused("the address is empty or has surrounding spaces")
	}
	if strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") {
		return refused("\"localhost\" is refused because another listener on the other address family can answer it; use 127.0.0.1")
	}
	if strings.ContainsAny(host, `\/;?#@ `) || strings.HasPrefix(host, "[") {
		return refused("the address must be a bare IP literal or DNS name, without instance, port or brackets")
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
	if profile.WindowsAuth {
		if runtime.GOOS != "windows" || profile.User != "" {
			return refused("Windows authentication requires the current Windows account")
		}
	} else if profile.User == "" {
		return refused("no login name in the profile")
	}
	return nil
}

// conn is one profile's catalog connection, with one pool per database
// (session.go).
type conn struct {
	opts      Options
	profile   model.Profile
	password  string
	transport *transport

	mu      sync.Mutex
	pools   map[string]*sql.DB     // sessions that read structure
	queries map[*querySession]bool // sessions of query tabs (query.go)
	closed  bool

	// hook inserts test-only statements between sections; see hook.go.
	hook func(hookPoint) string
}

func (c *conn) Close() error {
	for _, query := range c.close() {
		query.Close()
	}
	return nil
}

// close ends the reading sessions and returns the query sessions, which take
// the lock themselves when they close.
func (c *conn) close() []*querySession {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	for database, pool := range c.pools {
		pool.Close()
		delete(c.pools, database)
	}
	return slices.Collect(maps.Keys(c.queries))
}
