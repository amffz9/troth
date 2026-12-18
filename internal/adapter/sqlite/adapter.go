package sqlite

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // registers the driver "sqlite"

	"troth/internal/model"
)

// Options tune the adapter. Zero values take the defaults shown.
type Options struct {
	// LockTimeout is the busy_timeout of a catalog read: how long it waits
	// for a writer that keeps the file. Default 5s.
	LockTimeout time.Duration
	// QueryLockTimeout is the busy_timeout of a query session. A cancel
	// cannot end a wait for a lock early, so this is also how long a cancel
	// can take at most while a statement waits. Default 5s.
	QueryLockTimeout time.Duration
	// CarefulLockTimeout is the busy_timeout of a careful query session,
	// which gives way to others. Default 1s.
	CarefulLockTimeout time.Duration
	// CallTimeout bounds a call whose context has no deadline. Default 30s.
	CallTimeout time.Duration
}

func (o Options) withDefaults() Options {
	if o.LockTimeout <= 0 {
		o.LockTimeout = 5 * time.Second
	}
	if o.QueryLockTimeout <= 0 {
		o.QueryLockTimeout = 5 * time.Second
	}
	if o.CarefulLockTimeout <= 0 {
		o.CarefulLockTimeout = time.Second
	}
	if o.CallTimeout <= 0 {
		o.CallTimeout = 30 * time.Second
	}
	return o
}

// Adapter opens SQLite files.
type Adapter struct {
	opts Options
}

var _ model.Adapter = (*Adapter)(nil)
var _ model.Conn = (*conn)(nil)

// New returns a SQLite adapter.
func New(opts Options) *Adapter {
	return &Adapter{opts: opts.withDefaults()}
}

// Open checks the profile and the file, and reads the file's header once, so
// that a missing file, a folder or a file that is not a database is reported
// here, as a refused login would be. It never creates a file. The password is
// not used: encrypted files are not supported, and are reported as files
// that are not a database.
func (a *Adapter) Open(ctx context.Context, profile model.Profile, password string) (model.Conn, error) {
	if err := checkProfile(profile); err != nil {
		return nil, err
	}
	path := filepath.Clean(profile.File)
	if err := checkFile(path); err != nil {
		return nil, err
	}
	c := &conn{
		opts:      a.opts,
		path:      path,
		name:      filepath.Base(path),
		principal: systemUser(),
		firstSeen: time.Now(),
	}
	ctx, cancel := c.withDefaultDeadline(ctx)
	defer cancel()
	if _, err := c.read(ctx, model.DatabaseRef{Name: c.name}, "open", nil); err != nil {
		return nil, err
	}
	return c, nil
}

// checkProfile refuses a profile that does not name a file by its full path.
// A relative path would depend on the folder the program was started in.
func checkProfile(profile model.Profile) *model.Error {
	refused := func(msg string) *model.Error { return &model.Error{Kind: model.ErrOther, Message: msg} }
	switch {
	case profile.Engine != model.EngineSQLite:
		return refused("this adapter reads SQLite files only, not " + fmt.Sprintf("%q", profile.Engine))
	case strings.TrimSpace(profile.File) == "":
		return refused("the profile names no database file")
	case strings.TrimSpace(profile.File) != profile.File:
		return refused("the file name has surrounding spaces")
	case !filepath.IsAbs(profile.File):
		return refused("the database file must be named by its full path, not " + profile.File)
	case strings.HasPrefix(profile.File, "file:") || profile.File == ":memory:":
		return refused("the profile must name a file, not a SQLite URI or an in-memory database")
	}
	return nil
}

// conn is one file's connection. It holds no SQLite connection of its own:
// every catalog read opens one and closes it (read.go), and every query tab
// owns one (query.go).
type conn struct {
	opts      Options
	path      string // absolute and cleaned
	name      string // the file's base name: the one database
	principal string
	firstSeen time.Time

	mu      sync.Mutex
	queries map[*querySession]bool
	closed  bool

	// hook runs between the steps of a catalog read; see hook.go.
	hook func(hookPoint)
}

func (c *conn) Close() error {
	for _, query := range c.close() {
		query.Close()
	}
	return nil
}

// close marks the connection closed and returns its query sessions, which
// take the lock themselves when they close.
func (c *conn) close() []*querySession {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	return slices.Collect(maps.Keys(c.queries))
}

func (c *conn) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// withDefaultDeadline bounds a call whose context has no deadline.
func (c *conn) withDefaultDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, c.opts.CallTimeout)
}

// checkDatabase refuses a request for a database other than the file: a
// SQLite connection has exactly one (§2 R1).
func (c *conn) checkDatabase(db model.DatabaseRef) *model.Error {
	if db.Name != c.name {
		return &model.Error{Kind: model.ErrNotFound, Message: fmt.Sprintf("this connection is the file %s; it has no database %q", c.path, db.Name)}
	}
	return nil
}

// fileDSN is the URI the driver opens the file with. mode=ro or mode=rw
// never creates a missing file; immutable is never set, because other
// programs may write the file while it is open. The driver reads the
// _pragma parameters and SQLite ignores them.
func fileDSN(path string, mode string, pragmas ...string) string {
	slashed := filepath.ToSlash(path)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed // C:/x becomes /C:/x, which SQLite reads as a drive on Windows
	}
	query := url.Values{"mode": {mode}}
	for _, pragma := range pragmas {
		query.Add("_pragma", pragma)
	}
	return "file://" + escapePath(slashed) + "?" + query.Encode()
}

// escapePath escapes what a URI path cannot hold as it is. SQLite decodes
// %HH itself.
func escapePath(path string) string {
	var b strings.Builder
	for i := 0; i < len(path); i++ {
		switch c := path[i]; c {
		case '%', '?', '#', ' ', '"', '<', '>', '\\', '^', '`', '{', '|', '}':
			fmt.Fprintf(&b, "%%%02X", c)
		default:
			if c < 0x20 || c == 0x7f {
				fmt.Fprintf(&b, "%%%02X", c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	return b.String()
}
