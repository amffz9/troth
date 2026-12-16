package fake

import (
	m "troth/internal/model"
)

// DB is one database on a fake server.
type DB struct {
	s           *Server
	name        string
	guid        string // "" means none
	guidVisible bool
	created     string
	state       string
	coverage    m.Coverage
	listed      bool
	// caseSensitive models the database collation for name comparison in Resolve.
	caseSensitive bool
	schemas       map[int]string
	objs          map[int]*fakeObject
	fks           map[int]*foreignKey
	notRead       []m.UnreadKind
}

// Database-level changes.

func (d *DB) Name() string { d.s.lock(); defer d.s.unlock(); return d.name }

func (d *DB) GUID() string { d.s.lock(); defer d.s.unlock(); return d.guid }

func (d *DB) ident() string {
	if d.guid != "" {
		return d.guid
	}
	return "name:" + d.name
}

func (d *DB) SetState(st string) { d.s.lock(); d.state = st; d.s.unlock() }

func (d *DB) SetCoverage(coverage m.Coverage) { d.s.lock(); d.coverage = coverage; d.s.unlock() }

func (d *DB) SetListed(on bool) { d.s.lock(); d.listed = on; d.s.unlock() }

func (d *DB) SetGUIDVisible(on bool) { d.s.lock(); d.guidVisible = on; d.s.unlock() }

func (d *DB) SetNotRead(kinds []m.UnreadKind) {
	d.s.lock()
	d.notRead = append([]m.UnreadKind(nil), kinds...)
	d.s.unlock()
}

// SetCaseSensitive models a case-sensitive collation: Resolve then compares
// schema and object names exactly. The default is case-insensitive.
func (d *DB) SetCaseSensitive(on bool) { d.s.lock(); d.caseSensitive = on; d.s.unlock() }

// Rename renames the database (create_date changes, as on SQL Server).
func (d *DB) Rename(name, newCreated string) {
	d.s.lock()
	defer d.s.unlock()
	d.name = name
	if newCreated != "" {
		d.created = newCreated
	}
	d.s.recordDB(d)
}

// Recreate gives the database a new GUID and creation date and empties it.
func (d *DB) Recreate(guid, created string) {
	d.s.lock()
	defer d.s.unlock()
	for _, object := range d.objs {
		d.s.record(object, d, false)
	}
	d.guid, d.created = guid, created
	d.objs = map[int]*fakeObject{}
	d.fks = map[int]*foreignKey{}
	d.schemas = map[int]string{1: "dbo"}
}

// SwapNames exchanges the names of two databases on the server.
func (s *Server) SwapNames(first, second *DB) {
	s.lock()
	defer s.unlock()
	first.name, second.name = second.name, first.name
	s.recordDB(first)
	s.recordDB(second)
}

// AddSchema adds a schema and returns its id.
func (d *DB) AddSchema(name string) int {
	d.s.lock()
	defer d.s.unlock()
	for id, n := range d.schemas {
		if n == name {
			return id
		}
	}
	id := len(d.schemas) + 1
	for d.schemas[id] != "" {
		id++
	}
	d.schemas[id] = name
	return id
}

func (d *DB) schemaID(name string) int {
	for id, n := range d.schemas {
		if n == name {
			return id
		}
	}
	id := len(d.schemas) + 1
	for d.schemas[id] != "" {
		id++
	}
	d.schemas[id] = name
	return id
}
