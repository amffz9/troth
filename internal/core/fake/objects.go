package fake

import (
	"strconv"
	"strings"

	m "troth/internal/model"
)

// Col is a column definition in the fake catalog.
type Col struct {
	Name     string
	Type     string
	Nullable bool
	Default  m.Definition // zero means absent
}

type fakeObject struct {
	id       int
	created  string
	class    m.Class
	schemaID int
	name     string
	hidden   bool
	locked   bool // by another session: reading it times out
	cols     []Col
	zeroCols bool
	def      m.Definition
	modified string
	checks   []m.Check
	indexes  []tableIndex
	triggers []m.Trigger

	properties []m.Property // settings of an object without columns, such as a sequence
	notShown   []string     // features the detail cannot show, one sentence each
}

// index is an index of a table. ids are numbered per table, as on SQL Server.
type tableIndex struct {
	id         int
	name       string
	typ        string
	unique     bool
	primaryKey bool
	keys       []string
	included   []string
}

type foreignKey struct {
	id       int
	name     string
	from, to int
	fromCols []string
	toCols   []string
}

// AddTable adds a table and returns its object id.
func (d *DB) AddTable(schema, name string, cols ...Col) int {
	return d.AddObject(m.ClassTable, schema, name, cols...)
}

// AddObject adds an object of any class.
func (d *DB) AddObject(class m.Class, schema, name string, cols ...Col) int {
	d.s.lock()
	defer d.s.unlock()
	d.s.nextID++
	object := &fakeObject{id: d.s.nextID, created: d.s.clock.Now().Format("2006-01-02T15:04:05.000"), class: class, schemaID: d.schemaID(schema), name: name,
		cols: append([]Col(nil), cols...), def: m.Definition{State: m.DefAbsent}}
	if class == m.ClassView || class == m.ClassProcedure || class == m.ClassFunction || class == m.ClassTrigger {
		object.def = m.Definition{State: m.DefPresent, Text: "CREATE " + strings.ToUpper(string(class)) + " " + name + " AS ..."}
	}
	d.objs[object.id] = object
	d.s.record(object, d, true)
	return object.id
}

func (s *Server) findObj(id int) (*fakeObject, *DB) {
	for _, database := range s.dbs {
		if object, ok := database.objs[id]; ok {
			return object, database
		}
	}
	return nil, nil
}

// SetModified sets the modification date the catalog gives for an object. The
// other methods leave it alone, as some real changes do.
func (s *Server) SetModified(id int, date string) {
	s.lock()
	defer s.unlock()
	if object, _ := s.findObj(id); object != nil {
		object.modified = date
	}
}

// Move transfers an object to another schema (same id, as ALTER SCHEMA TRANSFER).
func (s *Server) Move(id int, schema string) {
	s.lock()
	defer s.unlock()
	object, database := s.findObj(id)
	if object == nil {
		return
	}
	object.schemaID = database.schemaID(schema)
	s.record(object, database, true)
}

// Rename renames an object (same id).
func (s *Server) Rename(id int, name string) {
	s.lock()
	defer s.unlock()
	object, database := s.findObj(id)
	if object == nil {
		return
	}
	object.name = name
	s.record(object, database, true)
}

// MoveToDB moves an object, keeping its id, to another database. SQL Server
// cannot do this; it exists to test that the core never misattributes.
func (s *Server) MoveToDB(id int, target *DB, schema string) {
	s.lock()
	defer s.unlock()
	object, database := s.findObj(id)
	if object == nil || database == target {
		return
	}
	delete(database.objs, id)
	for k, constraint := range database.fks {
		if constraint.from == id || constraint.to == id {
			delete(database.fks, k)
		}
	}
	object.schemaID = target.schemaID(schema)
	target.objs[id] = object
	s.record(object, target, true)
}

// Drop removes an object and its foreign keys.
func (s *Server) Drop(id int) {
	s.lock()
	defer s.unlock()
	object, database := s.findObj(id)
	if object == nil {
		return
	}
	delete(database.objs, id)
	for k, constraint := range database.fks {
		if constraint.from == id || constraint.to == id {
			delete(database.fks, k)
		}
	}
	s.record(object, database, false)
}

// Hide makes an object invisible to the login (or visible again).
func (s *Server) Hide(id int, hidden bool) {
	s.lock()
	defer s.unlock()
	if object, _ := s.findObj(id); object != nil {
		object.hidden = hidden
	}
}

// SetColumns replaces an object's columns.
func (s *Server) SetColumns(id int, cols ...Col) {
	s.lock()
	defer s.unlock()
	if object, _ := s.findObj(id); object != nil {
		object.cols = append([]Col(nil), cols...)
	}
}

// SetZeroColumns makes detail reads of the object return no columns.
func (s *Server) SetZeroColumns(id int, on bool) {
	s.lock()
	defer s.unlock()
	if object, _ := s.findObj(id); object != nil {
		object.zeroCols = on
	}
}

// SetDefinition sets a module's definition (hidden, present or absent).
func (s *Server) SetDefinition(id int, definition m.Definition) {
	s.lock()
	defer s.unlock()
	if object, _ := s.findObj(id); object != nil {
		object.def = definition
	}
}

// AddCheck adds a check constraint to a table.
func (s *Server) AddCheck(id int, name string, definition m.Definition) {
	s.lock()
	defer s.unlock()
	if object, _ := s.findObj(id); object != nil {
		s.nextID++
		object.checks = append(object.checks, m.Check{Key: m.ObjectKey{Class: m.ClassConstraint, ID: strconv.Itoa(s.nextID), Parent: strconv.Itoa(id)}, Name: name, Definition: definition})
	}
}

// SetDefault sets the default of one column of a table.
func (s *Server) SetDefault(table int, column string, definition m.Definition) {
	s.lock()
	defer s.unlock()
	if object, _ := s.findObj(table); object != nil {
		for i := range object.cols {
			if object.cols[i].Name == column {
				object.cols[i].Default = definition
			}
		}
	}
}

// AddIndex adds an index to a table and returns its index id, which is
// numbered per table (1, 2, ...) as SQL Server numbers them.
func (s *Server) AddIndex(table int, name, indexType string, unique, primaryKey bool, keys, included []string) int {
	s.lock()
	defer s.unlock()
	object, _ := s.findObj(table)
	if object == nil {
		return 0
	}
	id := len(object.indexes) + 1
	object.indexes = append(object.indexes, tableIndex{id: id, name: name, typ: indexType, unique: unique, primaryKey: primaryKey,
		keys: append([]string(nil), keys...), included: append([]string(nil), included...)})
	return id
}

// DropIndex removes a table's index by name.
func (s *Server) DropIndex(table int, name string) {
	s.lock()
	defer s.unlock()
	if object, _ := s.findObj(table); object != nil {
		for i, index := range object.indexes {
			if index.name == name {
				object.indexes = append(object.indexes[:i:i], object.indexes[i+1:]...)
				return
			}
		}
	}
}

// AddTrigger adds a trigger to a table.
func (s *Server) AddTrigger(table int, name string, events ...string) {
	s.lock()
	defer s.unlock()
	if object, _ := s.findObj(table); object != nil {
		s.nextID++
		object.triggers = append(object.triggers, m.Trigger{Key: m.ObjectKey{Class: m.ClassTrigger, ID: strconv.Itoa(s.nextID), Parent: strconv.Itoa(table)},
			Name: name, Timing: "AFTER", Events: append([]string{}, events...)})
	}
}

// SetProperties sets the properties a detail read returns for the object.
func (s *Server) SetProperties(id int, properties ...m.Property) {
	s.lock()
	defer s.unlock()
	if object, _ := s.findObj(id); object != nil {
		object.properties = append([]m.Property(nil), properties...)
	}
}

// SetNotShown sets the sentences a detail read returns for features it
// cannot show.
func (s *Server) SetNotShown(id int, sentences ...string) {
	s.lock()
	defer s.unlock()
	if object, _ := s.findObj(id); object != nil {
		object.notShown = append([]string(nil), sentences...)
	}
}

// AddFK adds a foreign key in d from one table to another; returns its id.
func (d *DB) AddFK(name string, from int, fromCols []string, to int, toCols []string) int {
	d.s.lock()
	defer d.s.unlock()
	d.s.nextID++
	d.fks[d.s.nextID] = &foreignKey{id: d.s.nextID, name: name, from: from, to: to,
		fromCols: append([]string(nil), fromCols...), toCols: append([]string(nil), toCols...)}
	return d.s.nextID
}

// DropFK removes a foreign key.
func (d *DB) DropFK(id int) {
	d.s.lock()
	defer d.s.unlock()
	delete(d.fks, id)
}
