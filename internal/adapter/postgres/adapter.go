package postgres

import (
	"context"
	"crypto/x509"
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
	// LockTimeout is set in every read with SET LOCAL lock_timeout. Default 5s.
	LockTimeout time.Duration
	// CallTimeout bounds a call whose context has no deadline. Default 30s.
	CallTimeout time.Duration
	// DialTimeout bounds the TCP connection request. Default 10s.
	DialTimeout time.Duration
	// Grace is how long a call waits after its deadline for the driver to stop
	// cleanly before the socket is closed. Default 1s.
	Grace time.Duration
	// PoolSize is how many sessions are kept per database. Default 1; tests use
	// more to have two reads at once.
	PoolSize int
	// CatalogIdleTimeout logs out a catalog session nobody has used for this
	// long. Default 10m. Query tabs own separate sessions and never use it.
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

// Adapter opens PostgreSQL connections.
type Adapter struct {
	opts  Options
	hooks testHooks // see hook.go; empty outside tests
}

var _ model.Adapter = (*Adapter)(nil)
var _ model.Conn = (*conn)(nil)

// New returns a PostgreSQL adapter.
func New(opts Options) *Adapter {
	return &Adapter{opts: opts.withDefaults()}
}

// maintenanceDatabases are tried in this order for the session that lists the
// server's databases: a login must name a database, and a profile names none.
// "postgres" exists unless somebody dropped it; template1 always exists and
// accepts connections unless that was changed. The databases named in the
// profile come after them.
var maintenanceDatabases = []string{"postgres", "template1"}

// Open checks the profile, logs in once to prove the route, the certificate
// and the login, and returns a Conn. No statement is sent.
func (a *Adapter) Open(ctx context.Context, profile model.Profile, password string) (model.Conn, error) {
	if err := checkProfile(profile); err != nil {
		return nil, err
	}
	tlsName := profile.TLSName
	if tlsName == "" {
		tlsName = profile.Host
	}
	policy := tlsPolicy{mode: profile.TLSPolicy, pinned: strings.ToLower(profile.PinnedCert)}
	transport, err := newTransport(profile.Host, profile.Port, tlsName, policy, a.opts.RootCAs, a.opts.DialTimeout, a.opts.Grace, a.hooks)
	if err != nil {
		return nil, &model.Error{Kind: model.ErrOther, Message: "driver settings rejected: " + err.Error()}
	}
	c := &conn{opts: a.opts, profile: profile, password: password, transport: transport, pools: map[string]*catalogPool{}}
	if err := c.login(ctx); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// login finds a database to keep the server's session in. A refusal that
// concerns that database alone (it does not exist, accepts no connections, or
// not from this login) moves on to the next; a wrong password or anything
// else ends the search at once, so a refused login is not tried again and
// again. The first refusal is the one returned.
func (c *conn) login(ctx context.Context) error {
	ctx, cancel := c.withDefaultDeadline(ctx)
	defer cancel()
	candidates := slices.Clone(maintenanceDatabases)
	for _, named := range c.profile.NamedDatabases {
		if !slices.Contains(candidates, named) {
			candidates = append(candidates, named)
		}
	}
	var first error
	for _, database := range candidates {
		err := c.withSession(ctx, database, func(context.Context, *session) error { return nil })
		if err == nil {
			c.mu.Lock()
			c.home = database
			c.mu.Unlock()
			return nil
		}
		if first == nil {
			first = err
		}
		switch stateOf(err) {
		case "3D000", "55000", "42501", "28000":
			// 28000 also comes from a pg_hba.conf line that admits the login
			// to some databases only.
			continue
		}
		return first
	}
	return first
}

// checkProfile refuses a profile the adapter cannot connect to exactly as
// written (§3.1). "localhost" is refused because it can resolve to ::1 and
// reach a different listener (row F8).
func checkProfile(profile model.Profile) *model.Error {
	refused := func(msg string) *model.Error { return &model.Error{Kind: model.ErrOther, Message: msg} }
	if profile.Engine != model.EnginePostgres {
		return refused("this adapter reads PostgreSQL only, not " + strconv.Quote(profile.Engine))
	}
	host := strings.TrimSpace(profile.Host)
	if host == "" || host != profile.Host {
		return refused("the address is empty or has surrounding spaces")
	}
	if strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") {
		return refused("\"localhost\" is refused because another listener on the other address family can answer it; use 127.0.0.1")
	}
	if strings.ContainsAny(host, `\/;?#@ `) || strings.HasPrefix(host, "[") {
		return refused("the address must be a bare IP literal or DNS name, without port, path or brackets")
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

// conn is one profile's connection, with one catalog pool per database
// (session.go) and the sessions of its query tabs (query.go).
type conn struct {
	opts      Options
	profile   model.Profile
	password  string
	transport *transport

	mu      sync.Mutex
	pools   map[string]*catalogPool
	queries map[*querySession]bool
	home    string // the database the server's session is in (login)
	closed  bool

	// hook inserts test-only statements between sections; see hook.go.
	hook func(hookPoint) string
}

func (c *conn) homeDatabase() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.home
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
	c.closed = true
	for database, pool := range c.pools {
		pool.close()
		delete(c.pools, database)
	}
	return slices.Collect(maps.Keys(c.queries))
}
