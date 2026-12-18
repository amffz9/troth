package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"time"

	sqlitedrv "modernc.org/sqlite"

	"troth/internal/model"
)

// This file runs the user's own SQL. Each query tab has a connection of its
// own, never used for the catalog: the user may open transactions, make
// temporary tables and ATTACH other files there, and none of that may reach a
// read. Attached files live only in that session; the catalog never lists
// them.
//
// A session of a writable database opens the file read-write (mode=rw, which
// never creates it). A careful session, for a read-only database, opens it
// read-only (mode=ro) with PRAGMA query_only on, and refuses ATTACH, which
// could make a file or open one for writing, and any change of query_only.
// Both turn foreign_keys on, as the user expects of a database that declares
// them.

var (
	_ model.QuerySession    = (*querySession)(nil)
	_ model.ParameterRunner = (*querySession)(nil)
)

type querySession struct {
	conn    *conn
	pool    *sql.DB // holds this one connection only
	session *sql.Conn
	handle  *handle
	careful bool

	closing   chan struct{} // closed by Close
	closeOnce sync.Once
	closed    chan struct{} // closed once the connection is closed
}

// OpenQuery opens the file for one query tab and proves that it is a
// database.
func (c *conn) OpenQuery(ctx context.Context, db model.DatabaseRef, options model.QueryOptions) (model.QuerySession, error) {
	if c.isClosed() {
		return nil, errConnectionClosed
	}
	if err := c.checkDatabase(db); err != nil {
		return nil, err
	}
	if err := checkFile(c.path); err != nil {
		return nil, err
	}
	ctx, cancel := c.withDefaultDeadline(ctx)
	defer cancel()
	mode, wait := "rw", c.opts.QueryLockTimeout
	pragmas := []string{"foreign_keys(1)"}
	if options.Careful {
		mode, wait = "ro", c.opts.CarefulLockTimeout
		pragmas = append(pragmas, "query_only(1)")
	}
	pragmas = append(pragmas, fmt.Sprintf("busy_timeout(%d)", wait.Milliseconds()))
	pool, err := sql.Open("sqlite", fileDSN(c.path, mode, pragmas...))
	if err != nil {
		return nil, classify(ctx, err)
	}
	pool.SetMaxOpenConns(1)
	session, err := pool.Conn(ctx)
	if err != nil {
		pool.Close()
		return nil, classify(ctx, err)
	}
	q := &querySession{conn: c, pool: pool, session: session, careful: options.Careful, closing: make(chan struct{}), closed: make(chan struct{})}
	if err := q.prepare(ctx); err != nil {
		q.Close()
		return nil, err
	}
	if !c.addQuery(q) {
		q.Close()
		return nil, errConnectionClosed
	}
	return q, nil
}

// prepare reads the header, which fails for a file that is not a database,
// reaches the handle and, in a careful session, sets the authorizer.
func (q *querySession) prepare(ctx context.Context) error {
	var version int64
	if err := q.session.QueryRowContext(ctx, schemaVersionSQL).Scan(&version); err != nil {
		return classify(ctx, err)
	}
	return q.session.Raw(func(driverConn any) error {
		var err error
		if q.handle, err = handleOf(driverConn); err != nil {
			return err
		}
		if !q.careful {
			return nil
		}
		registerer, ok := driverConn.(sqlitedrv.AuthorizerRegisterer)
		if !ok {
			return &model.Error{Kind: model.ErrOther, Message: "the SQLite driver cannot refuse ATTACH, so a careful session cannot be opened"}
		}
		return registerer.RegisterAuthorizer(carefulAuthorizer)
	})
}

// carefulAuthorizer refuses what could write in a careful session although
// the file is open read-only: ATTACH, which may create a file or open one for
// writing, and turning query_only off.
func carefulAuthorizer(action sqlitedrv.AuthorizerActionCode, arg1, arg2, _, _ string) sqlitedrv.AuthorizerReturnCode {
	switch {
	case action == sqlitedrv.AuthAttach:
		return sqlitedrv.AuthorizerDeny
	case action == sqlitedrv.AuthPragma && strings.EqualFold(arg1, "query_only") && arg2 != "":
		return sqlitedrv.AuthorizerDeny
	}
	return sqlitedrv.AuthorizerOK
}

func (c *conn) addQuery(q *querySession) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return false
	}
	if c.queries == nil {
		c.queries = map[*querySession]bool{}
	}
	c.queries[q] = true
	return true
}

func (c *conn) removeQuery(q *querySession) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.queries, q)
}

// Close interrupts what runs and closes the connection, which rolls back an
// open transaction. It waits for the run to end, at most as long as a
// statement can wait for a lock, so that the file is no longer held when it
// returns.
func (q *querySession) Close() error {
	q.closeOnce.Do(func() {
		close(q.closing)
		q.conn.removeQuery(q)
		if q.handle != nil {
			q.handle.interrupt()
		}
		go func() {
			q.session.Close() // waits for a run in progress
			q.pool.Close()
			close(q.closed)
		}()
	})
	select {
	case <-q.closed:
	case <-time.After(q.conn.opts.QueryLockTimeout + time.Second):
	}
	return nil
}

func (q *querySession) isClosing() bool {
	select {
	case <-q.closing:
		return true
	default:
		return false
	}
}

var errSessionEnded = &model.Error{Kind: model.ErrInterrupted, Message: "the session has ended"}

// Place reads where the session stands: the file's evidence, and whether a
// transaction is open. Nothing is asked of the file, so no lock is waited for.
func (q *querySession) Place(ctx context.Context) (model.QueryPlace, error) {
	if q.isClosing() {
		return model.QueryPlace{}, errSessionEnded
	}
	evidence, err := q.conn.evidence()
	if err != nil {
		return model.QueryPlace{}, err
	}
	var open bool
	if err := q.session.Raw(func(any) error { open = q.handle.inTransaction(); return nil }); err != nil {
		return model.QueryPlace{}, errSessionEnded
	}
	place := model.QueryPlace{Stamp: model.Stamp{Evidence: evidence, Principal: q.conn.principal, Coverage: model.CoverageFull}}
	if open {
		place.Transactions = 1
		// An INSERT, UPDATE or DELETE that is interrupted inside a
		// transaction rolls the whole transaction back (sqlite3_interrupt).
		place.CancelRollsBack = true
	}
	return place, nil
}

// SetDatabase is not possible: the session is the file. Another file can be
// attached with ATTACH in a writable session; its objects are then named
// with its schema name.
func (q *querySession) SetDatabase(ctx context.Context, name string) error {
	return &model.Error{Kind: model.ErrOther, Message: "a SQLite session is the file " + q.conn.path + " and cannot move to another database; ATTACH a file to name its objects instead"}
}

func (q *querySession) Begin(ctx context.Context) error { return q.own(ctx, "BEGIN") }

func (q *querySession) Commit(ctx context.Context) error { return q.ifOpen(ctx, "COMMIT") }

func (q *querySession) Rollback(ctx context.Context) error { return q.ifOpen(ctx, "ROLLBACK") }

// ifOpen ends the transaction if one is open.
func (q *querySession) ifOpen(ctx context.Context, text string) error {
	var open bool
	if err := q.session.Raw(func(any) error { open = q.handle.inTransaction(); return nil }); err != nil {
		return errSessionEnded
	}
	if !open {
		return nil
	}
	return q.own(ctx, text)
}

// own runs a statement of the program.
func (q *querySession) own(ctx context.Context, text string) error {
	if q.isClosing() {
		return errSessionEnded
	}
	ctx, cancel := q.conn.withDefaultDeadline(ctx)
	defer cancel()
	if _, err := q.session.ExecContext(ctx, text); err != nil {
		return classify(ctx, err)
	}
	return nil
}

// Rights says whether this user may write the file and make files beside it
// (identity.go). An empty list means that the file is read-only on disk.
func (q *querySession) Rights(ctx context.Context) ([]string, error) {
	if q.isClosing() {
		return nil, errSessionEnded
	}
	rights := writable(q.conn.path)
	if rights == nil {
		rights = []string{}
	}
	return rights, nil
}
