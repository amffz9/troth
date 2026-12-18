package complete

import (
	"slices"
	"strings"

	m "troth/internal/model"
	"troth/internal/sqltext"
)

// Catalog is what is held of one connection, as seen from a query tab.
type Catalog struct {
	User      string
	Databases []Database
	// Dialect is the engine's (sqltext.DialectOf); nil is T-SQL's.
	Dialect *sqltext.Dialect
}

// prepared returns the catalog with its dialect given to each database. The
// caller's databases are not changed.
func (c Catalog) prepared() Catalog {
	if c.Dialect == nil {
		c.Dialect = sqltext.TSQL
	}
	c.Databases = slices.Clone(c.Databases)
	for i := range c.Databases {
		c.Databases[i].dialect = c.Dialect
	}
	return c
}

// Database is one database of the connection.
type Database struct {
	Name string
	Own  bool // the tab's own
	// Refused says why a query of this tab may not name it, as a sentence.
	Refused string
	// Names is nil while they have not been read. It is never changed.
	Names *m.NamesAndEdges
	// Old says why Names may no longer be true, as a sentence.
	Old string
	// OnlyVisible is set when the login may not see everything.
	OnlyVisible bool

	dialect *sqltext.Dialect // the catalog's (prepared)
}

func (c Catalog) own() *Database {
	for i := range c.Databases {
		if c.Databases[i].Own {
			return &c.Databases[i]
		}
	}
	return nil
}

func (c Catalog) database(name string) *Database {
	for i := range c.Databases {
		if same(c.Databases[i].Name, name) {
			return &c.Databases[i]
		}
	}
	return nil
}

// defaultSchema is where a name without a schema is looked for first: the
// login's, or else the engine's (dbo, public). MySQL and SQLite have none.
func (d *Database) defaultSchema() string {
	switch {
	case !d.dialect.Schemas:
		return ""
	case d.Names != nil && d.Names.DefaultSchema != "":
		return d.Names.DefaultSchema
	}
	return d.dialect.DefaultSchema
}

// standardSchema is where a name without a schema is looked for next.
func (d *Database) standardSchema() string {
	if !d.dialect.Schemas {
		return ""
	}
	return d.dialect.DefaultSchema
}

func (d *Database) schemas() []string {
	if d.Names == nil {
		return nil
	}
	var names []string
	for _, schema := range d.Names.Schemas {
		names = append(names, schema.Name)
	}
	return names
}

func (d *Database) hasSchema(name string) bool {
	for _, schema := range d.schemas() {
		if same(schema, name) {
			return true
		}
	}
	return false
}

// object finds something that can stand in FROM. Whether capitals matter
// depends on the database's collation, which is not looked at here: a name
// that differs only in capitals counts if there is exactly one.
func (d *Database) object(schema, name string) (m.Object, bool) {
	var found []m.Object
	for _, object := range d.Names.Objects {
		if !isReadable(object.Key.Class) || !same(object.Name, name) || !same(object.Schema, schema) {
			continue
		}
		if object.Name == name && object.Schema == schema {
			return object, true
		}
		found = append(found, object)
	}
	if len(found) != 1 {
		return m.Object{}, false
	}
	return found[0], true
}

func isReadable(class m.Class) bool {
	switch class {
	case m.ClassTable, m.ClassView, m.ClassSynonym, m.ClassFunction:
		return true
	}
	return false
}

func same(a, b string) bool { return strings.EqualFold(a, b) }
