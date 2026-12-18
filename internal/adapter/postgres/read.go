package postgres

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"troth/internal/model"
)

// A read (design §5.1) is one message to the server: a transaction at
// REPEATABLE READ, READ ONLY, with a lock timeout and a statement timeout,
// then the stamp, then every section once, then COMMIT. PostgreSQL versions
// its catalog like any other table, so every SELECT in the transaction sees
// the same snapshot, and a read is consistent without being read twice
// ("each engine gets its own way to a consistent read"). The evidence reports
// PassesMatched = true for every read that completes.
//
// Not everything follows the snapshot. The plain catalog rows do; the
// functions that deparse or name things use the system caches, which hold the
// newest committed version, not the snapshot's: pg_get_indexdef,
// pg_get_viewdef, pg_get_functiondef, pg_get_triggerdef,
// pg_get_constraintdef, pg_get_expr, pg_get_partkeydef,
// pg_get_function_identity_arguments, pg_get_function_result and
// format_type. A change committed while a read runs can therefore show in
// their text while the rows around them show the state before it. When such a
// function finds that the object of a row is gone (it returns NULL), the read
// says so as a mismatch instead of showing the object without its text
// (decoders); the core then reads again. pg_get_viewdef, and on newer servers
// pg_get_expr, also take a share lock on the relation, so a table that another
// session holds exclusively makes a detail read wait, up to the lock timeout.

// serverFeatures is what the server behind one session has. It is asked once
// per session; another session may reach another server (§3.1).
type serverFeatures struct {
	version         int  // server_version_num, such as 170002
	canReadSystemID bool // EXECUTE on pg_control_system()
}

// section is one SELECT inside a read.
type section struct {
	name string
	sql  string
}

// sectionsFor builds a read's sections for a server. Nil means a read of the
// stamp only (Probe).
type sectionsFor func(serverFeatures) []section

// sectionSets is a read's result sets by section name.
type sectionSets map[string]resultSet

// readResult is a decoded read.
type readResult struct {
	features      serverFeatures
	defaultSchema string
	stamp         model.Stamp
	systemID      *string // the cluster's system identifier, when this login may read it
	sets          sectionSets
	link          linkEvidence // the connection of the session that answered
}

// runRead sends one read on a session in db and checks its shape. It never
// retries (§5.1).
func (c *conn) runRead(ctx context.Context, database, statementID string, sections sectionsFor) (readResult, model.ReadEvidence, error) {
	evidence := model.ReadEvidence{StatementID: "postgres/" + statementID + "/1", Method: model.ReadSnapshot, StartedAt: time.Now()}
	var sent atomic.Pointer[string]
	var answered atomic.Pointer[readResult]
	err := c.withSession(ctx, database, func(ctx context.Context, s *session) error {
		features, err := c.serverFeaturesOf(ctx, s)
		if err != nil {
			return err
		}
		if setting := s.pg.ParameterStatus("standard_conforming_strings"); setting != "on" {
			// Literals in the statements (quoteLiteral) are written for it.
			return invalidRead("the session reports standard_conforming_strings %q, not on; nothing was read", setting)
		}
		var list []section
		if sections != nil {
			list = sections(features)
		}
		text := buildRead(list, features, c.lockTimeoutMS(), statementTimeoutMS(ctx), c.activeHook())
		sent.Store(&text)
		sets, err := readAll(ctx, s, text)
		if err != nil {
			return err
		}
		result, err := c.splitRead(database, features, list, sets)
		result.link = s.link
		if err == nil || result.stamp.Evidence.Name != "" {
			answered.Store(&result)
		}
		return err
	})
	evidence.FinishedAt = time.Now()
	if text := sent.Load(); text != nil {
		evidence.StatementSQL = *text
	}
	var finished readResult
	if result := answered.Load(); result != nil {
		finished = *result
	}
	evidence.Stamp = finished.stamp
	if err != nil {
		return readResult{}, evidence, err
	}
	evidence.PassesMatched = true
	return finished, evidence, nil
}

// serverFeaturesOf asks the session's server what it has, once per session.
func (c *conn) serverFeaturesOf(ctx context.Context, s *session) (serverFeatures, error) {
	if s.features != nil {
		return *s.features, nil
	}
	sets, err := readAll(ctx, s, featuresSQL)
	if err != nil {
		return serverFeatures{}, err
	}
	if len(sets) != 1 || len(sets[0].rows) != 1 {
		return serverFeatures{}, invalidRead("the question about the server's features returned %d result sets", len(sets))
	}
	f := fieldsOf("features", sets[0], 0)
	features := serverFeatures{version: int(f.integer("version")), canReadSystemID: f.flag("can_read_system_identifier")}
	if f.err != nil {
		return serverFeatures{}, f.err
	}
	s.features = &features
	return features, nil
}

// splitRead checks the shape of a read's result sets and decodes the stamp.
func (c *conn) splitRead(database string, features serverFeatures, sections []section, sets []resultSet) (readResult, error) {
	if want := 2 + len(sections); len(sets) != want {
		return readResult{}, invalidRead("the read returned %d result sets, expected %d", len(sets), want)
	}
	result := readResult{features: features, sets: sectionSets{}}
	if len(sets[0].rows) != 1 {
		return result, invalidRead("the session's default schema came back in %d rows", len(sets[0].rows))
	}
	head := fieldsOf("context", sets[0], 0)
	result.defaultSchema = head.text("default_schema")
	if head.err != nil {
		return result, head.err
	}
	stamp, systemID, err := c.decodeStamp(sets[1])
	if err != nil {
		return result, err
	}
	result.stamp, result.systemID = stamp, systemID
	if err := requireDatabase(stamp, database); err != nil {
		return result, err
	}
	for i, s := range sections {
		result.sets[s.name] = sets[2+i]
	}
	return result, nil
}

// requireDatabase refuses a read whose session was in another database. A
// PostgreSQL session cannot change its database, so this guards against a
// mistake in the program, such as asking one database's pool for another.
func requireDatabase(stamp model.Stamp, database string) error {
	if stamp.Evidence.Name != database {
		return invalidRead("the session reports database %q, not %q; the read is not used", stamp.Evidence.Name, database)
	}
	return nil
}

// notRecorded stands in the evidence's creation date, which PostgreSQL does
// not keep. The core needs a value and compares it only when no GUID is seen.
const notRecorded = "not recorded by PostgreSQL"

// decodeStamp reads stampSQL's single row (§3.2). The GUID is the cluster's
// system identifier with the database's oid: a database made again, or the
// same name in a container created again, has another one. Without the right
// to read the system identifier it is the profile's address with the oid,
// which proves less, and the evidence's note says so.
func (c *conn) decodeStamp(set resultSet) (model.Stamp, *string, error) {
	return c.decodeStampWith(set, nil)
}

// decodeStampWith is decodeStamp with the system identifier known already,
// when knownSystemID is not nil (a query session reads it once, query.go).
func (c *conn) decodeStampWith(set resultSet, knownSystemID *string) (model.Stamp, *string, error) {
	if len(set.rows) != 1 {
		return model.Stamp{}, nil, invalidRead("the identity stamp returned %d rows", len(set.rows))
	}
	f := fieldsOf("stamp", set, 0)
	systemID := f.textOrNil("system_identifier")
	if knownSystemID != nil {
		systemID = knownSystemID
	}
	evidence := c.databaseEvidence(f.text("database_name"), f.text("database_oid"), systemID, f.flag("allows_connections"))
	stamp := model.Stamp{
		Evidence:  evidence,
		Principal: f.text("principal"),
		SessionID: int(f.integer("session_id")),
		// Every role sees every catalog row in PostgreSQL, and no definition is
		// withheld from anybody, so the list is always complete (§4.2).
		Coverage: model.CoverageFull,
	}
	return stamp, systemID, f.err
}

// databaseEvidence builds one database's evidence, the same way for the
// server list and for the stamp of a read, so that the two compare equal.
func (c *conn) databaseEvidence(name, oid string, systemID *string, allowsConnections bool) model.DatabaseEvidence {
	evidence := model.DatabaseEvidence{Name: name, CreateDate: notRecorded, State: "ONLINE"}
	if !allowsConnections {
		evidence.State = "NOT ACCEPTING CONNECTIONS"
	}
	address := c.transport.address()
	var guid string
	if systemID != nil && *systemID != "" {
		guid = *systemID + "/" + oid
		evidence.ServerName = "system identifier " + *systemID
	} else {
		guid = address + "/" + oid
		evidence.ServerName = address
		evidence.Note = "This login may not read the cluster's system identifier, so the GUID is the address with the database's oid: another server at this address could give the same one."
	}
	evidence.GUID = &guid
	return evidence
}

func (t *transport) address() string { return fmt.Sprintf("%s:%d", t.host, t.port) }

// readAll sends one message of statements and reads the answer to its end. It
// returns the result of every SELECT in order, or the first error. The
// server stops at the first error and skips the rest of the message.
func readAll(ctx context.Context, s *session, text string) ([]resultSet, error) {
	multi := s.pg.Exec(ctx, text)
	var sets []resultSet
	for multi.NextResult() {
		reader := multi.ResultReader()
		descriptions := reader.FieldDescriptions()
		isSelect := descriptions != nil // a statement without rows has no description
		var set resultSet
		if isSelect {
			set.columns = make([]string, len(descriptions))
			for i, d := range descriptions {
				set.columns[i] = d.Name
			}
		}
		for reader.NextRow() {
			values := reader.Values()
			row := make([]*string, len(values))
			for i, value := range values {
				if value != nil {
					text := string(value)
					row[i] = &text
				}
			}
			set.rows = append(set.rows, row)
		}
		if _, err := reader.Close(); err != nil {
			break // multi.Close returns it
		}
		if isSelect {
			sets = append(sets, set)
		}
	}
	if err := multi.Close(); err != nil {
		return nil, err
	}
	return sets, nil
}

func (c *conn) lockTimeoutMS() int { return int(c.opts.LockTimeout.Milliseconds()) }

// statementTimeoutMS ends a statement on the server shortly before the call's
// deadline, so that a slow read fails with the server's own error and the
// session stays usable, instead of being closed by the deadline.
func statementTimeoutMS(ctx context.Context) int {
	deadline, ok := ctx.Deadline()
	if !ok {
		return 0 // no limit; withSession always sets one
	}
	remaining := time.Until(deadline) - 250*time.Millisecond
	return int(max(remaining, time.Millisecond).Milliseconds())
}

// hookPoint names a place between statements of a read where the test-only
// pause hook (hook.go) may insert a statement: "before:<section>" or "end".
type hookPoint string

// buildRead assembles one read. The default schema is asked before the
// search path is set; everything after that is read with only pg_catalog on
// the path, so that names in the server's text (format_type, pg_get_*) are
// qualified the same way for every login, and no object of the user's can
// stand in for a catalog function or operator.
func buildRead(sections []section, features serverFeatures, lockTimeoutMS, statementTimeoutMS int, hook func(hookPoint) string) string {
	var b strings.Builder
	insertHook := func(point hookPoint) {
		if hook == nil {
			return
		}
		if statement := hook(point); statement != "" {
			b.WriteString(statement + "\n")
		}
	}
	b.WriteString(readOpening(lockTimeoutMS, statementTimeoutMS))
	b.WriteString("-- stamp\n" + stampSQL(features) + ";\n")
	for _, s := range sections {
		insertHook(hookPoint("before:" + s.name))
		fmt.Fprintf(&b, "-- %s\n%s;\n", s.name, s.sql)
	}
	insertHook("end")
	b.WriteString("COMMIT;\n")
	return b.String()
}
