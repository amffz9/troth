package mysql

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	mysqldrv "github.com/go-sql-driver/mysql"

	"troth/internal/model"
)

// Definitions (§4.2) come from SHOW CREATE, which writes them the way the
// server would accept them again: SHOW CREATE TABLE for a table, VIEW,
// PROCEDURE, FUNCTION and TRIGGER for the others. A table's text is made by
// the server from its definition, so it is DefPresent like any other.
//
// SHOW CREATE reads the live definition even inside a snapshot (measured on
// MySQL 8.4), so every definition is read twice, in two passes over all the
// objects, and each object's two texts are compared: that is the object's
// PassesMatched, on both engines. Before them, one batch reads the stamp and
// the objects' own rows, which name each object as the server has it.
//
// A definition this login may not see is hidden, never empty: SHOW CREATE
// VIEW without SHOW VIEW fails with error 1142, and SHOW CREATE PROCEDURE or
// FUNCTION returns NULL for the body of a routine the login neither owns nor
// has the right to see (measured on both engines). Constraints have no text of
// their own, except a check, whose clause is its definition.
//
// Several SHOW CREATE statements go in one call. The server stops a call at
// its first error, so after one the rest are sent again in a new call.

// Server errors that mean this login may not see a definition.
var hiddenNumbers = map[uint16]bool{1142: true, 1143: true, 1044: true, 1227: true}

// Source reads one object's definition.
func (c *conn) Source(ctx context.Context, db model.DatabaseRef, key model.ObjectKey) (model.SourceText, model.ReadEvidence, error) {
	results, evidence, err := c.Sources(ctx, db, []model.ObjectKey{key})
	if err != nil {
		return model.SourceText{}, evidence, err
	}
	return results[0].Source, results[0].Evidence, results[0].Err
}

// definitionStatement is one SHOW CREATE and the column that holds the text.
type definitionStatement struct {
	text, nameColumn, column string
}

func definitionStatementFor(class model.Class, database, name string) (definitionStatement, bool) {
	qualified := quoteName(database) + "." + quoteName(name)
	switch class {
	case model.ClassTable:
		return definitionStatement{"SHOW CREATE TABLE " + qualified, "Table", "Create Table"}, true
	case model.ClassView:
		return definitionStatement{"SHOW CREATE VIEW " + qualified, "View", "Create View"}, true
	case model.ClassProcedure:
		return definitionStatement{"SHOW CREATE PROCEDURE " + qualified, "Procedure", "Create Procedure"}, true
	case model.ClassFunction:
		return definitionStatement{"SHOW CREATE FUNCTION " + qualified, "Function", "Create Function"}, true
	case model.ClassTrigger:
		return definitionStatement{"SHOW CREATE TRIGGER " + qualified, "Trigger", "SQL Original Statement"}, true
	}
	return definitionStatement{}, false
}

// statementResult is what one statement of a call returned.
type statementResult struct {
	set resultSet
	err error // a server error for this statement alone
}

// Sources reads several definitions, like Details.
func (c *conn) Sources(ctx context.Context, db model.DatabaseRef, keys []model.ObjectKey) ([]model.SourceResult, model.ReadEvidence, error) {
	objects, args, err := wantedOf(keys)
	if err != nil {
		return nil, model.ReadEvidence{}, err
	}
	// SHOW CREATE is no part of a snapshot on either engine, so a source is
	// read twice and compared.
	evidence := model.ReadEvidence{StatementID: "mysql/source/1", Method: model.ReadTwoPass, StartedAt: time.Now()}
	size := len(args.relations)
	var sent atomic.Pointer[string]
	var stamp atomic.Pointer[model.Stamp]
	results := make([]model.SourceResult, len(objects))
	matched, mismatches := make([]bool, len(objects)), make([]string, len(objects))
	for i := range matched {
		matched[i] = true // one read of the object's own row has nothing to compare
	}
	err = c.withSession(ctx, func(ctx context.Context, session *sql.Conn, facts *serverFacts) error {
		sections := identitySections(facts, size)
		identity := buildBatch(sections, db.Name, args, false, 1, "")
		sent.Store(&identity.text)
		sets, err := readAll(ctx, session, identity.text, identity.args...)
		if err != nil {
			return err
		}
		if len(sets) != stampSets+len(sections) {
			return invalidRead("the source read returned %d result sets, expected %d", len(sets), stampSets+len(sections))
		}
		read, _, err := decodeStamp(facts, sets[0], sets[1])
		if err != nil {
			return err
		}
		stamp.Store(&read)
		if err := requireDatabase(read, db.Name); err != nil {
			return err
		}
		pass := sets[stampSets:]

		// The objects as the server has them, and the statement for each.
		var statements []string
		reads := make([]*definitionRead, len(objects))
		for i, object := range objects {
			if object.err != nil {
				results[i].Err = object.err
				continue
			}
			own, err := rowsOf(sections, pass, object.group, object.owner)
			if err != nil {
				return err
			}
			reader := detailReader{db: db.ID, database: db.Name, mariaDB: facts.mariaDB, sets: bySection(sections, own)}
			detail, err := reader.decode(object)
			if err != nil {
				results[i].Err = err
				continue
			}
			results[i].Source.Object = detail.Object
			statement, ok := definitionStatementFor(detail.Object.Key.Class, db.Name, detail.Object.Name)
			if !ok {
				results[i].Source.Definition = constraintDefinition(detail)
				continue
			}
			reads[i] = &definitionRead{statement: statement, first: len(statements)}
			statements = append(statements, statement.text)
		}
		count := len(statements)
		statements = append(statements, statements...) // the second pass
		text := strings.Join(statements, ";\n")
		if text != "" {
			all := identity.text + "-- definitions, read twice\n" + text + ";\n"
			sent.Store(&all)
		}
		answers, err := runStatements(ctx, session, statements)
		if err != nil {
			return err
		}
		for i, read := range reads {
			if read == nil {
				continue
			}
			results[i].Source.Definition, matched[i], mismatches[i], results[i].Err =
				read.decode(answers[read.first], answers[read.first+count], detailName(results[i].Source.Object), c.password)
		}
		return nil
	})
	evidence.FinishedAt = time.Now()
	if text := sent.Load(); text != nil {
		evidence.StatementSQL = *text
	}
	if read := stamp.Load(); read != nil {
		evidence.Stamp = *read
	}
	if err != nil {
		return nil, evidence, err
	}
	evidence.PassesMatched = true
	for i := range results {
		own := evidence
		own.PassesMatched, own.Mismatch = matched[i], mismatches[i]
		if !own.PassesMatched {
			evidence.PassesMatched = false
			if evidence.Mismatch == "" {
				evidence.Mismatch = own.Mismatch
			}
		}
		results[i].Evidence = own
	}
	for i := range results {
		results[i].Evidence.Stamp = evidence.Stamp
	}
	return results, evidence, nil
}

func detailName(object model.Object) string { return object.Name }

// constraintDefinition is a check's clause; other constraints have none.
func constraintDefinition(detail model.ObjectDetail) model.Definition {
	for _, p := range detail.Properties {
		if p.Name == "Definition" {
			return present("CHECK (" + p.Value + ")")
		}
	}
	return absent
}

// definitionRead is one object's SHOW CREATE, at index first of the first
// pass.
type definitionRead struct {
	statement definitionStatement
	first     int
}

// decode compares an object's two answers and returns its definition.
func (d *definitionRead) decode(first, second statementResult, name, password string) (model.Definition, bool, string, error) {
	definition, err := d.one(first, name, password)
	again, errAgain := d.one(second, name, password)
	if err != nil || errAgain != nil {
		if err == nil {
			err = errAgain
		}
		// The same error twice is a stable answer; anything else changed.
		if !sameError(first.err, second.err) {
			return model.Definition{}, false, "definition: the two reads did not end the same way", nil
		}
		return model.Definition{}, true, "", err
	}
	if definition != again {
		return model.Definition{}, false, "definition: the text differs between the two reads", nil
	}
	return definition, true, "", nil
}

func sameError(a, b error) bool {
	var x, y *mysqldrv.MySQLError
	if errors.As(a, &x) && errors.As(b, &y) {
		return x.Number == y.Number
	}
	return a == nil && b == nil
}

// one decodes one answer.
func (d *definitionRead) one(answer statementResult, name, password string) (model.Definition, error) {
	if answer.err != nil {
		var serverErr *mysqldrv.MySQLError
		if errors.As(answer.err, &serverErr) && hiddenNumbers[serverErr.Number] {
			return model.Definition{State: model.DefHidden}, nil
		}
		return model.Definition{}, classify(context.Background(), answer.err, phaseConnect, nil, password)
	}
	set := answer.set
	if len(set.rows) != 1 {
		return model.Definition{}, invalidRead("%s returned %d rows", d.statement.text, len(set.rows))
	}
	f := fieldsOf("definition", set, 0)
	if got := f.text(d.statement.nameColumn); got != name && f.err == nil {
		return model.Definition{}, invalidRead("%s answered for %q", d.statement.text, got)
	}
	definition := model.Definition{State: model.DefHidden}
	if !f.isNull(d.statement.column) {
		definition = present(f.text(d.statement.column))
	}
	return definition, f.err
}

// runStatements sends statements several to a call and returns each one's
// answer. A server error ends a call; it is kept as that statement's answer
// and the next call starts after it. Any other error ends the read.
func runStatements(ctx context.Context, session *sql.Conn, statements []string) ([]statementResult, error) {
	answers := make([]statementResult, len(statements))
	for next := 0; next < len(statements); {
		rows, err := session.QueryContext(ctx, strings.Join(statements[next:], ";\n"))
		if err != nil {
			if !isServerError(err) {
				return nil, err
			}
			answers[next].err = err
			next++
			continue
		}
		for {
			set, err := scanResultSet(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			if next >= len(statements) {
				rows.Close()
				return nil, invalidRead("the server returned more answers than statements were sent")
			}
			answers[next].set = set
			next++
			if !rows.NextResultSet() {
				break
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			if !isServerError(err) || next >= len(statements) {
				return nil, err
			}
			answers[next].err = err
			next++
			continue
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return answers, nil
}

func isServerError(err error) bool {
	var serverErr *mysqldrv.MySQLError
	return errors.As(err, &serverErr)
}
