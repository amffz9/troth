package mysql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	mysqldrv "github.com/go-sql-driver/mysql"

	"troth/internal/model"
)

// Run sends the user's text one statement at a time (split.go) and hands
// over, in order, every result, row count, warning and error. A statement
// that fails ends the run, as in the mysql client; a message says how many
// were not sent.
//
// The batch's parameters become user variables of the session, set with
// the driver's own parameters before the text runs: @Id in the text then
// reads the value of Id. They stay set in the session after the run, like any
// user variable.
//
// Stopping: the driver closes the connection when its context ends, so it
// is never given one that does. When ctx ends during a statement, KILL QUERY
// is sent for this session from a catalog session of the same server; the
// statement then ends with error 1317 and the rest is not sent. If the server
// does not confirm within cancelConfirmedWithin and Options.Grace, the
// session is closed.
func (q *querySession) Run(ctx context.Context, batch string, receive model.QueryReceiver) error {
	return q.RunWith(ctx, model.QueryBatch{Text: batch}, receive)
}

// RunWith is Run with parameters (model.ParameterRunner).
func (q *querySession) RunWith(ctx context.Context, batch model.QueryBatch, receive model.QueryReceiver) error {
	if q.careful {
		if err := q.beCareful(ctx); err != nil {
			return err
		}
	}
	if err := q.setParameters(ctx, batch.Parameters); err != nil {
		return err
	}
	runner := &statementRunner{q: q, receive: receive, password: q.conn.password}
	var runErr error
	err := q.session.Raw(func(driverConn any) error {
		runErr = runner.run(ctx, driverConn, batch.Text)
		return nil
	})
	if err != nil && runErr == nil {
		runErr = classify(context.Background(), err, phaseRead, nil, q.conn.password)
	}
	return runErr
}

// cancelConfirmedWithin is how long a statement gets to end after KILL QUERY.
const cancelConfirmedWithin = 5 * time.Second

// setParameters gives each parameter its user variable. A text value would
// take the driver's connection collation, and a user variable compared with
// a column of another collation fails with error 1267 ("Illegal mix of
// collations"), because both count as implicit. So text values take the
// character set and collation of the session's database, which its columns
// have unless they were given others.
func (q *querySession) setParameters(ctx context.Context, parameters []model.QueryParameter) error {
	textAs := ""
	for _, parameter := range parameters {
		value, err := parameterValue(parameter)
		if err != nil {
			return err
		}
		assign := "?"
		if parameter.Kind == model.ParamText || parameter.Kind == model.ParamNText {
			if textAs == "" {
				if textAs, err = q.databaseCollation(ctx); err != nil {
					return err
				}
			}
			assign = textAs
		}
		err = q.bounded(ctx, func(ctx context.Context) error {
			_, err := q.session.ExecContext(ctx, "SET @"+quoteName(parameter.Name)+" = "+assign, value)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// databaseCollation is "CONVERT(? USING charset) COLLATE collation" for the
// session's database, or "?" when there is none or the server's answer is
// not a plain name, which is then never written into the text.
func (q *querySession) databaseCollation(ctx context.Context) (string, error) {
	var charset, collation sql.NullString
	err := q.bounded(ctx, func(ctx context.Context) error {
		return q.session.QueryRowContext(ctx, "SELECT @@character_set_database, @@collation_database").Scan(&charset, &collation)
	})
	if err != nil {
		return "", err
	}
	if !plainName(charset.String) || !plainName(collation.String) {
		return "?", nil
	}
	return "CONVERT(? USING " + charset.String + ") COLLATE " + collation.String, nil
}

// plainName reports whether a server's name of a character set or collation
// is letters, digits and underscores only.
func plainName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if !(r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}

// parameterValue converts one parameter for the driver. A decimal goes as
// its text, which the server converts where it is used, losing no digit.
func parameterValue(parameter model.QueryParameter) (any, error) {
	var value any
	var err error
	switch parameter.Kind {
	case model.ParamNull:
		value = nil
	case model.ParamInteger:
		value, err = strconv.ParseInt(parameter.Text, 10, 64)
	case model.ParamFloat:
		value, err = strconv.ParseFloat(parameter.Text, 64)
	case model.ParamDecimal, model.ParamText, model.ParamNText:
		value = parameter.Text
	case model.ParamBytes:
		value, err = hex.DecodeString(parameter.Text)
	default:
		err = fmt.Errorf("unknown kind %d", parameter.Kind)
	}
	if err != nil {
		return nil, &model.Error{Kind: model.ErrOther, Message: fmt.Sprintf("the value of %s cannot be sent: %v", parameter.Name, err)}
	}
	return value, nil
}

// statementRunner runs one text on the driver's connection.
type statementRunner struct {
	q        *querySession
	receive  model.QueryReceiver
	password string
	conn     driver.QueryerContext
	raw      any
	killed   atomic.Bool // KILL QUERY was sent during this run
}

func (r *statementRunner) run(ctx context.Context, driverConn any, text string) error {
	queryer, ok := driverConn.(driver.QueryerContext)
	if !ok {
		return &model.Error{Kind: model.ErrOther, Message: errDriverChanged.Error()}
	}
	r.conn, r.raw = queryer, driverConn
	delimiter := ";"
	for position := 0; ; {
		status, err := connStatus(driverConn)
		if err != nil {
			return &model.Error{Kind: model.ErrOther, Message: err.Error()}
		}
		cut, found := nextStatement(text, position, delimiter, status&statusNoBackslashEscapes == 0)
		if !found {
			return r.afterKill(nil)
		}
		if cut.text != "" && ctx.Err() != nil {
			// Stopped between statements: nothing more is sent.
			r.notSent(text, position, delimiter, status, "")
			return r.afterKill(ctx.Err())
		}
		position, delimiter = cut.next, cut.delimiter
		if cut.text == "" {
			continue
		}
		failed, err := r.statement(ctx, cut)
		if err != nil {
			return err
		}
		if ctx.Err() != nil && (failed || r.more(text, position, delimiter)) {
			r.notSent(text, position, delimiter, status, "")
			return r.afterKill(ctx.Err())
		}
		if failed {
			r.notSent(text, position, delimiter, status, "after the error")
			return r.afterKill(nil)
		}
		next, _ := nextStatement(text, position, delimiter, status&statusNoBackslashEscapes == 0)
		if !r.killed.Load() && !readsDiagnostics(next.text) && !readsDiagnostics(cut.text) {
			if err := r.warnings(0, cut.line); err != nil {
				return err
			}
		}
		if movesDatabase(cut.text) {
			if err := r.followDatabase(); err != nil {
				return err
			}
		}
	}
}

// more reports whether a statement follows.
func (r *statementRunner) more(text string, position int, delimiter string) bool {
	for {
		cut, found := nextStatement(text, position, delimiter, true)
		if !found {
			return false
		}
		if cut.text != "" {
			return true
		}
		position, delimiter = cut.next, cut.delimiter
	}
}

// notSent says how many statements were not sent.
func (r *statementRunner) notSent(text string, position int, delimiter string, status uint16, why string) {
	count := 0
	for {
		cut, found := nextStatement(text, position, delimiter, status&statusNoBackslashEscapes == 0)
		if !found {
			break
		}
		if cut.text != "" {
			count++
		}
		position, delimiter = cut.next, cut.delimiter
	}
	if count == 0 {
		return
	}
	words := fmt.Sprintf("%d statements were not sent", count)
	if count == 1 {
		words = "1 statement was not sent"
	}
	if why != "" {
		words += " " + why
	}
	r.receive.Message(model.QueryMessage{Text: words + "."})
}

// afterKill clears a stop request that came after its statement had ended:
// the server may keep it for the session's next statement. A harmless
// statement takes it.
func (r *statementRunner) afterKill(result error) error {
	if !r.killed.Load() {
		return result
	}
	err := r.own(func() error {
		rows, err := r.conn.QueryContext(context.Background(), "DO 0", nil)
		if err == nil {
			rows.Close()
		}
		return err
	})
	if err == nil || isServerError(err) {
		if err := r.clearDiagnostics(); err != nil {
			return err
		}
		return result
	}
	return r.lost(err)
}

// clearDiagnostics empties the session's list of warnings on MariaDB, after
// they have been handed over. MariaDB keeps the list through statements that
// use no table (SELECT 3, DO 0, SET), so SHOW WARNINGS after one of those
// would give an earlier statement's warnings again (measured on 11.8); a
// statement that reads a table, and changes nothing, empties it. MySQL
// empties it for every statement.
func (r *statementRunner) clearDiagnostics() error {
	if !r.q.facts.mariaDB {
		return nil
	}
	return r.own(func() error {
		rows, err := r.conn.QueryContext(context.Background(), clearDiagnosticsSQL, nil)
		if err == nil {
			return rows.Close()
		}
		if isServerError(err) {
			return nil
		}
		return err
	})
}

const clearDiagnosticsSQL = "DO (SELECT 1 FROM information_schema.COLLATIONS LIMIT 0)"

// ownStatementWithin bounds the program's own statements during a run: they
// need no lock, so an answer that does not come means the session is gone.
const ownStatementWithin = 30 * time.Second

// own runs one of the program's statements, closing the session if it does
// not answer.
func (r *statementRunner) own(work func() error) error {
	done := make(chan error, 1)
	go func() { done <- work() }()
	select {
	case err := <-done:
		return err
	case <-time.After(ownStatementWithin):
		r.q.Close()
		<-done
		return &model.Error{Kind: model.ErrInterrupted, Message: "the session did not answer and was closed"}
	}
}

func (r *statementRunner) lost(err error) error {
	return classify(context.Background(), callErrors{err, errors.New("the connection was lost")}, phaseRead, nil, r.password)
}

// statement runs one statement and hands over its answer. failed is true
// when the server refused it; err is about the session.
func (r *statementRunner) statement(ctx context.Context, cut statementCut) (failed bool, err error) {
	done := make(chan struct{})
	watcher := make(chan error, 1)
	go func() { watcher <- r.watch(ctx, done) }()
	failed, err = r.answer(cut)
	close(done)
	if watchErr := <-watcher; watchErr != nil {
		return failed, watchErr
	}
	return failed, err
}

// watch sends KILL QUERY when ctx ends before the statement does, and closes
// the session if the statement still does not end.
func (r *statementRunner) watch(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-done:
		return nil
	case <-ctx.Done():
	}
	r.killed.Store(true)
	killCtx, cancel := context.WithTimeout(context.Background(), cancelConfirmedWithin)
	err := r.q.conn.killQuery(killCtx, r.q.facts)
	cancel()
	if err != nil {
		r.q.Close()
		<-done
		return &model.Error{Kind: model.ErrInterrupted, Message: "the request to stop could not be sent (" + err.Error() + "); the session was closed"}
	}
	select {
	case <-done:
		return nil
	case <-time.After(cancelConfirmedWithin + r.q.conn.opts.Grace):
		r.q.Close()
		<-done
		return &model.Error{Kind: model.ErrInterrupted, Message: "the server did not stop the statement; the session was closed"}
	}
}

// answer sends a statement and reads its answer to the end.
func (r *statementRunner) answer(cut statementCut) (failed bool, err error) {
	rows, err := r.conn.QueryContext(context.Background(), cut.text, nil)
	if err != nil {
		return r.failure(err, cut.line)
	}
	defer rows.Close()
	reader, ok := rows.(rowReader)
	if !ok {
		return false, &model.Error{Kind: model.ErrOther, Message: errDriverChanged.Error()}
	}
	results := 0
	for {
		if columns := rows.Columns(); len(columns) > 0 {
			results++
			if err := r.result(reader, columns); err != nil {
				return r.failure(err, cut.line)
			}
		}
		next, ok := rows.(driver.RowsNextResultSet)
		if !ok || !next.HasNextResultSet() {
			break
		}
		if err := next.NextResultSet(); err != nil {
			if err == io.EOF {
				break
			}
			return r.failure(err, cut.line)
		}
	}
	if results == 0 {
		affected, known, err := lastAffected(r.raw)
		if err != nil {
			return false, &model.Error{Kind: model.ErrOther, Message: err.Error()}
		}
		if known {
			r.receive.Affected(affected)
		}
	}
	return false, nil
}

// result hands over one result: its columns, also when it has no rows, then
// its rows, each value as the server wrote it.
func (r *statementRunner) result(rows rowReader, names []string) error {
	columns, show := describeColumns(rows, names)
	r.receive.Columns(columns)
	wanted := true
	for {
		if err := rows.NextRow(); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		if !wanted {
			continue
		}
		raw, err := rawRow(rows)
		if err != nil {
			return &model.Error{Kind: model.ErrOther, Message: err.Error()}
		}
		values := make([]model.QueryValue, len(raw))
		for i, value := range raw {
			if value != nil {
				text := show[i](value)
				values[i] = &text
			}
		}
		wanted = r.receive.Row(values)
	}
}

// failure sorts an error of a statement: the server's refusal, the
// driver's (it refuses LOCAL INFILE, for one, and the session goes on), or a
// session that is gone.
func (r *statementRunner) failure(err error, line int) (bool, error) {
	var own *model.Error
	switch {
	case isServerError(err):
		return r.serverError(err, line)
	case errors.As(err, &own):
		return false, own
	case errors.Is(err, driver.ErrBadConn), errors.Is(err, mysqldrv.ErrInvalidConn), r.q.socket.failure() != nil:
		return false, r.lost(err)
	}
	r.receive.Message(model.QueryMessage{Text: r.clean(err.Error()), Error: true, Line: line})
	return true, nil
}

// serverError hands over a server's refusal with what SHOW WARNINGS adds to
// it. Anything else means the session is gone.
func (r *statementRunner) serverError(err error, line int) (bool, error) {
	var serverErr *mysqldrv.MySQLError
	if !errors.As(err, &serverErr) {
		return false, r.lost(err)
	}
	r.receive.Message(model.QueryMessage{Text: r.clean(serverErr.Message), Error: true, Number: int(serverErr.Number), State: stateOf(serverErr), Line: line})
	if !r.killed.Load() {
		if err := r.warnings(serverErr.Number, line); err != nil {
			return true, err
		}
	}
	return true, nil
}

// warnings asks for the warnings and notes of the statement before, and
// hands them over; the error already given (skip) is not repeated.
func (r *statementRunner) warnings(skip uint16, line int) error {
	var any bool
	err := r.own(func() (err error) {
		any, err = r.readWarnings(skip, line)
		return err
	})
	if err != nil || !any {
		return err
	}
	return r.clearDiagnostics()
}

// readWarnings hands over SHOW WARNINGS; any is true when it listed
// something, the skipped error included.
func (r *statementRunner) readWarnings(skip uint16, line int) (any bool, err error) {
	rows, err := r.conn.QueryContext(context.Background(), "SHOW WARNINGS", nil)
	if err != nil {
		if isServerError(err) {
			return false, nil
		}
		return false, r.lost(err)
	}
	defer rows.Close()
	reader, ok := rows.(rowReader)
	if !ok {
		return false, &model.Error{Kind: model.ErrOther, Message: errDriverChanged.Error()}
	}
	skipped := false
	for {
		if err := reader.NextRow(); err != nil {
			if err == io.EOF {
				return any, nil
			}
			if isServerError(err) {
				return any, nil
			}
			return any, r.lost(err)
		}
		any = true
		raw, err := rawRow(reader)
		if err != nil || len(raw) != 3 {
			return any, &model.Error{Kind: model.ErrOther, Message: "SHOW WARNINGS answered in an unexpected shape"}
		}
		level, message := string(raw[0]), string(raw[2])
		number, _ := strconv.Atoi(string(raw[1]))
		isError := strings.EqualFold(level, "Error")
		if isError && skip != 0 && number == int(skip) && !skipped {
			skipped = true
			continue
		}
		text := r.clean(message)
		if strings.EqualFold(level, "Note") {
			text = "Note: " + text
		}
		r.receive.Message(model.QueryMessage{Text: text, Error: isError, Number: number, Line: line})
	}
}

// followDatabase tells the receiver which database the session is in now.
func (r *statementRunner) followDatabase() error {
	return r.own(r.readDatabase)
}

func (r *statementRunner) readDatabase() error {
	rows, err := r.conn.QueryContext(context.Background(), "SELECT DATABASE()", nil)
	if err != nil {
		if isServerError(err) {
			return nil
		}
		return r.lost(err)
	}
	defer rows.Close()
	reader, ok := rows.(rowReader)
	if !ok {
		return &model.Error{Kind: model.ErrOther, Message: errDriverChanged.Error()}
	}
	if err := reader.NextRow(); err != nil {
		if isServerError(err) || err == io.EOF {
			return nil
		}
		return r.lost(err)
	}
	raw, err := rawRow(reader)
	if err != nil || len(raw) != 1 {
		return &model.Error{Kind: model.ErrOther, Message: "SELECT DATABASE() answered in an unexpected shape"}
	}
	r.receive.Database(string(raw[0])) // "" when the session is in no database
	for reader.NextRow() == nil {
	}
	return nil
}

func (r *statementRunner) clean(text string) string {
	if r.password == "" {
		return text
	}
	return strings.ReplaceAll(text, r.password, "[password removed]")
}

// killQuery stops the statement a query session is running, from a catalog
// session, after checking that the catalog session reached the same server:
// a connection id means nothing on another one.
func (c *conn) killQuery(ctx context.Context, facts *serverFacts) error {
	return c.withSession(ctx, func(ctx context.Context, session *sql.Conn, catalog *serverFacts) error {
		if catalog.identity() != facts.identity() {
			return &model.Error{Kind: model.ErrOther, Message: "the catalog session reached another server than the query session"}
		}
		_, err := readAll(ctx, session, fmt.Sprintf("KILL QUERY %d", facts.connectionID))
		return err
	})
}

// stateOf is the SQLSTATE of a server error, such as 42S02, or "" when the
// server gave none.
func stateOf(err *mysqldrv.MySQLError) string {
	if err.SQLState == [5]byte{} {
		return ""
	}
	return string(err.SQLState[:])
}
