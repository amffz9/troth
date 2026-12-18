package mysql

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"troth/internal/model"
)

// readResult is a decoded read: the stamp, the content, and whether the
// passes matched (§5.1, §5.2).
type readResult struct {
	facts         *serverFacts
	sections      []section
	stamp         model.Stamp
	grants        grants
	firstPass     []resultSet
	secondPass    []resultSet // nil when the read was one pass in a snapshot
	passesMatched bool
	mismatch      string
}

// sectionsFor builds a read's sections for the server a session reached.
// Nil means a read of the stamp only (Probe).
type sectionsFor func(facts *serverFacts) []section

// runRead sends one read on a catalog session and returns what it found
// about database. How the read is made consistent depends on the server
// (serverFacts.snapshotHolds, measured in live_consistency_test.go):
//
//   - MySQL: one pass inside START TRANSACTION WITH CONSISTENT SNAPSHOT,
//     READ ONLY. The information_schema views read the data dictionary,
//     which is transactional, so every section sees the same moment.
//     PassesMatched is then true without a comparison: there is one pass.
//   - MariaDB: the views read the live table definitions and a snapshot does
//     not hold for them, so every section is read twice in the same batch, in
//     the same order, and the passes are compared as on SQL Server.
//
// The whole read, with the stamp, is one call on one session, so its parts
// can never come from two servers. It never retries (§5.1).
func (c *conn) runRead(ctx context.Context, database, statementID string, sections sectionsFor, args readArgs) (readResult, model.ReadEvidence, error) {
	evidence := model.ReadEvidence{StatementID: "mysql/" + statementID + "/1", StartedAt: time.Now()}
	// Atomic, because a read abandoned at its deadline may still be running.
	var sent atomic.Pointer[string]
	var answered atomic.Pointer[readResult] // set once the stamp is known, also if the rest is not usable
	err := c.withSession(ctx, func(ctx context.Context, session *sql.Conn, facts *serverFacts) error {
		result := readResult{facts: facts}
		if sections != nil {
			result.sections = sections(facts)
		}
		batch := buildRead(facts, result.sections, database, args, c.hooks.pauseStatement())
		sent.Store(&batch.text)
		sets, err := readAll(ctx, session, batch.text, batch.args...)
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
	evidence.Stamp = finished.stamp
	if finished.facts != nil {
		evidence.Method = finished.facts.readMethod()
	}
	if err != nil {
		return readResult{}, evidence, err
	}
	evidence.PassesMatched, evidence.Mismatch = finished.passesMatched, finished.mismatch
	return finished, evidence, nil
}

// splitRead checks the shape of a read's result sets, decodes the stamp into
// result and compares the passes.
func splitRead(database string, sets []resultSet, result *readResult) error {
	count, again := len(result.sections), 0
	twoPasses := !result.facts.snapshotHolds()
	if twoPasses {
		for _, s := range result.sections {
			if !s.once {
				again++
			}
		}
	}
	if want := stampSets + count + again; len(sets) != want {
		return invalidRead("the read returned %d result sets, expected %d", len(sets), want)
	}
	var err error
	if result.stamp, result.grants, err = decodeStamp(result.facts, sets[0], sets[1]); err != nil {
		return err
	}
	if err := requireDatabase(result.stamp, database); err != nil {
		return err
	}
	result.firstPass = sets[stampSets : stampSets+count]
	if !twoPasses {
		result.passesMatched = true
		return nil
	}
	result.secondPass = make([]resultSet, count)
	next := stampSets + count
	for i, s := range result.sections {
		if !s.once {
			result.secondPass[i] = sets[next]
			next++
		}
	}
	result.passesMatched, result.mismatch = comparePasses(result.sections, result.firstPass, result.secondPass)
	return nil
}

// requireDatabase refuses a read whose stamp names another database than the
// one asked for. On a shared session the stamp is the database's own row in
// information_schema.SCHEMATA, as the server found it with its own
// comparison of names (§2 R7); no row means the database is gone or hidden.
func requireDatabase(stamp model.Stamp, database string) error {
	if stamp.Evidence.Name == "" {
		return &model.Error{Kind: model.ErrNotFound, Message: fmt.Sprintf("the database %q was not found or is not visible to this login", database)}
	}
	if stamp.Evidence.Name != database {
		return invalidRead("the server reports database %q, not %q; the read is not used", stamp.Evidence.Name, database)
	}
	return nil
}

// decodeStamp reads stampSQL's row (none when the database is not listed)
// and the login's grants, which decide coverage (grants.go).
func decodeStamp(facts *serverFacts, stampSet, grantSet resultSet) (model.Stamp, grants, error) {
	granted, err := decodeGrants(grantSet)
	if err != nil {
		return model.Stamp{}, grants{}, err
	}
	switch len(stampSet.rows) {
	case 0:
		return model.Stamp{Coverage: model.CoverageUnproven}, granted, nil
	case 1:
	default:
		return model.Stamp{}, grants{}, invalidRead("the identity stamp returned %d rows", len(stampSet.rows))
	}
	f := fieldsOf("stamp", stampSet, 0)
	stamp := model.Stamp{
		Evidence:  databaseEvidence(f, facts),
		Principal: f.text("principal"),
		SessionID: int(f.integer("session_id")),
		Coverage:  model.CoverageUnproven,
	}
	if granted.fullCoverage(facts.mariaDB) {
		stamp.Coverage = model.CoverageFull
	}
	return stamp, granted, f.err
}

// notRecorded is the creation date of every database. MySQL and MariaDB keep
// none that a login can read; the core requires a value and compares it only
// when a GUID is missing, which it never is here.
const notRecorded = "not recorded by MySQL"

// databaseEvidence reads the columns that stampSQL and databasesSQL share.
// The GUID is the server's identity and the database's name (serverFacts
// identity): MySQL has no id of its own for a database, so a database that
// is dropped and created again under the same name has the same GUID.
func databaseEvidence(f *fields, facts *serverFacts) model.DatabaseEvidence {
	name := f.text("database_name")
	guid := facts.identity() + "/" + name
	return model.DatabaseEvidence{
		Name:       name,
		GUID:       &guid,
		CreateDate: notRecorded,
		State:      "ONLINE", // a listed database is open; the engine has no other state
		ServerName: f.text("server_name"),
		Note:       facts.evidenceNote(),
	}
}

// evidenceNote says what the GUID cannot tell apart (identity).
func (f *serverFacts) evidenceNote() string {
	if f.mariaDB {
		return "MariaDB has no identity of its own for a server or a database, so the GUID is the host name, port and data directory with the database's name: a server set up again in the same place, or a database made again under its name, looks the same."
	}
	return "MySQL has no identity of its own for a database, so the GUID is the server's UUID with the database's name: a database dropped and made again under its name looks the same."
}

// ---------------------------------------------------------------- result sets

// resultSet is one SELECT's column names and rows. Bytes are kept as strings,
// numbers as int64, NULL as nil.
type resultSet struct {
	columns []string
	rows    [][]any
}

// readAll runs one call and reads every result set to its end. Statements
// without a result, such as START TRANSACTION, give none. On a catalog
// session the server stops at the first error and the driver returns it.
func readAll(ctx context.Context, session *sql.Conn, text string, args ...any) ([]resultSet, error) {
	rows, err := session.QueryContext(ctx, text, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sets []resultSet
	for more := true; more; more = rows.NextResultSet() {
		set, err := scanResultSet(rows)
		if err != nil {
			return nil, err
		}
		if set.columns != nil {
			sets = append(sets, set)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return sets, nil
}

// scanResultSet reads the rows of the current result set.
func scanResultSet(rows *sql.Rows) (resultSet, error) {
	columns, err := rows.Columns()
	if err != nil || len(columns) == 0 {
		return resultSet{}, err
	}
	set := resultSet{columns: columns}
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(values))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			return set, err
		}
		for i, value := range values {
			if raw, ok := value.([]byte); ok {
				values[i] = string(raw)
			}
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
	default:
		return a == b
	}
}

// ---------------------------------------------------------------- batches

// readArgs are the values a read's statements filter on besides the
// database: the names of the objects a detail or source read takes.
type readArgs struct {
	relations, routines, triggers, constraints []string
}

// batch is the text of one call and its arguments, which the driver puts in
// place of each ? (session.go: InterpolateParams), in order.
type batch struct {
	text string
	args []any
}

// buildRead assembles one read (§5.1): the stamp and the login's grants,
// then the sections, once inside a snapshot or twice without one.
func buildRead(facts *serverFacts, sections []section, database string, args readArgs, pause string) batch {
	if facts.snapshotHolds() {
		return buildBatch(sections, database, args, true, 1, pause)
	}
	return buildBatch(sections, database, args, false, 2, pause)
}

// buildBatch writes the stamp, the grants and passes times the sections,
// inside a read-only snapshot transaction when snapshot is set. pause, from
// a test (hook.go), goes after the first section of the first pass.
func buildBatch(sections []section, database string, args readArgs, snapshot bool, passes int, pause string) batch {
	var b batch
	var text strings.Builder
	add := func(label, statement string, arguments []any) {
		fmt.Fprintf(&text, "-- %s\n%s;\n", label, statement)
		b.args = append(b.args, arguments...)
	}
	if snapshot {
		text.WriteString(startSnapshotSQL + ";\n")
	}
	add("stamp", stampSQL, []any{database})
	add("grants", grantsSQL, nil)
	for pass := 1; pass <= passes; pass++ {
		for _, s := range sections {
			if s.once && pass > 1 {
				continue
			}
			add(fmt.Sprintf("pass %d: %s", pass, s.name), s.sql, s.arguments(database, args))
			if pause != "" && pass == 1 && s.name == sections[0].name {
				add("test pause", pause, nil)
			}
		}
	}
	if snapshot {
		text.WriteString("COMMIT;\n")
	}
	b.text = text.String()
	return b
}

// stampSets is how many result sets come before the sections: the stamp and
// the grants.
const stampSets = 2
