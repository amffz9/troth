package mysql

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"time"

	"troth/internal/model"
)

// This file opens and ends query tabs' sessions and answers the program's
// own questions on them; query_run.go runs the user's text. Each query tab has
// a login of its own, outside the catalog sessions (session.go): the user may
// change its database and its settings, open transactions and make temporary
// tables, and none of that may reach a read. Query sessions send one
// statement per call and take values as separate parameters, never written
// into the text.

var (
	_ model.QuerySession    = (*querySession)(nil)
	_ model.ParameterRunner = (*querySession)(nil)
)

type querySession struct {
	conn    *conn
	pool    *sql.DB // holds this one session only
	session *sql.Conn
	socket  *watchedSocket
	facts   *serverFacts // of the server this session reached, with its CONNECTION_ID()
	careful bool         // its settings are set again before every batch (query_run.go)

	closeOnce sync.Once
	closeErr  error
}

// OpenQuery logs in to db for one query tab. A careful session's
// transactions are read-only, and it waits for locks and runs a statement for
// a short time only.
func (c *conn) OpenQuery(ctx context.Context, db model.DatabaseRef, options model.QueryOptions) (model.QuerySession, error) {
	pool := c.newPool(db.Name, false)
	pool.SetMaxOpenConns(1)
	ctx, cancel := c.withDefaultDeadline(ctx)
	defer cancel()
	session, _, err := c.checkout(ctx, pool)
	if err != nil {
		pool.Close()
		return nil, err
	}
	query := &querySession{conn: c, pool: pool, session: session, socket: c.socketOf(session)}
	if !c.addQuery(query) {
		query.Close()
		return nil, errConnectionClosed
	}
	err = query.bounded(ctx, func(ctx context.Context) error {
		facts, err := c.factsOf(ctx, session)
		query.facts = facts
		return err
	})
	if err != nil {
		query.Close()
		return nil, err
	}
	if options.Careful {
		query.careful = true
		if err := query.beCareful(ctx); err != nil {
			query.Close()
			return nil, err
		}
	}
	return query, nil
}

// Careful settings: the session's transactions are read-only (the server
// then refuses changes to tables and structure, error 1792); a lock is waited
// for 10 seconds at most and a statement runs 60 seconds at most (MySQL:
// SELECT only).
const (
	carefulLockSeconds      = 10
	carefulStatementSeconds = 60
)

// beCareful sets the careful settings. It is done again before every batch,
// so that the session is read-only at the server whatever a batch before
// managed to set, independently of the gate that checks the text.
func (q *querySession) beCareful(ctx context.Context) error {
	for _, statement := range carefulStatements(q.facts.mariaDB) {
		if err := q.own(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func carefulStatements(mariaDB bool) []string {
	limit := fmt.Sprintf("SET SESSION max_execution_time = %d", carefulStatementSeconds*1000)
	if mariaDB {
		limit = fmt.Sprintf("SET SESSION max_statement_time = %d", carefulStatementSeconds)
	}
	return []string{
		"SET SESSION TRANSACTION READ ONLY",
		fmt.Sprintf("SET SESSION lock_wait_timeout = %d, SESSION innodb_lock_wait_timeout = %d", carefulLockSeconds, carefulLockSeconds),
		limit,
	}
}

// addQuery makes the connection close this session with itself.
func (c *conn) addQuery(query *querySession) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return false
	}
	if c.queries == nil {
		c.queries = map[*querySession]bool{}
	}
	c.queries[query] = true
	return true
}

func (c *conn) removeQuery(query *querySession) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.queries, query)
}

// Close ends the session at once, also under a running statement: the
// server ends the session when its socket closes, and rolls back what it
// held open.
func (q *querySession) Close() error {
	q.closeOnce.Do(func() {
		q.conn.removeQuery(q)
		if q.socket != nil {
			q.socket.Close()
		}
		q.closeErr = q.pool.Close()
		// Waits for a statement that is still being read, so nobody waits for this.
		go q.session.Close()
	})
	return q.closeErr
}

// ---------------------------------------------------------------- the program's own statements

// own runs a statement of the program.
func (q *querySession) own(ctx context.Context, text string) error {
	_, err := q.ask(ctx, text)
	return err
}

// ask runs a statement of the program and returns its result sets. An error
// leaves the session open: the caller decides whether it is still of use.
func (q *querySession) ask(ctx context.Context, text string) ([]resultSet, error) {
	ctx, cancel := q.conn.withDefaultDeadline(ctx)
	defer cancel()
	var sets []resultSet
	err := q.bounded(ctx, func(ctx context.Context) (err error) {
		sets, err = readAll(ctx, q.session, text)
		return err
	})
	return sets, err
}

// bounded runs work on the session and classifies its error. The driver is
// given a context that never ends, because it closes the connection when one
// does; when ctx ends and the work does not stop within Options.Grace, the
// session is closed under it.
func (q *querySession) bounded(ctx context.Context, work func(context.Context) error) error {
	socket := q.socket
	if socket == nil || socket.failure() != nil {
		return &model.Error{Kind: model.ErrInterrupted, Message: "the session has ended"}
	}
	done := make(chan error, 1)
	go func() { done <- work(context.WithoutCancel(ctx)) }()
	var err error
	select {
	case err = <-done:
	case <-socket.failed:
		err = <-done
	case <-ctx.Done():
		select {
		case err = <-done:
		case <-time.After(q.conn.opts.Grace):
			q.Close()
			<-done
			return &model.Error{Kind: model.ErrInterrupted, Message: "the session did not answer in time and was closed"}
		}
	}
	if failure := socket.failure(); failure != nil {
		return classify(context.Background(), callErrors{errorOrNone(err), failure}, phaseRead, nil, q.conn.password)
	}
	if err == nil {
		return nil
	}
	return classify(ctx, err, phaseRead, nil, q.conn.password)
}

func errorOrNone(err error) error {
	if err == nil {
		return errNoAnswer
	}
	return err
}

var errNoAnswer = fmt.Errorf("the answer did not arrive")

// SetDatabase moves the session to another database of the server.
func (q *querySession) SetDatabase(ctx context.Context, name string) error {
	return q.own(ctx, "USE "+quoteName(name))
}

func (q *querySession) Begin(ctx context.Context) error { return q.own(ctx, "START TRANSACTION") }

func (q *querySession) Commit(ctx context.Context) error { return q.own(ctx, "COMMIT") }

func (q *querySession) Rollback(ctx context.Context) error { return q.own(ctx, "ROLLBACK") }

// placeSQL asks where the session is. MariaDB says whether a transaction is
// open (@@in_transaction); MySQL says it only in the status flags of its
// answers, which Place reads from the driver (driver_state.go).
func placeSQL(mariaDB bool) string {
	inTransaction := "CAST(NULL AS SIGNED)"
	if mariaDB {
		inTransaction = "CAST(@@in_transaction AS SIGNED)"
	}
	return `SELECT CAST(DATABASE() AS CHAR) AS database_name, CAST(@@hostname AS CHAR) AS server_name,
 CAST(CURRENT_USER() AS CHAR) AS principal, CAST(CONNECTION_ID() AS SIGNED) AS session_id, ` + inTransaction + ` AS in_transaction`
}

// Place says where the session is and whether a transaction is open. MySQL
// has no nested transactions, so Transactions is 0 or 1. A transaction is
// never left unable to commit (a deadlock rolls the whole transaction back
// and ends it), and stopping a statement (KILL QUERY) undoes that statement
// only.
func (q *querySession) Place(ctx context.Context) (model.QueryPlace, error) {
	ctx, cancel := q.conn.withDefaultDeadline(ctx)
	defer cancel()
	var place model.QueryPlace
	err := q.bounded(ctx, func(ctx context.Context) error {
		sets, err := readAll(ctx, q.session, placeSQL(q.facts.mariaDB))
		if err != nil {
			return err
		}
		if len(sets) != 1 || len(sets[0].rows) != 1 {
			return invalidRead("the session did not say where it is")
		}
		f := fieldsOf("place", sets[0], 0)
		name := f.text("database_name")
		guid := q.facts.identity() + "/" + name
		place.Stamp = model.Stamp{
			Evidence:  model.DatabaseEvidence{Name: name, GUID: &guid, CreateDate: notRecorded, State: "ONLINE", ServerName: f.text("server_name")},
			Principal: f.text("principal"),
			SessionID: int(f.integer("session_id")),
			Coverage:  model.CoverageUnproven,
		}
		if f.isNull("database_name") {
			place.Stamp.Evidence.GUID = nil // the session is in no database
		}
		inTransaction := f.flag("in_transaction")
		if !q.facts.mariaDB {
			status, err := q.status()
			if err != nil {
				return err
			}
			inTransaction = status&statusInTransaction != 0
		}
		if inTransaction {
			place.Transactions = 1
		}
		return f.err
	})
	return place, err
}

// status returns the server's status flags after the last answer.
func (q *querySession) status() (uint16, error) {
	var status uint16
	err := q.session.Raw(func(driverConn any) (err error) {
		status, err = connStatus(driverConn)
		return err
	})
	return status, err
}

// rightsSQL asks for the login's privileges and whether the server would
// refuse changes anyway.
func rightsSQL(mariaDB bool) string {
	superReadOnly := "CAST(@@global.super_read_only AS SIGNED)"
	if mariaDB {
		superReadOnly = "CAST(0 AS SIGNED)"
	}
	return `SELECT CAST(DATABASE() AS CHAR) AS database_name, CAST(@@session.transaction_read_only AS SIGNED) AS session_read_only,
 CAST(@@global.read_only AS SIGNED) AS server_read_only, ` + superReadOnly + ` AS super_read_only`
}

// Rights lists what this login may change here, from its grants. When the
// server is read-only, only what that does not stop is listed (grants.go).
// The session's own read-only transactions do not count: the careful
// session sets them itself, and the login could set them back
// (model.QuerySession.Rights).
func (q *querySession) Rights(ctx context.Context) ([]string, error) {
	grantSets, err := q.ask(ctx, grantsSQL)
	if err != nil {
		return nil, err
	}
	stateSets, err := q.ask(ctx, rightsSQL(q.facts.mariaDB))
	if err != nil {
		return nil, err
	}
	if len(grantSets) != 1 || len(stateSets) != 1 || len(stateSets[0].rows) != 1 {
		return nil, invalidRead("the question about rights returned an unexpected answer")
	}
	granted, err := decodeGrants(grantSets[0])
	if err != nil {
		return nil, err
	}
	f := fieldsOf("rights", stateSets[0], 0)
	readOnly := f.flag("super_read_only") || f.flag("server_read_only") && !granted.isAdministrator()
	rights := granted.rights(f.text("database_name"), readOnly)
	return rights, f.err
}
