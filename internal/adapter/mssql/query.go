package mssql

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/golang-sql/sqlexp"
	mssqldrv "github.com/microsoft/go-mssqldb"

	"troth/internal/model"
)

// This file runs the user's own SQL. Each query tab has a login of its own,
// outside the sessions that read structure (session.go): the user may change
// its database and its settings, open transactions and make temporary tables,
// and none of that may reach a read.

var (
	_ model.QuerySession    = (*querySession)(nil)
	_ model.ParameterRunner = (*querySession)(nil)
)

type querySession struct {
	conn    *conn
	pool    *sql.DB // holds this one session only
	session *sql.Conn
	socket  *watchedSocket

	closeOnce sync.Once
	closeErr  error
}

// OpenQuery logs in to db for one query tab.
func (c *conn) OpenQuery(ctx context.Context, db model.DatabaseRef, options model.QueryOptions) (model.QuerySession, error) {
	pool, err := c.newPool(db.Name)
	if err != nil {
		return nil, err
	}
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
	if options.Careful {
		if err := query.own(ctx, carefulSQL); err != nil {
			query.Close()
			return nil, err
		}
	}
	return query, nil
}

var errConnectionClosed = &model.Error{Kind: model.ErrOther, Message: "the connection is closed"}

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

// Close ends the session at once, also under a running batch: without its
// socket, the driver would first wait for the server to confirm a cancel.
func (q *querySession) Close() error {
	q.closeOnce.Do(func() {
		q.conn.removeQuery(q)
		if q.socket != nil {
			q.socket.Close()
		}
		q.closeErr = q.pool.Close()
		// Waits for a batch that is still being read, so nobody waits for this.
		go q.session.Close()
	})
	return q.closeErr
}

// ---------------------------------------------------------------- the program's own statements

// own runs a statement of the program and returns the first error.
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

// bounded runs work that uses the session and classifies its error. When ctx
// ends and the driver does not stop within its own limit and Options.Grace,
// the session is closed under it.
func (q *querySession) bounded(ctx context.Context, work func(context.Context) error) error {
	socket := q.socket
	if socket == nil || socket.failure() != nil {
		return &model.Error{Kind: model.ErrInterrupted, Message: "the session has ended"}
	}
	workCtx, stopWork := context.WithCancel(ctx)
	defer stopWork()
	go endReadOnSocketFailure(workCtx, stopWork, socket)
	done := make(chan error, 1)
	go func() { done <- work(workCtx) }()

	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		select {
		case err = <-done:
		case <-time.After(cancelConfirmedWithin + q.conn.opts.Grace):
			q.Close()
			return &model.Error{Kind: model.ErrInterrupted, Message: "the server did not answer the request to stop; the session was closed"}
		}
	}
	if failure := socket.failure(); failure != nil {
		err = batchErrors{errorOrNone(err), failure}
		return classify(context.Background(), err, phaseRead, nil, q.conn.password)
	}
	if err == nil {
		return nil
	}
	return classify(ctx, err, phaseRead, nil, q.conn.password)
}

// cancelConfirmedWithin is how long the driver waits for the server to confirm
// a cancel (go-mssqldb v1.12.0, token.go cancelDrainTimeout).
const cancelConfirmedWithin = 5 * time.Second

var errNoAnswer = errors.New("the answer did not arrive")

func errorOrNone(err error) error {
	if err == nil {
		return errNoAnswer
	}
	return err
}

func (q *querySession) SetDatabase(ctx context.Context, name string) error {
	return q.own(ctx, "USE "+bracketed(name)+";")
}

// TableNamed implements model.NameAsker. The server resolves the name as it
// would in a statement of this session: in the default schema of whom the
// session acts as, then in dbo.
func (q *querySession) TableNamed(ctx context.Context, name string) (string, error) {
	quoted := "N'" + strings.ReplaceAll(bracketed(name), "'", "''") + "'"
	sets, err := q.ask(ctx, "SELECT CAST(OBJECT_ID("+quoted+") AS bigint) AS object_id;")
	if err != nil {
		return "", err
	}
	if len(sets) != 1 || len(sets[0].rows) != 1 {
		return "", invalidRead("what the name means came back in another form")
	}
	f := fieldsOf("name", sets[0], 0)
	if f.isNull("object_id") {
		return "", f.err
	}
	id := idText(f.integer("object_id"))
	return id, f.err
}

func bracketed(name string) string { return "[" + strings.ReplaceAll(name, "]", "]]") + "]" }

func (q *querySession) Begin(ctx context.Context) error { return q.own(ctx, "BEGIN TRANSACTION;") }

// Commit ends every level: a COMMIT inside a nested transaction keeps nothing.
func (q *querySession) Commit(ctx context.Context) error {
	return q.own(ctx, "WHILE @@TRANCOUNT > 0 COMMIT TRANSACTION;")
}

func (q *querySession) Rollback(ctx context.Context) error {
	return q.own(ctx, "IF @@TRANCOUNT > 0 ROLLBACK TRANSACTION;")
}

func (q *querySession) Place(ctx context.Context) (model.QueryPlace, error) {
	sets, err := q.ask(ctx, placeSQL)
	if err != nil {
		return model.QueryPlace{}, err
	}
	// A session with NOEXEC, PARSEONLY, FMTONLY or SHOWPLAN on runs nothing.
	if len(sets) != 2 || len(sets[0].rows) != 1 || len(sets[1].rows) != 1 {
		return model.QueryPlace{}, invalidRead("the session does not answer what it holds; a setting such as NOEXEC or SHOWPLAN is on")
	}
	stamp, err := decodeStamp(sets[1])
	if err != nil {
		return model.QueryPlace{}, err
	}
	f := fieldsOf("transactions", sets[0], 0)
	place := model.QueryPlace{Stamp: stamp, Transactions: int(f.integer("open_transactions")),
		OnlyRollback: f.integer("state") == -1, CancelRollsBack: f.flag("cancel_rolls_back")}
	return place, f.err
}

func (q *querySession) Rights(ctx context.Context) ([]string, error) {
	sets, err := q.ask(ctx, rightsSQL)
	if err != nil {
		return nil, err
	}
	if len(sets) != 1 {
		return nil, invalidRead("the question about rights returned %d result sets", len(sets))
	}
	var rights []string
	err = each("rights", sets[0], func(f *fields) error {
		rights = append(rights, f.text("what"))
		return nil
	})
	return rights, err
}

// ---------------------------------------------------------------- the user's batch

// Run reads a batch in the driver's message mode, like readAll (batch.go), and
// hands over everything as it arrives.
func (q *querySession) Run(ctx context.Context, batch string, receive model.QueryReceiver) error {
	return q.RunWith(ctx, model.QueryBatch{Text: batch}, receive)
}

// RunWith is Run with parameters. A batch with parameters goes through
// sp_executesql, which the driver does by itself (driverArguments).
func (q *querySession) RunWith(ctx context.Context, batch model.QueryBatch, receive model.QueryReceiver) error {
	args, err := driverArguments(batch.Parameters)
	if err != nil {
		return err
	}
	return q.bounded(ctx, func(ctx context.Context) error {
		messages := &sqlexp.ReturnMessage{}
		rows, err := q.session.QueryContext(ctx, batch.Text, append([]any{messages}, args...)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		reader := batchReader{receive: receive, rows: rows, password: q.conn.password}
		for more := true; more; {
			switch message := messages.Message(ctx).(type) {
			case sqlexp.MsgNext:
				err = reader.result()
				more = err == nil
			case sqlexp.MsgNextResultSet:
				more = rows.NextResultSet()
			default:
				reader.message(message)
			}
		}
		if err == nil {
			err = rows.Err()
		}
		if err != nil || ctx.Err() != nil {
			for _, late := range queuedErrors(messages) {
				reader.message(sqlexp.MsgError{Error: late})
			}
		}
		var fromServer mssqldrv.Error
		if err != nil && errors.As(err, &fromServer) && !reader.said(fromServer) {
			reader.message(sqlexp.MsgError{Error: fromServer})
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	})
}

// batchReader hands one batch's answer to its receiver.
type batchReader struct {
	receive  model.QueryReceiver
	rows     *sql.Rows
	password string

	inResult bool // the next row count belongs to a result, not to a change
	errors   []mssqldrv.Error
}

func (r *batchReader) said(next mssqldrv.Error) bool {
	for _, known := range r.errors {
		if known.Number == next.Number && known.LineNo == next.LineNo && known.Message == next.Message {
			return true
		}
	}
	return false
}

// result hands over one result: its columns, also when it has no rows, then
// its rows.
func (r *batchReader) result() error {
	types, err := r.rows.ColumnTypes()
	if err != nil {
		return err
	}
	columns := make([]model.QueryColumn, len(types))
	show := make([]valueText, len(types))
	for i, columnType := range types {
		columns[i], show[i] = describeColumn(columnType)
	}
	r.inResult = true
	r.receive.Columns(columns)

	scanned := make([]any, len(types))
	pointers := make([]any, len(types))
	for i := range scanned {
		pointers[i] = &scanned[i]
	}
	wanted := true
	for r.rows.Next() {
		if !wanted {
			continue
		}
		if err := r.rows.Scan(pointers...); err != nil {
			return err
		}
		values := make([]model.QueryValue, len(scanned))
		for i, value := range scanned {
			if value != nil {
				text := show[i](value)
				values[i] = &text
			}
		}
		wanted = r.receive.Row(values)
	}
	return r.rows.Err()
}

// Numbers of notices that the server sends for its own purposes.
const (
	noticeDatabase = 5701 // Changed database context to 'x'.
	noticeLanguage = 5703 // Changed language setting to x.
)

func (r *batchReader) message(raw sqlexp.RawMessage) {
	switch message := raw.(type) {
	case sqlexp.MsgRowsAffected:
		if !r.inResult {
			r.receive.Affected(message.Count)
		}
		r.inResult = false
	case sqlexp.MsgNotice:
		notice, ok := message.Message.(mssqldrv.Error)
		switch {
		case !ok:
			r.receive.Message(model.QueryMessage{Text: r.clean(message.Message.String())})
		case notice.Number == noticeDatabase:
			r.receive.Database(databaseIn(notice.Message))
		case notice.Number != noticeLanguage:
			r.receive.Message(r.serverMessage(notice, false))
		}
	case sqlexp.MsgError:
		if problem, ok := serverError(message.Error); ok {
			r.errors = append(r.errors, problem)
			r.receive.Message(r.serverMessage(problem, true))
		}
	}
}

func (r *batchReader) serverMessage(said mssqldrv.Error, isError bool) model.QueryMessage {
	return model.QueryMessage{Text: r.clean(said.Message), Error: isError, Number: int(said.Number),
		Line: int(said.LineNo), Procedure: said.ProcName}
}

func (r *batchReader) clean(text string) string {
	if r.password == "" {
		return text
	}
	return strings.ReplaceAll(text, r.password, "[password removed]")
}

// databaseIn takes the name out of notice 5701. Its words depend on the
// session's language; the name always stands between the outermost quotes.
func databaseIn(text string) string {
	first, last := strings.IndexByte(text, '\''), strings.LastIndexByte(text, '\'')
	if first < 0 || last <= first {
		return ""
	}
	return text[first+1 : last]
}
