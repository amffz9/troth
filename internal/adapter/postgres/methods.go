package postgres

import (
	"context"
	"strings"

	"troth/internal/model"
)

// The model.Conn methods. Each is one read (read.go) of statements from
// statements.go, decoded by the decode_*.go files. None of them retries
// (§5.1).

// Server reads the server unit on the session in the database Open found:
// the server, the login and every database a session can be opened in, with
// its evidence (§3.2).
func (c *conn) Server(ctx context.Context) (model.ServerInfo, []model.DatabaseEvidence, error) {
	result, _, err := c.runRead(ctx, c.homeDatabase(), "server", serverSections)
	if err != nil {
		return model.ServerInfo{}, nil, err
	}
	info, err := decodeServerInfo(result.sets["server"])
	if err != nil {
		return model.ServerInfo{}, nil, err
	}
	// The cluster's identity is the one the stamp of this read reports.
	systemID := result.systemID
	info.ServerName = result.stamp.Evidence.ServerName
	databases := []model.DatabaseEvidence{}
	err = each("databases", result.sets["databases"], func(f *fields) error {
		databases = append(databases, c.databaseEvidence(f.text("name"), f.text("database_oid"), systemID, f.flag("allows_connections")))
		return nil
	})
	if err != nil {
		return model.ServerInfo{}, nil, err
	}
	// The peer and certificate are those of the session that answered;
	// another session may have reached another server.
	info.PeerAddress = result.link.peer
	info.CertSHA256 = result.link.certSHA256
	info.TLSState = c.transport.tlsState(result.link)
	return info, databases, nil
}

// decodeServerInfo reads serverInfoSQL's single row. Every login can read
// pg_database, so every login can list all databases.
func decodeServerInfo(set resultSet) (model.ServerInfo, error) {
	if len(set.rows) != 1 {
		return model.ServerInfo{}, invalidRead("server: %d rows, expected 1", len(set.rows))
	}
	f := fieldsOf("server", set, 0)
	info := model.ServerInfo{
		Version:    f.text("version"),
		Edition:    "PostgreSQL " + f.text("version_number"),
		Principal:  f.text("principal"),
		IsSysadmin: f.flag("is_superuser"),
		CanListAll: true,
	}
	return info, f.err
}

// Probe opens a session in the database and returns the identity evidence
// that session reports about itself (§3.2).
func (c *conn) Probe(ctx context.Context, db model.DatabaseRef) (model.Stamp, error) {
	result, _, err := c.runRead(ctx, db.Name, "probe", nil)
	if err != nil {
		return model.Stamp{}, err
	}
	return result.stamp, nil
}

// Names reads the names-and-edges unit (§4.4) in one snapshot, outlines
// included. When something changed while the read ran in a way the snapshot
// does not cover, it returns no data and evidence with PassesMatched=false.
func (c *conn) Names(ctx context.Context, db model.DatabaseRef) (model.NamesAndEdges, model.ReadEvidence, error) {
	result, evidence, err := c.runRead(ctx, db.Name, "names", namesSections)
	if err != nil {
		return model.NamesAndEdges{}, evidence, err
	}
	names, mismatch, err := decodeNames(db.ID, result.defaultSchema, result.sets)
	if err != nil {
		return model.NamesAndEdges{}, evidence, err
	}
	if mismatch != "" {
		evidence.PassesMatched, evidence.Mismatch = false, mismatch
		return model.NamesAndEdges{}, evidence, nil
	}
	return names, evidence, nil
}

// SecondSource reads every visible column from the information schema (§7).
func (c *conn) SecondSource(ctx context.Context, db model.DatabaseRef) ([]model.NamedColumn, model.ReadEvidence, error) {
	result, evidence, err := c.runRead(ctx, db.Name, "second-source", secondSourceSections)
	if err != nil {
		return nil, evidence, err
	}
	columns, err := decodeSecondSource(result.sets["information_schema_columns"])
	if err != nil {
		return nil, evidence, err
	}
	return columns, evidence, nil
}

// Resolve asks the server to find a table, view, sequence or routine by
// schema and name, compared by the server (§2 R7).
func (c *conn) Resolve(ctx context.Context, db model.DatabaseRef, name model.QualifiedName) (model.ObjectKey, model.Resolution, error) {
	schema, schemaOK := quoteLiteral(name.Schema)
	object, objectOK := quoteLiteral(name.Name)
	if !schemaOK || !objectOK {
		// PostgreSQL names cannot hold a NUL character.
		return model.ObjectKey{}, model.ResolvedNotVisible, nil
	}
	result, _, err := c.runRead(ctx, db.Name, "resolve", resolveSections(schema, object))
	if err != nil {
		return model.ObjectKey{}, model.ResolvedCannotTell, err
	}
	return decodeResolve(db.ID, result.sets["resolve"])
}

// decodeResolve reads resolveSQL: no row is "not visible or missing" (every
// login sees every catalog row, so it is missing), one row is the object,
// more than one is several objects that share the name: a table and a
// function, or overloads asked for by their bare name.
func decodeResolve(db model.DatabaseID, set resultSet) (model.ObjectKey, model.Resolution, error) {
	switch len(set.rows) {
	case 0:
		return model.ObjectKey{}, model.ResolvedNotVisible, nil
	case 1:
	default:
		return model.ObjectKey{}, model.ResolvedCannotTell, nil
	}
	f := fieldsOf("resolve", set, 0)
	key := model.ObjectKey{DB: db, Class: model.Class(f.text("class")), ID: f.text("object_id"), Signature: f.text("signature")}
	if f.isNull("signature") {
		return model.ObjectKey{}, model.ResolvedCannotTell, nil // dropped while it was being read
	}
	if f.err != nil {
		return model.ObjectKey{}, model.ResolvedCannotTell, f.err
	}
	return key, model.ResolvedFound, nil
}

// quoteLiteral writes s as an SQL string literal. Every session sets
// standard_conforming_strings to on when it logs in (transport.go), and a read
// cannot change it, so a backslash is an ordinary character and doubling the
// quote is the only escape. ok is false for a NUL character, which no
// PostgreSQL text can hold.
func quoteLiteral(s string) (literal string, ok bool) {
	if strings.ContainsRune(s, 0) {
		return "", false
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'", true
}
