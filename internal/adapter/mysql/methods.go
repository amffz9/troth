package mysql

import (
	"context"
	"database/sql"
	"slices"

	"troth/internal/model"
)

// The model.Conn methods. Each read is one call from statements.go, run by
// runRead (read.go) or withSession (session.go), and decoded by the decode_*
// files. None of them retries (§5.1).

// Server reads the server unit (§3.2): the server, the login and every
// database the login can list, with its evidence. The server's own databases
// come last (SystemDatabases).
func (c *conn) Server(ctx context.Context) (model.ServerInfo, []model.DatabaseEvidence, error) {
	var info model.ServerInfo
	var databases []model.DatabaseEvidence
	err := c.withSession(ctx, func(ctx context.Context, session *sql.Conn, facts *serverFacts) error {
		sets, err := readAll(ctx, session, serverSQL)
		if err != nil {
			return err
		}
		if len(sets) != 3 {
			return invalidRead("the server read returned %d result sets, expected 3", len(sets))
		}
		if len(sets[0].rows) != 1 {
			return invalidRead("server: %d rows, expected 1", len(sets[0].rows))
		}
		f := fieldsOf("server", sets[0], 0)
		info.Principal = f.text("principal")
		if f.err != nil {
			return f.err
		}
		granted, err := decodeGrants(sets[1])
		if err != nil {
			return err
		}
		info.ServerName = facts.hostname
		info.Version = facts.version
		info.Edition = edition(facts)
		info.IsSysadmin = granted.isAdministrator()
		info.CanListAll = granted.canListAll()
		if databases, err = decodeDatabases(sets[2], facts); err != nil {
			return err
		}
		// The peer and certificate are those of the session that answered;
		// another session may have reached another server.
		if socket := c.socketOf(session); socket != nil {
			info.PeerAddress = socket.link.peer
			info.CertSHA256 = socket.link.certSHA256
			info.TLSState = c.transport.tlsState(socket.link)
		}
		return nil
	})
	if err != nil {
		return model.ServerInfo{}, nil, err
	}
	return info, databases, nil
}

// edition names the engine and its build.
func edition(facts *serverFacts) string {
	engine := "MySQL"
	if facts.mariaDB {
		engine = "MariaDB"
	}
	if facts.comment != "" {
		return engine + " (" + facts.comment + ")"
	}
	return engine
}

// decodeDatabases reads the database list, the server's own databases last.
func decodeDatabases(set resultSet, facts *serverFacts) ([]model.DatabaseEvidence, error) {
	var user, system []model.DatabaseEvidence
	err := each("databases", set, func(f *fields) error {
		evidence := databaseEvidence(f, facts)
		if slices.Contains(SystemDatabases(), evidence.Name) {
			system = append(system, evidence)
		} else {
			user = append(user, evidence)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(system, func(a, b model.DatabaseEvidence) int {
		return slices.Index(SystemDatabases(), a.Name) - slices.Index(SystemDatabases(), b.Name)
	})
	return append(append([]model.DatabaseEvidence{}, user...), system...), nil
}

// Probe returns the identity evidence of the database, as a session reads it
// (§3.2). On MySQL a session is not opened in a database: the stamp is the
// database's own row, read on a catalog session.
func (c *conn) Probe(ctx context.Context, db model.DatabaseRef) (model.Stamp, error) {
	result, _, err := c.runRead(ctx, db.Name, "probe", nil, readArgs{})
	if err != nil {
		return model.Stamp{}, err
	}
	return result.stamp, nil
}

// Names reads the names-and-edges unit (§4.4). When the read was not
// consistent it returns no data and evidence with PassesMatched=false.
func (c *conn) Names(ctx context.Context, db model.DatabaseRef) (model.NamesAndEdges, model.ReadEvidence, error) {
	result, evidence, err := c.runRead(ctx, db.Name, "names", namesSections, readArgs{})
	if err != nil || !evidence.PassesMatched {
		return model.NamesAndEdges{}, evidence, err
	}
	reader := namesReader{
		db: db.ID, database: db.Name, mariaDB: result.facts.mariaDB,
		fullCoverage: result.stamp.Coverage == model.CoverageFull,
		sets:         bySection(result.sections, result.firstPass),
	}
	names, mismatch, err := reader.decode()
	if err != nil {
		return model.NamesAndEdges{}, evidence, err
	}
	if mismatch != "" {
		evidence.PassesMatched, evidence.Mismatch = false, mismatch
		return model.NamesAndEdges{}, evidence, nil
	}
	return names, evidence, nil
}

// SecondSource lists every column of every table and view (§7). MySQL has
// no second catalog: this is information_schema again, read at another time
// on whatever session the pool gives (doc.go).
func (c *conn) SecondSource(ctx context.Context, db model.DatabaseRef) ([]model.NamedColumn, model.ReadEvidence, error) {
	result, evidence, err := c.runRead(ctx, db.Name, "second-source", secondSourceSections, readArgs{})
	if err != nil || !evidence.PassesMatched {
		return nil, evidence, err
	}
	columns := []model.NamedColumn{}
	err = each("columns", result.firstPass[0], func(f *fields) error {
		if schema := f.text("schema_name"); schema != db.Name && f.err == nil {
			return invalidRead("columns: a row of database %q came back in the read of %q", schema, db.Name)
		}
		objectType := f.text("table_type")
		if class, ok := relationClass(objectType); ok && class == model.ClassTable {
			objectType = "BASE TABLE" // MariaDB's SYSTEM VERSIONED tables are tables
		}
		columns = append(columns, model.NamedColumn{
			Object: f.text("table_name"), Column: f.text("name"), Type: f.text("column_type"),
			Ordinal: int(f.integer("ordinal")), ObjectType: objectType,
		})
		return nil
	})
	if err != nil {
		return nil, evidence, err
	}
	return columns, evidence, nil
}

// Resolve asks the server to find a name, compared as the server compares
// names (§2 R7): a table or view first, as a name in a FROM clause is, then
// a routine. MySQL has no schema level, so a name qualified with another
// database's name cannot be told here.
func (c *conn) Resolve(ctx context.Context, db model.DatabaseRef, name model.QualifiedName) (model.ObjectKey, model.Resolution, error) {
	if name.Schema != "" && name.Schema != db.Name {
		return model.ObjectKey{}, model.ResolvedCannotTell, nil
	}
	result, _, err := c.runRead(ctx, db.Name, "resolve", resolveSections, readArgs{relations: []string{name.Name}, routines: []string{name.Name}})
	if err != nil {
		return model.ObjectKey{}, model.ResolvedCannotTell, err
	}
	if !result.passesMatched {
		return model.ObjectKey{}, model.ResolvedCannotTell, nil
	}
	return decodeResolve(db, result.firstPass[0], result.firstPass[1])
}

func decodeResolve(db model.DatabaseRef, relations, routines resultSet) (model.ObjectKey, model.Resolution, error) {
	var found []model.ObjectKey
	read := func(section string, set resultSet, key func(f *fields) (model.ObjectKey, bool)) error {
		return each(section, set, func(f *fields) error {
			if schema := f.text("schema_name"); schema != db.Name && f.err == nil {
				return invalidRead("%s: a row of database %q came back in the read of %q", section, schema, db.Name)
			}
			if k, ok := key(f); ok {
				found = append(found, k)
			}
			return nil
		})
	}
	err := read("relations", relations, func(f *fields) (model.ObjectKey, bool) {
		class, ok := relationClass(f.text("table_type"))
		return relationKey(db.ID, db.Name, class, f.text("name")), ok
	})
	if err != nil {
		return model.ObjectKey{}, model.ResolvedCannotTell, err
	}
	if len(found) == 1 {
		return found[0], model.ResolvedFound, nil
	}
	if len(found) > 1 {
		return model.ObjectKey{}, model.ResolvedCannotTell, invalidRead("resolve found %d tables for one name", len(found))
	}
	err = read("routines", routines, func(f *fields) (model.ObjectKey, bool) {
		class, ok := routineClass(f.text("routine_type"))
		return routineKey(db.ID, db.Name, class, f.text("name"), f.text("created")), ok
	})
	if err != nil {
		return model.ObjectKey{}, model.ResolvedCannotTell, err
	}
	switch len(found) {
	case 0:
		return model.ObjectKey{}, model.ResolvedNotVisible, nil
	case 1:
		return found[0], model.ResolvedFound, nil
	}
	// A procedure and a function may share a name; the name alone does not
	// say which is meant.
	return model.ObjectKey{}, model.ResolvedCannotTell, nil
}
