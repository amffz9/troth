package sqlite

import (
	"context"
	"strings"

	"troth/internal/model"
)

// The model.Conn methods for the file as a whole. Each is one read (read.go)
// and none retries (§5.1).

// Server reads the server unit: SQLite's version, the operating system user
// and the one database the file is (§3.2). Attached files are not part of it:
// they exist only in the query session that attaches them.
func (c *conn) Server(ctx context.Context) (model.ServerInfo, []model.DatabaseEvidence, error) {
	var version string
	evidence, err := c.read(ctx, model.DatabaseRef{Name: c.name}, "server", func(r *reader) error {
		set, err := r.query(versionSQL)
		if err != nil {
			return err
		}
		if len(set.rows) != 1 {
			return invalidRead("sqlite_version() returned %d rows", len(set.rows))
		}
		f := set.fields(0)
		version = f.text("version")
		return f.err
	})
	if err != nil {
		return model.ServerInfo{}, nil, err
	}
	info := model.ServerInfo{
		ServerName: c.path,
		Version:    version,
		Edition:    "SQLite file, read through modernc.org/sqlite",
		Principal:  c.principal,
		// Whoever can open the file can read all of it: SQLite has no logins
		// and no rights of its own.
		IsSysadmin: true,
		CanListAll: true,
		TLSState:   "not used: a local file, no network",
	}
	return info, []model.DatabaseEvidence{evidence.Stamp.Evidence}, nil
}

// Probe opens the file and returns its evidence as a read sees it (§3.2).
func (c *conn) Probe(ctx context.Context, db model.DatabaseRef) (model.Stamp, error) {
	evidence, err := c.read(ctx, db, "probe", nil)
	if err != nil {
		return model.Stamp{}, err
	}
	return evidence.Stamp, nil
}

// Names reads every table, view and trigger with its outline, and every
// foreign key (§4.4).
func (c *conn) Names(ctx context.Context, db model.DatabaseRef) (model.NamesAndEdges, model.ReadEvidence, error) {
	var names model.NamesAndEdges
	evidence, err := c.read(ctx, db, "names", func(r *reader) error {
		s, err := r.readSchema()
		if err != nil {
			return err
		}
		facts := map[string]*objectFacts{}
		for _, object := range s.objects {
			if !hasColumns(object) {
				continue
			}
			found, err := r.readObject(s, object)
			if err != nil {
				return err
			}
			facts[foldName(object.name)] = found
			r.at(hookObjectRead)
		}
		names = decodeNames(db.ID, s, facts)
		return nil
	})
	if err != nil {
		return model.NamesAndEdges{}, evidence, err
	}
	return names, evidence, nil
}

// Resolve asks SQLite to find a name as it compares names: without regard to
// the case of ASCII letters (§2 R7). There is no schema level; a name
// qualified with main is the same, any other schema is not part of the
// catalog.
func (c *conn) Resolve(ctx context.Context, db model.DatabaseRef, name model.QualifiedName) (model.ObjectKey, model.Resolution, error) {
	if name.Schema != "" && !strings.EqualFold(name.Schema, "main") {
		return model.ObjectKey{}, model.ResolvedNotVisible, nil
	}
	var key model.ObjectKey
	resolution := model.ResolvedNotVisible
	_, err := c.read(ctx, db, "resolve", func(r *reader) error {
		set, err := r.query(resolveSQL, name.Name)
		if err != nil {
			return err
		}
		switch len(set.rows) {
		case 0:
			return nil
		case 1:
		default:
			return invalidRead("resolve found %d objects for one name", len(set.rows))
		}
		f := set.fields(0)
		found := f.text("name")
		if f.err != nil {
			return f.err
		}
		s, err := r.readSchema()
		if err != nil {
			return err
		}
		object, ok := s.lookup(found)
		if !ok {
			return invalidRead("resolve found %s, which sqlite_schema does not list", found)
		}
		key, resolution = objectOf(db.ID, s, object).Key, model.ResolvedFound
		return nil
	})
	if err != nil {
		return model.ObjectKey{}, model.ResolvedCannotTell, err
	}
	return key, resolution, nil
}

// SecondSource reads every table's and view's columns from SQLite's
// statement compiler (decode_source.go).
func (c *conn) SecondSource(ctx context.Context, db model.DatabaseRef) ([]model.NamedColumn, model.ReadEvidence, error) {
	var columns []model.NamedColumn
	evidence, err := c.read(ctx, db, "second-source", func(r *reader) (err error) {
		columns, err = r.secondSource()
		return err
	})
	if err != nil {
		return nil, evidence, err
	}
	return columns, evidence, nil
}
