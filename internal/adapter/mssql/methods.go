package mssql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"troth/internal/model"
)

// The model.Conn methods. Each read is one batch from statements.go, run by
// runRead (batch.go) or withSession (session.go), and decoded by the
// decode_*.go files. None of them retries (§5.1).

// Server reads the server unit on a session in master: the server, the login
// and every database the login can list, with its evidence (§3.2). It also
// learns which optional catalog views exist.
func (c *conn) Server(ctx context.Context) (model.ServerInfo, []model.DatabaseEvidence, error) {
	var info model.ServerInfo
	var databases []model.DatabaseEvidence
	text := serverBatch
	err := c.withSession(ctx, "master", func(ctx context.Context, session *sql.Conn) error {
		sets, err := readAll(ctx, session, text)
		if err != nil {
			return err
		}
		if len(sets) != 2 {
			return invalidRead("the server read returned %d result sets, expected 2", len(sets))
		}
		if info, err = decodeServerInfo(sets[0]); err != nil {
			return err
		}
		if databases, err = decodeDatabases(sets[1]); err != nil {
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
		return model.ServerInfo{}, nil, explainAzure(err)
	}
	return info, databases, nil
}

// recoveryStatusView holds a database's GUID, which Troth knows a database
// by. Azure SQL Database does not have it.
const recoveryStatusView = "sys.database_recovery_status"

// explainAzure says what is wrong when the server does not know
// recoveryStatusView (error 208), in place of the server's bare "Invalid
// object name". Any other error is returned as it is.
func explainAzure(err error) error {
	var refused *model.Error
	if !errors.As(err, &refused) || refused.Code != 208 || !strings.Contains(refused.Message, recoveryStatusView) {
		return err
	}
	explained := *refused
	explained.Message = "This server has no " + recoveryStatusView + ", as Azure SQL Database does not. " +
		"Troth cannot read Azure SQL Database yet; SQL Server and Azure SQL Managed Instance it can. (" + refused.Message + ")"
	return &explained
}

// decodeServerInfo reads serverInfoSQL's single row.
func decodeServerInfo(set resultSet) (model.ServerInfo, error) {
	if len(set.rows) != 1 {
		return model.ServerInfo{}, invalidRead("server: %d rows, expected 1", len(set.rows))
	}
	f := fieldsOf("server", set, 0)
	info := model.ServerInfo{
		ServerName: f.text("server_name"),
		Version:    f.text("version"),
		Edition:    f.text("edition"),
		Principal:  f.text("principal"),
		IsSysadmin: f.integer("is_sysadmin") == 1,
	}
	// Only sysadmin members are promised every database row: DENY does not
	// apply to them, and offline databases are hidden from others (§3.2).
	info.CanListAll = info.IsSysadmin
	return info, f.err
}

// decodeDatabases reads databasesSQL.
func decodeDatabases(set resultSet) ([]model.DatabaseEvidence, error) {
	databases := []model.DatabaseEvidence{}
	err := each("databases", set, func(f *fields) error {
		databases = append(databases, model.DatabaseEvidence{
			Name:       f.text("name"),
			GUID:       f.textOrNil("database_guid"),
			CreateDate: f.text("create_date"),
			State:      f.text("state"),
			ServerName: f.text("server_name"),
		})
		return nil
	})
	return databases, err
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

// Names reads the names-and-edges unit (§4.4). When the passes differ, or a
// foreign key end is missing under full coverage (§4.3), it returns no data
// and evidence with PassesMatched=false.
func (c *conn) Names(ctx context.Context, db model.DatabaseRef) (model.NamesAndEdges, model.ReadEvidence, error) {
	result, evidence, err := c.runRead(ctx, db.Name, "names", namesSections)
	if err != nil || !evidence.PassesMatched {
		return model.NamesAndEdges{}, evidence, err
	}
	fullCoverage := result.stamp.Coverage == model.CoverageFull
	names, mismatch, err := decodeNames(db.ID, result.features, bySection(result.sections, result.firstPass), fullCoverage)
	if err != nil {
		return model.NamesAndEdges{}, evidence, err
	}
	if mismatch != "" {
		evidence.PassesMatched, evidence.Mismatch = false, mismatch
		return model.NamesAndEdges{}, evidence, nil
	}
	return names, evidence, nil
}

// SecondSource reads every visible column from INFORMATION_SCHEMA (§7).
func (c *conn) SecondSource(ctx context.Context, db model.DatabaseRef) ([]model.NamedColumn, model.ReadEvidence, error) {
	result, evidence, err := c.runRead(ctx, db.Name, "second-source", secondSourceSections)
	if err != nil || !evidence.PassesMatched {
		return nil, evidence, err
	}
	columns, err := decodeSecondSource(bySection(result.sections, result.firstPass))
	if err != nil {
		return nil, evidence, err
	}
	return columns, evidence, nil
}

// Resolve asks the server to find a schema-scoped name, compared with the
// server's own collation (§2 R7). It is a single SELECT, not a double-pass
// read: the core re-reads the object it finds.
func (c *conn) Resolve(ctx context.Context, db model.DatabaseRef, name model.QualifiedName) (model.ObjectKey, model.Resolution, error) {
	var key model.ObjectKey
	resolution := model.ResolvedCannotTell
	err := c.withSession(ctx, db.Name, func(ctx context.Context, session *sql.Conn) error {
		sets, err := readAll(ctx, session, resolveBatch, sql.Named("schema", name.Schema), sql.Named("name", name.Name))
		if err != nil {
			return err
		}
		if len(sets) != 2 {
			return invalidRead("resolve returned %d result sets", len(sets))
		}
		stamp, err := decodeStamp(sets[0])
		if err != nil {
			return err
		}
		if err := requireDatabase(stamp, db.Name); err != nil {
			return err
		}
		key, resolution, err = decodeResolve(db.ID, sets[1])
		return err
	})
	if err != nil {
		return model.ObjectKey{}, model.ResolvedCannotTell, err
	}
	return key, resolution, nil
}

// decodeResolve reads resolveSQL: no row is "not visible", one row is the
// object, more than one cannot happen in a consistent read.
func decodeResolve(db model.DatabaseID, set resultSet) (model.ObjectKey, model.Resolution, error) {
	switch len(set.rows) {
	case 0:
		return model.ObjectKey{}, model.ResolvedNotVisible, nil
	case 1:
	default:
		return model.ObjectKey{}, model.ResolvedCannotTell, invalidRead("resolve found %d objects for one name", len(set.rows))
	}
	f := fieldsOf("resolve", set, 0)
	objectType := f.text("type")
	key, ok := objectKey(db, objectType, f.integer("object_id"), f.integer("parent_object_id"), f.text("create_date"))
	if f.err != nil {
		return model.ObjectKey{}, model.ResolvedCannotTell, f.err
	}
	if !ok {
		return model.ObjectKey{}, model.ResolvedCannotTell, &model.Error{Kind: model.ErrOther, Message: fmt.Sprintf("the name belongs to an object of type %s, which this adapter does not read", objectType)}
	}
	return key, model.ResolvedFound, nil
}

func (c *conn) lockTimeoutMS() int { return int(c.opts.LockTimeout.Milliseconds()) }
