package sqlite

import (
	"context"
	"strings"
	"time"
	"unsafe"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"

	"troth/internal/model"
)

// Run sends the user's text to SQLite statement by statement, in order, as
// SQLite itself splits it: each sqlite3_prepare_v3 compiles one statement and
// says where the next begins, so a trigger body with its own semicolons is
// one statement. Each statement's columns, rows, change count and error go to
// receive as they come. The first error ends the batch; what ran before it
// stays done.
//
// When ctx ends or the session is closed, the running statement is
// interrupted, and interrupted again until the run has ended: SQLite forgets
// an interrupt that arrives between two statements. The run returns only when
// no interrupt can follow it, since a late one would stop the next run.
func (q *querySession) Run(ctx context.Context, batch string, receive model.QueryReceiver) error {
	return q.RunWith(ctx, model.QueryBatch{Text: batch}, receive)
}

// RunWith is Run with the values of the batch's parameters (query_params.go).
func (q *querySession) RunWith(ctx context.Context, batch model.QueryBatch, receive model.QueryReceiver) error {
	if q.isClosing() {
		return errSessionEnded
	}
	values, err := boundValues(batch.Parameters)
	if err != nil {
		return err
	}
	ran := make(chan struct{})
	interrupterEnded := make(chan struct{})
	defer func() {
		close(ran)
		<-interrupterEnded
	}()
	go func() {
		defer close(interrupterEnded)
		select {
		case <-ctx.Done():
		case <-q.closing:
		case <-ran:
			return
		}
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			q.handle.interrupt()
			select {
			case <-ran:
				return
			case <-tick.C:
			}
		}
	}()

	var outcome error
	err = q.session.Raw(func(any) error {
		outcome = q.runBatch(ctx, batch.Text, values, receive)
		return nil
	})
	if err != nil {
		return errSessionEnded
	}
	return outcome
}

// stopped is what Run returns when it did not reach the end of the text.
func (q *querySession) stopped(ctx context.Context) error {
	if q.isClosing() {
		return errSessionEnded
	}
	return &model.Error{Kind: model.ErrDeadline, Message: "the run was stopped before its end; SQLite interrupted the statement that was running"}
}

func (q *querySession) shouldStop(ctx context.Context) bool { return ctx.Err() != nil || q.isClosing() }

const pointerSize = unsafe.Sizeof(uintptr(0))

func (q *querySession) runBatch(ctx context.Context, batch string, values map[string]boundValue, receive model.QueryReceiver) error {
	h := q.handle
	db := h.pointer()
	if db == 0 {
		return errSessionEnded
	}
	text, err := libc.CString(batch)
	if err != nil {
		return &model.Error{Kind: model.ErrOther, Message: "the text could not be handed to SQLite: " + err.Error()}
	}
	defer libc.Xfree(h.tls, text)
	out := h.tls.Alloc(2 * int(pointerSize))
	defer h.tls.Free(2 * int(pointerSize))
	statementOut, tailOut := out, out+pointerSize

	for offset := 0; offset < len(batch); {
		if q.shouldStop(ctx) {
			return q.stopped(ctx)
		}
		rc := sqlite3.Xsqlite3_prepare_v3(h.tls, db, text+uintptr(offset), int32(len(batch)-offset+1), 0, statementOut, tailOut)
		statement := libc.AtomicLoadPUintptr(statementOut)
		next := int(libc.AtomicLoadPUintptr(tailOut) - text)
		if rc != sqlite3.SQLITE_OK {
			if q.shouldStop(ctx) && rc&0xff == sqlite3.SQLITE_INTERRUPT {
				return q.stopped(ctx)
			}
			receive.Message(q.failure(batch, offset, rc))
			return nil
		}
		if next <= offset {
			if statement != 0 {
				sqlite3.Xsqlite3_finalize(h.tls, statement)
			}
			receive.Message(model.QueryMessage{Text: "SQLite stopped reading the text here; it holds a character SQLite does not read past, such as NUL", Error: true, StatementStart: offset + 1, Line: lineAt(batch, offset)})
			return nil
		}
		if statement != 0 {
			if missing, rc := h.bind(statement, values); missing != "" || rc != sqlite3.SQLITE_OK {
				sqlite3.Xsqlite3_finalize(h.tls, statement)
				message := model.QueryMessage{Text: "no value was given for the parameter " + missing, Error: true, StatementStart: offset + 1, Line: lineAt(batch, firstTokenAt(batch, offset))}
				if rc != sqlite3.SQLITE_OK {
					message = q.failure(batch, offset, rc)
				}
				receive.Message(message)
				return nil
			}
			failed, err := q.step(ctx, statement, batch, offset, next, receive)
			if err != nil {
				return err
			}
			if failed {
				return nil
			}
		}
		offset = next
	}
	return nil
}

// step runs one prepared statement to its end and finalizes it. failed
// reports an error that was handed to receive and ends the batch.
func (q *querySession) step(ctx context.Context, statement uintptr, batch string, start, end int, receive model.QueryReceiver) (failed bool, err error) {
	h := q.handle
	defer sqlite3.Xsqlite3_finalize(h.tls, statement)
	columns := describeColumns(h, statement)
	delivered, wanted := false, true
	for {
		rc := sqlite3.Xsqlite3_step(h.tls, statement)
		if rc == sqlite3.SQLITE_ROW {
			if !delivered {
				receive.Columns(withNumeric(columns, h, statement))
				delivered = true
			}
			if wanted {
				// After false, the rest is stepped through, not handed over.
				wanted = receive.Row(rowValues(h, statement, len(columns)))
			}
			continue
		}
		if rc == sqlite3.SQLITE_DONE {
			if len(columns) > 0 && !delivered {
				receive.Columns(withNumeric(columns, h, 0)) // a result without rows
			}
			if len(columns) == 0 && changesRows(batch[start:end]) {
				receive.Affected(int64(sqlite3.Xsqlite3_changes64(h.tls, h.pointer())))
			}
			return false, nil
		}
		if q.shouldStop(ctx) && rc&0xff == sqlite3.SQLITE_INTERRUPT {
			return true, q.stopped(ctx)
		}
		receive.Message(q.failure(batch, start, rc))
		return true, nil
	}
}

// failure is SQLite's error as a message, placed on the line of the token
// SQLite names, or else on the statement's first line.
func (q *querySession) failure(batch string, start int, rc int32) model.QueryMessage {
	code, message, offset := q.handle.lastError(rc)
	at := firstTokenAt(batch, start)
	if offset >= 0 && start+offset <= len(batch) {
		at = start + offset
	}
	return model.QueryMessage{Text: message, Error: true, Number: code, StatementStart: start + 1, Line: lineAt(batch, at)}
}

// firstTokenAt is where the statement that begins at start has its first
// token, after spaces and comments.
func firstTokenAt(batch string, start int) int {
	tokens, err := tokenize(batch[start:])
	if err != nil || len(tokens) == 0 {
		return start
	}
	return start + tokens[0].start
}

// lineAt is the line, from 1, of a byte offset in the text.
func lineAt(text string, offset int) int {
	return 1 + strings.Count(text[:min(offset, len(text))], "\n")
}

// changesRows reports a statement whose change count SQLite reports in
// sqlite3_changes: an INSERT, REPLACE, UPDATE or DELETE, also after a WITH
// clause. For any other statement the count would be that of an earlier one.
func changesRows(statement string) bool {
	tokens, err := tokenize(statement)
	if err != nil || len(tokens) == 0 {
		return false
	}
	verb := tokens[0]
	if verb.is("WITH") {
		depth := 0
		verb = token{}
		for _, t := range tokens[1:] {
			if t.kind == tokenPunct && t.text == "(" {
				depth++
			} else if t.kind == tokenPunct && t.text == ")" {
				depth--
			} else if depth == 0 && (t.is("SELECT") || t.is("VALUES") || t.is("INSERT") || t.is("REPLACE") || t.is("UPDATE") || t.is("DELETE")) {
				verb = t
				break
			}
		}
	}
	return verb.is("INSERT") || verb.is("REPLACE") || verb.is("UPDATE") || verb.is("DELETE")
}
