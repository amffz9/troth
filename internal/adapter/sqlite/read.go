package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"troth/internal/model"
)

// One catalog read (design §5.1). SQLite gives a consistent read where SQL
// Server does not, so a read here is one pass, not two:
//
//  1. The file's identity is read from the operating system.
//  2. A new connection opens the file read-only (mode=ro, never immutable),
//     with busy_timeout set, and begins a transaction.
//  3. PRAGMA schema_version is read. That first read fixes what the
//     transaction sees: in WAL mode a snapshot, in rollback-journal mode a
//     shared lock, which keeps every writer out until the end.
//  4. The content is read.
//  5. schema_version is read again and must be equal; the transaction is
//     rolled back and the connection closed.
//  6. The file's identity is read again and must be equal: a file replaced
//     during the read fails it.
//
// So every read reports PassesMatched=true: there is no second pass, and
// nothing could change between the sections. The schema_version check at the
// end cannot fail while the transaction holds; it is kept as a guard against a
// mistake in that reasoning, and it is what the details panel can name.
//
// A read opens its own connection instead of keeping one, so that Troth holds
// no handle on the file between reads (on Windows an open handle stops other
// programs from deleting or replacing the file), and so that each read meets
// the file that is there now.

// reader is the open transaction of one read.
type reader struct {
	ctx        context.Context
	session    *sql.Conn
	statements []string // every statement text sent, once each, in order
	hook       func(hookPoint)
}

// read runs content inside one read transaction and returns the evidence. A
// nil content reads only the stamp, as Probe does.
func (c *conn) read(ctx context.Context, db model.DatabaseRef, statementID string, content func(*reader) error) (model.ReadEvidence, error) {
	evidence := model.ReadEvidence{StatementID: statementID, Method: model.ReadSnapshot, StartedAt: time.Now()}
	if c.isClosed() {
		return evidence, errConnectionClosed
	}
	if err := c.checkDatabase(db); err != nil {
		return evidence, err
	}
	ctx, cancel := c.withDefaultDeadline(ctx)
	defer cancel()

	before, err := c.evidence()
	if err != nil {
		return evidence, err
	}
	statements, err := c.inTransaction(ctx, content)
	evidence.StatementSQL = strings.Join(statements, ";\n")
	if err != nil {
		return evidence, classify(ctx, err)
	}
	after, err := c.evidence()
	if err != nil {
		return evidence, err
	}
	if after.CreateDate != before.CreateDate {
		return evidence, invalidRead("the file %s was replaced during the read (%s, then %s)", c.path, before.CreateDate, after.CreateDate)
	}
	evidence.Stamp = model.Stamp{Evidence: before, Principal: c.principal, Coverage: model.CoverageFull}
	evidence.PassesMatched = true
	evidence.FinishedAt = time.Now()
	return evidence, nil
}

// inTransaction opens the file read-only and runs content between BEGIN and
// ROLLBACK, with schema_version read at both ends.
func (c *conn) inTransaction(ctx context.Context, content func(*reader) error) (statements []string, err error) {
	pool, err := sql.Open("sqlite", fileDSN(c.path, "ro", fmt.Sprintf("busy_timeout(%d)", c.opts.LockTimeout.Milliseconds())))
	if err != nil {
		return nil, err
	}
	defer pool.Close()
	session, err := pool.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	r := &reader{ctx: ctx, session: session, hook: c.activeHook()}
	defer func() { statements = r.statements }()

	if err := r.exec("BEGIN"); err != nil {
		return nil, err
	}
	// ROLLBACK runs also when the read failed or ctx ended: the connection is
	// closed right after, which would end the transaction anyway.
	defer func() {
		r.note("ROLLBACK")
		session.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
	}()
	first, err := r.schemaVersion()
	if err != nil {
		return nil, err
	}
	r.at(hookStarted)
	if content != nil {
		if err := content(r); err != nil {
			return nil, err
		}
	}
	r.at(hookContentRead)
	last, err := r.schemaVersion()
	if err != nil {
		return nil, err
	}
	if first != last {
		return nil, invalidRead("the schema changed during the read (schema_version %d, then %d)", first, last)
	}
	return nil, nil
}

func (r *reader) schemaVersion() (int64, error) {
	rows, err := r.query(schemaVersionSQL)
	if err != nil {
		return 0, err
	}
	if len(rows.rows) != 1 {
		return 0, invalidRead("schema_version returned %d rows", len(rows.rows))
	}
	f := rows.fields(0)
	return f.integer("schema_version"), f.err
}

func (r *reader) exec(text string) error {
	r.note(text)
	_, err := r.session.ExecContext(r.ctx, text)
	return err
}

// note remembers a statement text for the evidence, once.
func (r *reader) note(text string) {
	for _, known := range r.statements {
		if known == text {
			return
		}
	}
	r.statements = append(r.statements, text)
}

// query runs a statement of statements.go and reads all of its rows.
func (r *reader) query(text string, args ...any) (resultSet, error) {
	r.note(text)
	rows, err := r.session.QueryContext(r.ctx, text, args...)
	if err != nil {
		return resultSet{}, err
	}
	defer rows.Close()
	return readRows(rows)
}

// at runs the test hook, if any.
func (r *reader) at(point hookPoint) {
	if r.hook != nil {
		r.hook(point)
	}
}
