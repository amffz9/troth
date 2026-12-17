package mssql

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/golang-sql/sqlexp"

	"troth/internal/model"
)

// readResult is a decoded double-pass read: header stamp, both passes and
// trailer stamp, and whether the passes matched (§5.1, §5.2).
type readResult struct {
	features        map[string]bool // what the server that answered has (sessionFeatures)
	sections        []section
	header, trailer model.Stamp
	firstPass       []resultSet
	secondPass      []resultSet
	passesMatched   bool
	mismatch        string // first differing section, for the details panel
}

// sectionsFor builds a read's sections for a server with these optional
// catalog features. Nil means a read of the stamps only (Probe).
type sectionsFor func(features map[string]bool) []section

// runRead sends one double-pass batch on a session opened in database and
// compares the passes. It never retries (§5.1: nothing inside a read is
// retried); the core decides what to do with a mismatch. The whole read,
// with the feature check before it, runs on one session, so its parts can
// never come from two servers.
func (c *conn) runRead(ctx context.Context, database, statementID string, sections sectionsFor, args ...any) (readResult, model.ReadEvidence, error) {
	evidence := model.ReadEvidence{StatementID: "mssql/" + statementID + "/1", StartedAt: time.Now()}
	// Atomic, because a read abandoned at its deadline may still be running.
	var sent atomic.Pointer[string]
	var answered atomic.Pointer[readResult] // set once the stamps are known, also if the rest is not usable
	err := c.withSession(ctx, database, func(ctx context.Context, session *sql.Conn) error {
		var result readResult
		if sections != nil {
			features, err := c.sessionFeatures(ctx, session)
			if err != nil {
				return err
			}
			result.features, result.sections = features, sections(features)
		}
		text := buildReadBatch(result.sections, 2, c.activeHook())
		sent.Store(&text)
		sets, err := readAll(ctx, session, text, args...)
		if err != nil {
			return err
		}
		err = splitRead(database, sets, &result)
		answered.Store(&result)
		return err
	})
	evidence.FinishedAt = time.Now()
	if text := sent.Load(); text != nil {
		evidence.StatementSQL = *text
	}
	finished := readResult{}
	if result := answered.Load(); result != nil {
		finished = *result
	}
	evidence.Header, evidence.Trailer = finished.header, finished.trailer
	if err != nil {
		return readResult{}, evidence, err
	}
	evidence.PassesMatched, evidence.Mismatch = finished.passesMatched, finished.mismatch
	return finished, evidence, nil
}

// sessionFeatures returns which optional catalog views and columns exist on
// the server behind this session (§1), asking once per session. The answer
// stays with the session's socket, not with the Conn: if the profile's
// address later leads to another server, that server's sessions ask again
// instead of sending it statements built for the first one.
func (c *conn) sessionFeatures(ctx context.Context, session *sql.Conn) (map[string]bool, error) {
	socket := c.socketOf(session)
	if socket != nil && socket.features != nil {
		return socket.features, nil
	}
	sets, err := readAll(ctx, session, capabilityBatch)
	if err != nil {
		return nil, err
	}
	if len(sets) != 1 {
		return nil, invalidRead("the capability check returned %d result sets", len(sets))
	}
	features, err := decodeFeatures(sets[0])
	if err != nil {
		return nil, err
	}
	if socket != nil {
		socket.features = features
	}
	return features, nil
}

// decodeFeatures reads capabilitySQL: optional views by name, optional
// catalog columns as view.column.
func decodeFeatures(set resultSet) (map[string]bool, error) {
	present := map[string]bool{}
	err := each("capabilities", set, func(f *fields) error {
		present[f.text("feature")] = true
		return nil
	})
	return present, err
}

// splitRead checks the shape of a read's result sets, decodes the stamps
// into result and compares the two passes.
func splitRead(database string, sets []resultSet, result *readResult) error {
	count, again := len(result.sections), 0
	for _, s := range result.sections {
		if !s.once {
			again++
		}
	}
	if want := count + again + 2; len(sets) != want {
		return invalidRead("the batch returned %d result sets, expected %d", len(sets), want)
	}
	var err error
	if result.header, err = decodeStamp(sets[0]); err != nil {
		return err
	}
	if result.trailer, err = decodeStamp(sets[len(sets)-1]); err != nil {
		return err
	}
	for _, stamp := range []model.Stamp{result.header, result.trailer} {
		if err := requireDatabase(stamp, database); err != nil {
			return err
		}
	}
	result.firstPass = sets[1 : 1+count]
	result.secondPass = make([]resultSet, count)
	next := 1 + count
	for i, s := range result.sections {
		if !s.once {
			result.secondPass[i] = sets[next]
			next++
		}
	}
	result.passesMatched, result.mismatch = comparePasses(result.sections, result.firstPass, result.secondPass)
	return nil
}

// requireDatabase refuses a read whose session was in another database.
// Sessions in a pool are opened in that pool's database and never switch (§8).
func requireDatabase(stamp model.Stamp, database string) error {
	if stamp.Evidence.Name != database {
		return invalidRead("the session reports database %q, not %q; the read is not used", stamp.Evidence.Name, database)
	}
	return nil
}

// resultSet is one SELECT's column names and rows as typed driver values.
type resultSet struct {
	columns []string // known only when there is at least one row
	rows    [][]any
}

// batchErrors is every error one batch produced, in the order received. Its
// text may contain anything the server sent: it goes to classify and no
// further.
type batchErrors []error

func (b batchErrors) Error() string   { return errors.Join(b...).Error() }
func (b batchErrors) Unwrap() []error { return b }

// readAll runs one batch and reads it to its end. It returns every result
// set, or, if anything failed, a batchErrors with every error and no sets.
//
// It uses the driver's message mode, because the ordinary mode loses errors
// that arrive after rows. In message mode the driver reads the reply in the
// background and queues one message per event (go-mssqldb v1.12.0, token.go
// processSingleResponse and mssql.go Rowsq):
//
//   - MsgNext: a SELECT's columns arrived. Its rows are then read with
//     rows.Next. A SELECT without rows still gets its MsgNext, so every
//     SELECT yields one set; only its column names stay unknown.
//   - MsgNextResultSet: a statement ended, whether or not it was a SELECT.
//     There are therefore more of these than sets, and NextResultSet must be
//     called for each; it returns false at the end of the reply. Message
//     also returns this, without a queue entry, once ctx has ended.
//   - MsgError: the server sent an error. The batch may go on after it, so
//     reading continues. rows.Next and rows.Err do not report these.
//   - row counts and notices, which are not needed.
//
// An error from rows.Next is different: the reply is over (a fatal server
// error, a lost connection, or ctx) and database/sql has closed the rows, so
// no further message is certain to come and waiting for one could last until
// the deadline. The loop ends there and takes what is already queued.
//
// A lost connection is not always reported at all in this mode; withSession
// watches the socket and ends ctx for that case.
func readAll(ctx context.Context, session *sql.Conn, text string, args ...any) ([]resultSet, error) {
	messages := &sqlexp.ReturnMessage{}
	rows, err := session.QueryContext(ctx, text, append([]any{messages}, args...)...)
	if err != nil {
		return nil, batchErrors{err}
	}
	defer rows.Close()

	var sets []resultSet
	var failures batchErrors
	replyEnded := false
	for more := true; more; {
		switch message := messages.Message(ctx).(type) {
		case sqlexp.MsgNext:
			set, err := scanResultSet(rows)
			if err != nil {
				failures = append(failures, err)
				replyEnded, more = true, false
			}
			sets = append(sets, set)
		case sqlexp.MsgNextResultSet:
			more = rows.NextResultSet()
		case sqlexp.MsgError:
			failures = append(failures, message.Error)
		}
	}
	if err := rows.Err(); err != nil && !replyEnded {
		failures = append(failures, err)
		replyEnded = true
	}
	if replyEnded || ctx.Err() != nil {
		failures = append(failures, queuedErrors(messages)...)
	}
	if err := ctx.Err(); err != nil {
		failures = append(failures, err)
	}
	if len(failures) > 0 {
		return nil, failures
	}
	return sets, nil
}

// queuedErrorWait is how long queuedErrors keeps listening. The errors it is
// after are already queued; the wait only tells it that the queue is empty.
const queuedErrorWait = 50 * time.Millisecond

// queuedErrors takes the errors still queued after a reply ended early. It
// uses its own context: Message chooses at random between an ended context
// and a queued message, so with the call's context an error could be lost.
func queuedErrors(messages *sqlexp.ReturnMessage) []error {
	ctx, cancel := context.WithTimeout(context.Background(), queuedErrorWait)
	defer cancel()
	var found []error
	for ctx.Err() == nil {
		if message, ok := messages.Message(ctx).(sqlexp.MsgError); ok {
			found = append(found, message.Error)
		}
	}
	return found
}

// scanResultSet reads the rows of the current result set.
func scanResultSet(rows *sql.Rows) (resultSet, error) {
	var set resultSet
	for rows.Next() {
		if set.columns == nil {
			columns, err := rows.Columns()
			if err != nil {
				return set, err
			}
			set.columns = columns
		}
		values := make([]any, len(set.columns))
		pointers := make([]any, len(values))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			return set, err
		}
		set.rows = append(set.rows, values)
	}
	return set, rows.Err()
}

// comparePasses compares the two passes field by field as typed values and
// names the first differing section (§5.2: NULL, hidden and missing are
// different values; every field is compared). A section read once has nothing
// to compare.
func comparePasses(sections []section, first, second []resultSet) (bool, string) {
	for i, s := range sections {
		if s.once {
			continue
		}
		firstRows, secondRows := first[i].rows, second[i].rows
		if len(firstRows) != len(secondRows) {
			return false, fmt.Sprintf("%s: %d rows in the first pass, %d in the second", s.name, len(firstRows), len(secondRows))
		}
		for row := range firstRows {
			if len(firstRows[row]) != len(secondRows[row]) {
				return false, fmt.Sprintf("%s: row %d has a different shape", s.name, row+1)
			}
			for field := range firstRows[row] {
				if !sameValue(firstRows[row][field], secondRows[row][field]) {
					column := fmt.Sprintf("field %d", field+1)
					if field < len(first[i].columns) {
						column = first[i].columns[field]
					}
					return false, fmt.Sprintf("%s: row %d, %s differs between passes", s.name, row+1, column)
				}
			}
		}
	}
	return true, ""
}

// sameValue is true only for values of the same type and value; NULL equals
// only NULL.
func sameValue(a, b any) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case []byte:
		y, ok := b.([]byte)
		return ok && bytes.Equal(x, y)
	case time.Time:
		y, ok := b.(time.Time)
		return ok && x.Equal(y)
	default:
		return a == b
	}
}

// decodeStamp reads stampSQL's single row.
func decodeStamp(set resultSet) (model.Stamp, error) {
	if len(set.rows) != 1 {
		return model.Stamp{}, invalidRead("the identity stamp returned %d rows", len(set.rows))
	}
	f := fieldsOf("stamp", set, 0)
	stamp := model.Stamp{
		Evidence: model.DatabaseEvidence{
			Name:       f.text("database_name"),
			GUID:       f.textOrNil("database_guid"),
			CreateDate: f.text("create_date"),
			State:      f.text("state"),
			ServerName: f.text("server_name"),
		},
		Principal: f.text("principal"),
		SessionID: int(f.integer("session_id")),
		Coverage:  model.CoverageUnproven,
	}
	if f.flag("full_coverage") {
		stamp.Coverage = model.CoverageFull
	}
	return stamp, f.err
}
