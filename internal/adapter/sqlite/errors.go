package sqlite

import (
	"context"
	"errors"
	"fmt"

	sqlitedrv "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"troth/internal/model"
)

// Failures are mapped to model.ErrorKind from positive evidence only (§2):
// SQLite's own result code, what the operating system said about the file, or
// the call's context. Anything else is ErrOther. The message may hold
// SQLite's text, which can quote the file's content: it is shown, never
// logged.
//
// The kinds chosen where SQLite has no counterpart in the model:
//
//   - SQLITE_NOTADB: the file is there but holds no SQLite database, or an
//     encrypted one. That is ErrEngineSilent, "something answers, but not a
//     database engine": the whole connection is this one file, so it is a
//     fact about the connection, and the file is never shown as empty.
//   - SQLITE_CORRUPT: the database is there but damaged. That is ErrNotReady,
//     as SQL Server's "marked suspect" (error 926) is.
//   - SQLITE_READONLY: a write the file or the session refused. ErrOther with
//     the code; the model has no kind for a refused change.
//   - SQLITE_INTERRUPT: ErrDeadline when the call's context ended, which is
//     why the adapter interrupts; otherwise ErrInterrupted.

// classify maps a failure to a model.Error.
func classify(ctx context.Context, err error) *model.Error {
	if err == nil {
		return nil
	}
	var own *model.Error
	if errors.As(err, &own) {
		return own
	}
	var engine *sqlitedrv.Error
	if errors.As(err, &engine) {
		return classifyCode(ctx, engine.Code(), engine.Error())
	}
	if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return &model.Error{Kind: model.ErrDeadline, Message: "the call did not finish before its deadline"}
	}
	return &model.Error{Kind: model.ErrOther, Message: err.Error()}
}

// classifyCode maps an extended SQLite result code and its message.
func classifyCode(ctx context.Context, code int, message string) *model.Error {
	out := &model.Error{Code: code, Message: message}
	switch code & 0xff {
	case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED:
		out.Kind = model.ErrLockTimeout
		out.Message = "timed out waiting for a lock: another connection is writing to the file (" + message + ")"
	case sqlite3.SQLITE_NOTADB:
		out.Kind = model.ErrEngineSilent
		out.Message = "the file is not a SQLite database, or it is encrypted (" + message + ")"
	case sqlite3.SQLITE_CORRUPT:
		out.Kind = model.ErrNotReady
		out.Message = "the database file is damaged (" + message + ")"
	case sqlite3.SQLITE_CANTOPEN:
		out.Kind = model.ErrUnreachable
		out.Message = "the file cannot be opened (" + message + ")"
	case sqlite3.SQLITE_INTERRUPT:
		if ctx.Err() != nil {
			out.Kind = model.ErrDeadline
			out.Message = "the call did not finish before its deadline; SQLite stopped it"
		} else {
			out.Kind = model.ErrInterrupted
		}
	case sqlite3.SQLITE_READONLY:
		out.Kind = model.ErrOther
		out.Message = "the change was refused because the file or the session is read-only (" + message + ")"
	default:
		if ctx.Err() != nil {
			out.Kind = model.ErrDeadline
			out.Message = "the call did not finish before its deadline (" + message + ")"
		} else {
			out.Kind = model.ErrOther
		}
	}
	return out
}

// isStatementError reports a failure that concerns one statement only, such
// as a view over a table that is gone or a virtual table whose module this
// build lacks: SQLITE_ERROR. Other codes concern the file or the session.
func isStatementError(err error) bool {
	var engine *sqlitedrv.Error
	return errors.As(err, &engine) && engine.Code()&0xff == sqlite3.SQLITE_ERROR
}

// invalidRead reports a read whose content cannot be trusted; it is never
// shown as structure (§2 R6).
func invalidRead(format string, args ...any) *model.Error {
	return &model.Error{Kind: model.ErrInvalidRead, Message: fmt.Sprintf(format, args...)}
}

var errConnectionClosed = &model.Error{Kind: model.ErrOther, Message: "the connection is closed"}
