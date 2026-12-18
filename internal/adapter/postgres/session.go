package postgres

import (
	"context"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"troth/internal/model"
)

// Sessions (§8): one per database, logged in to that database directly. A
// PostgreSQL session cannot move to another database, so a session can never
// answer for the wrong one; the stamp checks it all the same (read.go). Calls
// for the same database take turns on it. A session that has been idle for
// Options.CatalogIdleTimeout is logged out, and the next call logs in again.
// Nothing a read relies on is carried over from the last use: every read sets
// what it needs inside its own transaction (statements.go).

// session is one login.
type session struct {
	pg       *pgconn.PgConn
	socket   *watchedSocket
	link     linkEvidence
	database string
	features *serverFeatures // what the server behind this session has; nil until asked (read.go)

	idleTimer *time.Timer // set while the session waits in its pool
	// stillWorking is set when runOn gave up on work that still reads from
	// the driver's connection; it is closed when that work has ended.
	stillWorking chan struct{}
	closeOnce    sync.Once
}

// close ends the login at once. The socket is closed first, so that nothing
// waits for the server. The driver's connection is closed by one goroutine
// only: a read that fails closes it too, and two closes at once panic. So
// while work still reads, it is closed once the work has ended.
func (s *session) close() {
	s.closeOnce.Do(func() {
		if s.socket != nil {
			s.socket.Close()
		}
		if working := s.stillWorking; working != nil {
			go func() {
				<-working
				s.pg.Close(context.Background())
			}()
			return
		}
		s.pg.Close(context.Background())
	})
}

// catalogPool keeps the sessions that read one database's structure.
type catalogPool struct {
	conn     *conn
	database string
	turns    chan struct{} // one per session that may exist at once

	mu     sync.Mutex
	idle   []*session
	closed bool
}

func newCatalogPool(c *conn, database string) *catalogPool {
	return &catalogPool{conn: c, database: database, turns: make(chan struct{}, c.opts.PoolSize)}
}

// take returns a session, logging in when none is idle. kept is true for one
// that was idle, which may have died unnoticed.
func (p *catalogPool) take(ctx context.Context) (s *session, kept bool, err error) {
	select {
	case p.turns <- struct{}{}:
	case <-ctx.Done():
		return nil, false, &model.Error{Kind: model.ErrDeadline, Message: "no session became available before the deadline"}
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		<-p.turns
		return nil, false, errConnectionClosed
	}
	if n := len(p.idle); n > 0 {
		s = p.idle[n-1]
		p.idle = p.idle[:n-1]
		s.idleTimer.Stop() // if it already fired, expire finds the session gone
		p.mu.Unlock()
		return s, true, nil
	}
	p.mu.Unlock()
	s, attempt, err := p.conn.transport.connect(ctx, p.database, p.conn.profile.User, p.conn.password)
	if err != nil {
		<-p.turns
		return nil, false, classify(ctx, err, phaseConnect, attempt, p.conn.password)
	}
	return s, false, nil
}

// give returns a session that was taken. A session that is not known to be
// clean is logged out instead of kept.
func (p *catalogPool) give(s *session, clean bool) {
	defer func() { <-p.turns }()
	p.mu.Lock()
	if !clean || p.closed || s.pg.IsClosed() || s.socket.failure() != nil {
		p.mu.Unlock()
		s.close()
		return
	}
	p.idle = append(p.idle, s)
	s.idleTimer = time.AfterFunc(p.conn.opts.CatalogIdleTimeout, func() { p.expire(s) })
	p.mu.Unlock()
}

// expire logs out a session that has been idle long enough, unless it was
// taken meanwhile.
func (p *catalogPool) expire(s *session) {
	p.mu.Lock()
	for i, idle := range p.idle {
		if idle == s {
			p.idle = append(p.idle[:i], p.idle[i+1:]...)
			p.mu.Unlock()
			s.close()
			return
		}
	}
	p.mu.Unlock()
}

// idleCount is the number of sessions waiting, for tests.
func (p *catalogPool) idleCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.idle)
}

// close logs out every idle session. Sessions in use are logged out when
// they are given back.
func (p *catalogPool) close() {
	p.mu.Lock()
	idle := p.idle
	p.idle, p.closed = nil, true
	p.mu.Unlock()
	for _, s := range idle {
		s.idleTimer.Stop()
		s.close()
	}
}

// poolFor returns the pool for database, creating it on first use.
func (c *conn) poolFor(database string) (*catalogPool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errConnectionClosed
	}
	if pool, ok := c.pools[database]; ok {
		return pool, nil
	}
	pool := newCatalogPool(c, database)
	c.pools[database] = pool
	return pool, nil
}

// idleSessionAnswersWithin is how long a session that was kept open gets to
// answer before it is taken for dead. The empty statement it is sent needs no
// lock and reads nothing.
const idleSessionAnswersWithin = 5 * time.Second

// withSession runs work on database's session and returns a classified
// error. Every public call uses exactly one session, so the default deadline
// set here is the one deadline of that call.
func (c *conn) withSession(ctx context.Context, database string, work func(context.Context, *session) error) error {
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
	s, err := c.liveSession(ctx, pool)
	if err != nil {
		return err
	}
	err = c.runOn(ctx, s, work)
	pool.give(s, err == nil || c.stillClean(s, err))
	return err
}

// liveSession takes a session and, if it was kept, makes sure it still
// answers: it may have died unnoticed, for example while the computer slept.
// Nothing has been read at that point, so a dead one is replaced by a new
// login, once.
func (c *conn) liveSession(ctx context.Context, pool *catalogPool) (*session, error) {
	for firstTry := true; ; firstTry = false {
		s, kept, err := pool.take(ctx)
		if err != nil || !kept {
			return s, err
		}
		limit, cancel := context.WithTimeout(ctx, idleSessionAnswersWithin)
		err = c.runOn(limit, s, func(ctx context.Context, s *session) error { return s.pg.Ping(ctx) })
		cancel()
		if err == nil {
			return s, nil
		}
		pool.give(s, false)
		if !firstTry || ctx.Err() != nil {
			return nil, err
		}
	}
}

// stillClean reports whether a session can be kept after work failed: only
// when the server answered with an error and the transaction it left can be
// rolled back at once.
func (c *conn) stillClean(s *session, err error) bool {
	if stateOf(err) == "" || s.pg.IsClosed() || s.pg.IsBusy() {
		return false
	}
	if s.pg.TxStatus() == 'I' {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), idleSessionAnswersWithin)
	defer cancel()
	return s.pg.Exec(ctx, "ROLLBACK").Close() == nil && s.pg.TxStatus() == 'I'
}

// runOn does work on a session and returns a classified error. It ends at
// ctx's deadline plus Options.Grace whatever the network does: past that, the
// socket is closed (§5.1). pgconn itself ends a read when ctx ends, by setting
// a deadline on the socket, and then closes the session.
func (c *conn) runOn(ctx context.Context, s *session, work func(context.Context, *session) error) error {
	if s.socket == nil || s.socket.failure() != nil || s.pg.IsClosed() {
		return &model.Error{Kind: model.ErrInterrupted, Message: "the session has ended"}
	}
	workCtx, stopWork := context.WithCancel(ctx)
	defer stopWork()
	go endWorkOnSocketFailure(workCtx, stopWork, s.socket)
	done := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		done <- work(workCtx, s)
	}()

	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		select {
		case err = <-done:
		case <-time.After(c.opts.Grace):
			// The work still reads from the driver's connection, so close
			// waits for it to end before closing that (close).
			s.stillWorking = finished
			s.close()
			return &model.Error{Kind: model.ErrDeadline, Message: "the call did not finish before its deadline; the session was closed"}
		}
	}
	if err == nil {
		return nil
	}
	if failure := s.socket.failure(); failure != nil && ctx.Err() == nil && stateOf(err) == "" {
		err = failure // the driver reports a closed socket in its own words
	}
	return classify(ctx, err, phaseRead, nil, c.password)
}

// endWorkOnSocketFailure cancels the work as soon as the socket fails, so a
// read never waits for the deadline on a connection that is gone.
func endWorkOnSocketFailure(workCtx context.Context, stopWork context.CancelFunc, socket *watchedSocket) {
	select {
	case <-socket.failed:
		stopWork()
	case <-workCtx.Done():
	}
}

func (c *conn) withDefaultDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, c.opts.CallTimeout)
}
