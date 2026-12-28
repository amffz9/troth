package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"

	"troth/internal/model"
)

// This file runs the user's own SQL. Each query tab has a login of its own,
// outside the sessions that read structure (session.go): the user may change
// its settings, open transactions and make temporary tables, and none of that
// may reach a read.
//
// A batch is sent as one simple-protocol Query message, exactly as written:
// the server runs its statements one after another and stops at the first
// error. The answer is read message by message (exchange) and handed over in
// the order it came. When the call's context ends, a cancel request is sent
// on a connection of its own, as the protocol has it; the session stays
// usable unless the server does not answer that either.

var (
	_ model.QuerySession    = (*querySession)(nil)
	_ model.ParameterRunner = (*querySession)(nil)
)

type querySession struct {
	conn     *conn
	database string
	session  *session
	systemID *string // the cluster's system identifier, read when the session opened, if the login may
	types    *typeNames
	careful  bool // read-only is asserted again before every batch (beCareful)

	mu        sync.Mutex
	lastStamp model.Stamp // of the last Place that could ask the server

	closeOnce sync.Once
	// The driver's connection must be closed by one goroutine only: a read
	// that fails closes it too (pgconn's asyncClose), and two closes at once
	// panic. So while an exchange runs, Close closes the socket only, and
	// the exchange closes the connection when it has ended (useMu, using).
	useMu     sync.Mutex
	using     bool
	closed    atomic.Bool
	abandoned atomic.Bool // closed because the server did not answer a cancel request
}

// cancelConfirmedWithin is how long a cancel request may take, and then how
// long the answer to the cancelled batch may take to end, before the session
// is closed under it.
const cancelConfirmedWithin = 5 * time.Second

// OpenQuery logs in to db for one query tab.
func (c *conn) OpenQuery(ctx context.Context, db model.DatabaseRef, options model.QueryOptions) (model.QuerySession, error) {
	ctx, cancel := c.withDefaultDeadline(ctx)
	defer cancel()
	s, attempt, err := c.transport.connect(ctx, db.Name, c.profile.User, c.password)
	if err != nil {
		return nil, classify(ctx, err, phaseConnect, attempt, c.password)
	}
	query := &querySession{conn: c, database: db.Name, session: s, types: newTypeNames()}
	if !c.addQuery(query) {
		query.Close()
		return nil, errConnectionClosed
	}
	if err := query.prepare(ctx, options); err != nil {
		query.Close()
		return nil, err
	}
	return query, nil
}

// prepare reads what the session needs to describe itself, and makes it
// careful when asked.
func (q *querySession) prepare(ctx context.Context, options model.QueryOptions) error {
	sets, err := q.ask(ctx, featuresSQL)
	if err != nil {
		return err
	}
	if len(sets) != 1 || len(sets[0].rows) != 1 {
		return invalidRead("the question about the server's features returned %d result sets", len(sets))
	}
	f := fieldsOf("features", sets[0], 0)
	canReadSystemID := f.flag("can_read_system_identifier")
	if f.err != nil {
		return f.err
	}
	if canReadSystemID {
		sets, err := q.ask(ctx, `SELECT s.system_identifier::text AS system_identifier FROM pg_catalog.pg_control_system() AS s`)
		if err != nil {
			return err
		}
		if len(sets) != 1 || len(sets[0].rows) != 1 {
			return invalidRead("the system identifier came back in %d result sets", len(sets))
		}
		q.systemID = fieldsOf("system identifier", sets[0], 0).textOrNil("system_identifier")
	}
	if _, err := q.place(ctx); err != nil {
		return err
	}
	if options.Careful {
		q.careful = true
		if err := q.own(ctx, carefulSQL); err != nil {
			return err
		}
	}
	return nil
}

// beCareful makes sure, before a batch of a careful session, that the
// session is read-only at the server, whatever a batch before managed to
// set: outside a transaction its settings are set again; inside one, the
// transaction must be read-only. This holds independently of the gate that
// checks the text. A failed transaction runs nothing, so it is left alone.
func (q *querySession) beCareful(ctx context.Context) error {
	switch q.session.pg.TxStatus() {
	case 'I':
		return q.own(ctx, carefulSQL)
	case 'T':
		sets, err := q.ask(ctx, "SELECT pg_catalog.current_setting('transaction_read_only') AS read_only")
		if err != nil {
			return err
		}
		if len(sets) != 1 || len(sets[0].rows) != 1 || sets[0].rows[0][0] == nil || *sets[0].rows[0][0] != "on" {
			return &model.Error{Kind: model.ErrOther, Message: "the open transaction is not read-only, and this database is read-only in Troth; roll it back first"}
		}
	}
	return nil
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

// Close ends the session at once, also under a running batch. The server
// rolls back what is open when the connection ends.
func (q *querySession) Close() error {
	q.closeOnce.Do(func() {
		q.useMu.Lock()
		q.closed.Store(true)
		using := q.using
		q.useMu.Unlock()
		q.conn.removeQuery(q)
		q.session.socket.Close()
		if !using { // no exchange can begin now, so this is the only close
			go q.session.pg.Close(context.Background())
		}
	})
	return nil
}

// use marks an exchange as running, unless the session is closed. done ends
// it, and closes the driver's connection if Close came meanwhile.
func (q *querySession) use() bool {
	q.useMu.Lock()
	defer q.useMu.Unlock()
	if q.closed.Load() {
		return false
	}
	q.using = true
	return true
}

func (q *querySession) done() {
	q.useMu.Lock()
	defer q.useMu.Unlock()
	q.using = false
	if q.closed.Load() {
		q.session.pg.Close(context.Background()) // after the exchange's own reads, never beside them
	}
}

// ---------------------------------------------------------------- the exchange

// exchange sends one Query message and hands every message of the answer to
// handle, up to ReadyForQuery. When ctx ends first, a cancel request is sent;
// if the answer then still does not end, the session is closed.
func (q *querySession) exchange(ctx context.Context, text string, handle func(pgproto3.BackendMessage) error) error {
	return q.exchangeMessages(ctx, []pgproto3.FrontendMessage{&pgproto3.Query{String: text}}, handle)
}

// exchangeMessages is exchange for any messages that end in one
// ReadyForQuery: a Query, or the extended protocol's messages up to a Sync.
func (q *querySession) exchangeMessages(ctx context.Context, messages []pgproto3.FrontendMessage, handle func(pgproto3.BackendMessage) error) error {
	s := q.session
	if !q.use() {
		return &model.Error{Kind: model.ErrInterrupted, Message: "the session has ended"}
	}
	defer q.done()
	if s.socket.failure() != nil || s.pg.IsClosed() {
		return &model.Error{Kind: model.ErrInterrupted, Message: "the session has ended"}
	}
	if ctx.Err() != nil {
		return &model.Error{Kind: model.ErrDeadline, Message: "the deadline had passed before the statement was sent"}
	}
	finished := make(chan struct{})
	defer close(finished)
	go q.cancelWhenDone(ctx, finished)

	frontend := s.pg.Frontend()
	for _, message := range messages {
		frontend.Send(message)
	}
	if err := frontend.Flush(); err != nil {
		return q.lost(err)
	}
	var handleErr error
	for {
		message, err := s.pg.ReceiveMessage(context.Background())
		if err != nil {
			return q.lost(err)
		}
		switch message.(type) {
		case *pgproto3.ReadyForQuery:
			if ctx.Err() != nil {
				return &model.Error{Kind: model.ErrDeadline, Message: "the call did not finish before its deadline; the statement was cancelled"}
			}
			return handleErr
		case *pgproto3.CopyInResponse:
			// The program has no data to send. Refusing ends the COPY with an
			// error, which the handler hears like any other.
			frontend.Send(&pgproto3.CopyFail{Message: "COPY FROM STDIN is not supported in Troth"})
			if err := frontend.Flush(); err != nil {
				return q.lost(err)
			}
			continue
		case *pgproto3.CopyBothResponse:
			// Only a replication connection sends this; it cannot be read here.
			q.Close()
			return &model.Error{Kind: model.ErrInterrupted, Message: "the server began a replication stream, which Troth cannot read; the session was closed"}
		}
		if handleErr == nil {
			handleErr = handle(message)
		}
	}
}

// cancelWhenDone sends a cancel request when ctx ends before the exchange
// does, and closes the session if the exchange still does not end.
func (q *querySession) cancelWhenDone(ctx context.Context, finished <-chan struct{}) {
	select {
	case <-finished:
		return
	case <-ctx.Done():
	}
	cancelCtx, cancel := context.WithTimeout(context.Background(), cancelConfirmedWithin)
	// The request travels on a new connection, through the same dialer and TLS
	// check as the session's own (transport.go).
	_ = q.session.pg.CancelRequest(cancelCtx)
	cancel()
	select {
	case <-finished:
	case <-time.After(cancelConfirmedWithin + q.conn.opts.Grace):
		q.abandoned.Store(true)
		q.Close()
	}
}

// lost describes a session that broke during an exchange.
func (q *querySession) lost(err error) error {
	switch {
	case q.abandoned.Load():
		return &model.Error{Kind: model.ErrInterrupted, Message: "the server did not answer the request to stop; the session was closed"}
	case q.closed.Load():
		return &model.Error{Kind: model.ErrInterrupted, Message: "the session was closed"}
	}
	if failure := q.session.socket.failure(); failure != nil {
		err = failure
	}
	q.Close()
	if isSocketFailure(err) {
		return &model.Error{Kind: model.ErrInterrupted, Message: "the connection was lost (" + describeSocketFailure(err) + ")"}
	}
	return &model.Error{Kind: model.ErrInterrupted, Message: "the session ended: " + strings.ReplaceAll(err.Error(), q.conn.password, "[password removed]")}
}

// ---------------------------------------------------------------- the program's own statements

// ask runs statements of the program and returns the result of every SELECT.
// The first server error is returned, classified.
func (q *querySession) ask(ctx context.Context, text string) ([]resultSet, error) {
	ctx, cancel := q.conn.withDefaultDeadline(ctx)
	defer cancel()
	var sets []resultSet
	var serverErr *pgconn.PgError
	err := q.exchange(ctx, text, func(message pgproto3.BackendMessage) error {
		switch message := message.(type) {
		case *pgproto3.RowDescription:
			set := resultSet{columns: make([]string, len(message.Fields))}
			for i, field := range message.Fields {
				set.columns[i] = string(field.Name)
			}
			sets = append(sets, set)
		case *pgproto3.DataRow:
			if len(sets) > 0 {
				sets[len(sets)-1].rows = append(sets[len(sets)-1].rows, copyValues(message.Values))
			}
		case *pgproto3.ErrorResponse:
			if serverErr == nil {
				serverErr = pgconn.ErrorResponseToPgError(message)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if serverErr != nil {
		return nil, withoutPassword(classifyServerError(serverErr, phaseRead, ctx.Err() != nil), q.conn.password)
	}
	return sets, nil
}

func copyValues(values [][]byte) []*string {
	row := make([]*string, len(values))
	for i, value := range values {
		if value != nil {
			text := string(value) // the driver reuses its buffer
			row[i] = &text
		}
	}
	return row
}

func (q *querySession) own(ctx context.Context, text string) error {
	_, err := q.ask(ctx, text)
	return err
}

// command runs one statement of the program and returns its command tag.
func (q *querySession) command(ctx context.Context, text string) (string, error) {
	ctx, cancel := q.conn.withDefaultDeadline(ctx)
	defer cancel()
	tag := ""
	var serverErr *pgconn.PgError
	err := q.exchange(ctx, text, func(message pgproto3.BackendMessage) error {
		switch message := message.(type) {
		case *pgproto3.CommandComplete:
			tag = string(message.CommandTag)
		case *pgproto3.ErrorResponse:
			if serverErr == nil {
				serverErr = pgconn.ErrorResponseToPgError(message)
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if serverErr != nil {
		return "", withoutPassword(classifyServerError(serverErr, phaseRead, false), q.conn.password)
	}
	return tag, nil
}

// SetDatabase cannot be done: a PostgreSQL session belongs to the database
// it logged in to.
func (q *querySession) SetDatabase(context.Context, string) error {
	return &model.Error{Kind: model.ErrOther, Message: "PostgreSQL cannot move a session to another database; open a query tab in that database instead"}
}

func (q *querySession) Begin(ctx context.Context) error {
	_, err := q.command(ctx, "BEGIN")
	return err
}

// wroteSQL is true once the open transaction has written: only then has
// PostgreSQL given it a number.
const wroteSQL = `SELECT pg_catalog.txid_current_if_assigned() IS NOT NULL AS wrote`

// WroteInTransaction implements model.WriteAsker. A transaction that has
// failed cannot be asked; that is returned as an error.
func (q *querySession) WroteInTransaction(ctx context.Context) (bool, error) {
	sets, err := q.ask(ctx, wroteSQL)
	if err != nil {
		return false, err
	}
	if len(sets) != 1 || len(sets[0].rows) != 1 {
		return false, invalidRead("whether the transaction has written came back in another form")
	}
	f := fieldsOf("wrote", sets[0], 0)
	wrote := f.flag("wrote")
	return wrote, f.err
}

// Commit ends the transaction. A transaction that has failed cannot be
// committed: PostgreSQL answers COMMIT by rolling it back, which is reported
// as an error, because nothing was kept.
func (q *querySession) Commit(ctx context.Context) error {
	failed := q.session.pg.TxStatus() == 'E'
	tag, err := q.command(ctx, "COMMIT")
	if err != nil {
		return err
	}
	if failed || tag == "ROLLBACK" {
		return &model.Error{Kind: model.ErrOther, Message: "the transaction had failed, so PostgreSQL rolled it back instead of committing it; nothing was kept"}
	}
	return nil
}

func (q *querySession) Rollback(ctx context.Context) error {
	_, err := q.command(ctx, "ROLLBACK")
	return err
}

// Place asks the server where the session is. A transaction that has failed
// accepts no statement but ROLLBACK, so the server is then sent an empty
// query, which it answers without running anything, and the stamp is the one
// it gave last.
func (q *querySession) Place(ctx context.Context) (model.QueryPlace, error) {
	if q.session.pg.TxStatus() == 'E' {
		ctx, cancel := q.conn.withDefaultDeadline(ctx)
		defer cancel()
		if err := q.exchange(ctx, "", func(pgproto3.BackendMessage) error { return nil }); err != nil {
			return model.QueryPlace{}, err
		}
		if status := q.session.pg.TxStatus(); status != 'E' {
			return q.place(ctx)
		}
		q.mu.Lock()
		stamp := q.lastStamp
		q.mu.Unlock()
		return model.QueryPlace{Stamp: stamp, Transactions: 1, OnlyRollback: true}, nil
	}
	return q.place(ctx)
}

func (q *querySession) place(ctx context.Context) (model.QueryPlace, error) {
	sets, err := q.ask(ctx, placeSQL)
	if err != nil {
		return model.QueryPlace{}, err
	}
	if len(sets) != 1 {
		return model.QueryPlace{}, invalidRead("the session's place came back in %d result sets", len(sets))
	}
	stamp, _, err := q.conn.decodeStampWith(sets[0], q.systemID)
	if err != nil {
		return model.QueryPlace{}, err
	}
	if err := requireDatabase(stamp, q.database); err != nil {
		return model.QueryPlace{}, err
	}
	var searchPath []string
	if err := json.Unmarshal([]byte(fieldsOf("place", sets[0], 0).text("search_path")), &searchPath); err != nil {
		return model.QueryPlace{}, invalidRead("the session's search path could not be read")
	}
	q.mu.Lock()
	q.lastStamp = stamp
	q.mu.Unlock()
	status := q.session.pg.TxStatus()
	return model.QueryPlace{
		Stamp:        stamp,
		Transactions: map[byte]int{'T': 1, 'E': 1}[status],
		OnlyRollback: status == 'E',
		// A statement cancelled inside a transaction leaves the transaction
		// failed, and a failed transaction can only be rolled back.
		CancelRollsBack: status == 'T',
		SearchPath:      searchPath,
	}, nil
}

// Rights lists what the current role may change here, in words (rightsSQL).
func (q *querySession) Rights(ctx context.Context) ([]string, error) {
	if q.session.pg.TxStatus() == 'E' {
		return nil, &model.Error{Kind: model.ErrOther, Message: "the transaction has failed and accepts nothing but ROLLBACK; roll it back to see the rights"}
	}
	sets, err := q.ask(ctx, rightsSQL)
	if err != nil {
		return nil, err
	}
	if len(sets) != 1 {
		return nil, invalidRead("the question about rights returned %d result sets", len(sets))
	}
	rights := []string{}
	err = each("rights", sets[0], func(f *fields) error {
		rights = append(rights, rightInWords(f.text("what"), f.integer("n"), f.text("example")))
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(rights) > 0 && strings.HasPrefix(rights[0], "is a superuser") {
		return rights[:1], nil
	}
	return rights, nil
}

func rightInWords(what string, count int64, example string) string {
	switch {
	case what == "superuser":
		return "is a superuser: may change anything on the server"
	case count > 1 && example != "":
		return fmt.Sprintf("may %s: %d, such as %s", what, count, example)
	case example != "":
		return fmt.Sprintf("may %s: %s", what, example)
	}
	return "may " + what
}

// ---------------------------------------------------------------- the user's batch

// Run sends the batch as one Query message and hands over everything as it
// arrives.
func (q *querySession) Run(ctx context.Context, batch string, receive model.QueryReceiver) error {
	if q.careful {
		if err := q.beCareful(ctx); err != nil {
			return err
		}
	}
	a := &answer{query: q, ctx: ctx, batch: batch, receive: receive}
	err := q.exchange(ctx, batch, a.handle)
	if err == nil {
		err = q.keepUTF8(ctx, receive)
	}
	return err
}

// keepUTF8 sets client_encoding back to UTF8 when a batch changed it: values
// are read as UTF-8 text, and any other encoding would show them garbled.
func (q *querySession) keepUTF8(ctx context.Context, receive model.QueryReceiver) error {
	encoding := q.session.pg.ParameterStatus("client_encoding")
	if encoding == "UTF8" || q.session.pg.TxStatus() == 'E' {
		return nil
	}
	if _, err := q.command(ctx, "SET client_encoding = 'UTF8'"); err != nil {
		return err
	}
	receive.Message(model.QueryMessage{Text: "Troth set client_encoding back to UTF8 from " + encoding + ": it reads every value as UTF-8 text."})
	return nil
}

// answer hands one batch's answer to its receiver.
type answer struct {
	query   *querySession
	ctx     context.Context
	batch   string
	receive model.QueryReceiver

	inResult  bool // rows are being handed over; the command tag ends them
	wanted    bool // the receiver wants more rows of this result
	completed int  // statements finished so far
}

func (a *answer) handle(message pgproto3.BackendMessage) error {
	switch message := message.(type) {
	case *pgproto3.RowDescription:
		a.receive.Columns(a.query.describeColumns(a.ctx, message.Fields))
		a.inResult, a.wanted = true, true
	case *pgproto3.DataRow:
		if a.wanted {
			values := make([]model.QueryValue, len(message.Values))
			for i, value := range copyValues(message.Values) {
				values[i] = value
			}
			a.wanted = a.receive.Row(values)
		}
	case *pgproto3.CopyOutResponse:
		// COPY ... TO STDOUT: every line is a row of one text column.
		a.receive.Columns([]model.QueryColumn{{Name: "COPY", Type: "text"}})
		a.inResult, a.wanted = true, true
	case *pgproto3.CopyData:
		if a.wanted {
			line := strings.TrimSuffix(string(message.Data), "\n")
			a.wanted = a.receive.Row([]model.QueryValue{&line})
		}
	case *pgproto3.CommandComplete:
		if count, ok := rowCount(string(message.CommandTag)); ok && !a.inResult {
			a.receive.Affected(count)
		}
		a.inResult = false
		a.completed++
	case *pgproto3.ErrorResponse:
		a.inResult = false
		a.receive.Message(a.serverMessage(pgconn.ErrorResponseToPgError(message), true))
	case *pgproto3.NoticeResponse:
		notice := pgconn.ErrorResponseToPgError((*pgproto3.ErrorResponse)(message))
		a.receive.Message(a.serverMessage(notice, false))
	case *pgproto3.NotificationResponse:
		a.receive.Message(model.QueryMessage{Text: a.clean(fmt.Sprintf("Notification on channel %s from session %d: %s", message.Channel, message.PID, message.Payload))})
	}
	return nil
}

// rowCount reads the number in a command tag of a statement that changes or
// moves rows, such as "INSERT 0 3" or "UPDATE 2". SELECT is among them: as a
// tag without rows it is SELECT INTO or CREATE TABLE AS.
func rowCount(tag string) (int64, bool) {
	words := strings.Fields(tag)
	if len(words) < 2 {
		return 0, false
	}
	switch words[0] {
	case "INSERT", "UPDATE", "DELETE", "MERGE", "SELECT", "COPY", "MOVE", "FETCH":
	default:
		return 0, false
	}
	count, err := strconv.ParseInt(words[len(words)-1], 10, 64)
	return count, err == nil
}

// serverMessage turns an error or notice into a message with its place
// (query_lines.go).
func (a *answer) serverMessage(said *pgconn.PgError, isError bool) model.QueryMessage {
	text := said.Message
	if said.Detail != "" {
		text += "\nDETAIL: " + said.Detail
	}
	if said.Hint != "" {
		text += "\nHINT: " + said.Hint
	}
	severity := said.SeverityUnlocalized
	if severity == "" {
		severity = said.Severity
	}
	switch {
	case isError:
		text += " (SQLSTATE " + said.Code + ")"
	case severity != "NOTICE" && severity != "INFO" && severity != "LOG":
		text = severity + ": " + text
	}
	message := model.QueryMessage{Text: a.clean(text), Error: isError, State: said.Code}
	message.Line, message.Procedure = placeOf(a.batch, said, a.completed, isError)
	return message
}

func (a *answer) clean(text string) string {
	if password := a.query.conn.password; password != "" {
		return strings.ReplaceAll(text, password, "[password removed]")
	}
	return text
}
