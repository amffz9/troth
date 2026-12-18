package sqlite

import (
	"fmt"
	"strings"
)

// The facts one read gathers, before they are turned into the model's units
// (decode_*.go). Everything here comes from statements.go inside one read
// transaction (read.go).

// schemaObject is one row of sqlite_schema.
type schemaObject struct {
	kind  string // table, view, index or trigger
	name  string
	table string  // tbl_name: the table an index or trigger belongs to
	sql   *string // nil for an index made for a constraint
}

func (o schemaObject) text() string {
	if o.sql == nil {
		return ""
	}
	return *o.sql
}

// tableKind is a table's row in pragma_table_list.
type tableKind struct {
	kind         string // table, virtual, shadow or view
	withoutRowid bool
	strict       bool
}

// schema is sqlite_schema with what pragma_table_list and pragma_module_list
// add to it.
type schema struct {
	objects []schemaObject
	byName  map[string]int // by folded name: SQLite names are unique without regard to case
	kinds   map[string]tableKind
	modules map[string]bool // by lower-case name
}

func (s *schema) lookup(name string) (schemaObject, bool) {
	i, ok := s.byName[foldName(name)]
	if !ok {
		return schemaObject{}, false
	}
	return s.objects[i], true
}

// belongingTo returns the indexes or triggers of a table, in the order of
// sqlite_schema.
func (s *schema) belongingTo(kind, table string) []schemaObject {
	var out []schemaObject
	for _, object := range s.objects {
		if object.kind == kind && sameName(object.table, table) {
			out = append(out, object)
		}
	}
	return out
}

func (r *reader) readSchema() (*schema, error) {
	s := &schema{byName: map[string]int{}, kinds: map[string]tableKind{}, modules: map[string]bool{}}
	set, err := r.query(objectsSQL)
	if err != nil {
		return nil, err
	}
	err = set.each(func(f *fields) error {
		object := schemaObject{kind: f.text("type"), name: f.text("name"), table: f.text("tbl_name")}
		if !f.isNull("sql") {
			text := f.text("sql")
			object.sql = &text
		}
		folded := foldName(object.name)
		if _, repeated := s.byName[folded]; repeated {
			return invalidRead("sqlite_schema: the name %s repeats", object.name)
		}
		s.byName[folded] = len(s.objects)
		s.objects = append(s.objects, object)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if set, err = r.query(tableListSQL); err != nil {
		return nil, err
	}
	err = set.each(func(f *fields) error {
		s.kinds[foldName(f.text("name"))] = tableKind{kind: f.text("type"), withoutRowid: f.flag("wr"), strict: f.flag("strict")}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if set, err = r.query(modulesSQL); err != nil {
		return nil, err
	}
	err = set.each(func(f *fields) error {
		s.modules[strings.ToLower(f.text("name"))] = true
		return nil
	})
	return s, err
}

// columnRow is one row of pragma_table_xinfo.
type columnRow struct {
	cid      int
	name     string
	declared string  // the declared type as written; "" when none
	notNull  bool    // declared NOT NULL
	dflt     *string // the DEFAULT as written; nil when none
	pk       int     // position in the primary key from 1; 0 when not in it
	hidden   int     // 1 hidden, 2 generated VIRTUAL, 3 generated STORED
}

// unreadable says why an object's columns cannot be read. Such an object is
// still listed; its outline is missing and its detail fails with the reason.
type unreadable struct{ reason string }

// readColumns reads a table's or view's columns. A failure of this object
// alone comes back as unreadable, with SQLite's words; any other is the
// read's.
func (r *reader) readColumns(s *schema, object schemaObject) ([]columnRow, *unreadable, error) {
	if kind := s.kinds[foldName(object.name)]; kind.kind == "virtual" {
		virtual, err := parseCreateVirtual(object.text())
		if err != nil {
			return nil, &unreadable{reason: "its CREATE VIRTUAL TABLE text names no module that can be read"}, nil
		}
		if !s.modules[strings.ToLower(virtual.module)] {
			return nil, &unreadable{reason: fmt.Sprintf("its module %s is not in this build of SQLite", virtual.module)}, nil
		}
	}
	set, err := r.query(columnsSQL, object.name)
	if isStatementError(err) {
		return nil, &unreadable{reason: "SQLite cannot read its columns: " + err.Error()}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var columns []columnRow
	err = set.each(func(f *fields) error {
		column := columnRow{cid: int(f.integer("cid")), name: f.text("name"), declared: f.text("type"),
			notNull: f.flag("not_null"), pk: int(f.integer("pk")), hidden: int(f.integer("hidden"))}
		if !f.isNull("dflt_value") {
			text := f.text("dflt_value")
			column.dflt = &text
		}
		columns = append(columns, column)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if len(columns) == 0 {
		// SQLite has no table or view without columns; an empty answer means
		// the object is gone or cannot be read, never an empty table.
		return nil, &unreadable{reason: "SQLite returned no columns for it"}, nil
	}
	return columns, nil, nil
}

// indexFacts is one row of pragma_index_list with its parts.
type indexFacts struct {
	name    string
	unique  bool
	origin  string // c, u or pk
	partial bool
	parts   []indexPartRow
}

// indexPartRow is one row of pragma_index_xinfo.
type indexPartRow struct {
	cid        int     // -2 for an expression, -1 for the rowid
	name       *string // nil for an expression or the rowid
	descending bool
	collation  string
	key        bool // false for the columns SQLite appends to find the row
}

func (r *reader) readIndexes(table string) ([]indexFacts, error) {
	set, err := r.query(indexListSQL, table)
	if err != nil {
		return nil, err
	}
	var indexes []indexFacts
	err = set.each(func(f *fields) error {
		indexes = append(indexes, indexFacts{name: f.text("name"), unique: f.flag("is_unique"), origin: f.text("origin"), partial: f.flag("partial")})
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i := range indexes {
		parts, err := r.query(indexPartsSQL, indexes[i].name)
		if err != nil {
			return nil, err
		}
		err = parts.each(func(f *fields) error {
			part := indexPartRow{cid: int(f.integer("cid")), descending: f.flag("descending"), collation: f.text("coll"), key: f.flag("is_key")}
			if !f.isNull("name") {
				name := f.text("name")
				part.name = &name
			}
			indexes[i].parts = append(indexes[i].parts, part)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return indexes, nil
}

// foreignKeyRow is one row of pragma_foreign_key_list: one column pair.
type foreignKeyRow struct {
	id       int
	table    string  // as written in REFERENCES
	from     string  // the referencing column
	to       *string // nil when the foreign key names no columns
	onUpdate string
	onDelete string
	match    string
}

func (r *reader) readForeignKeys(table string) ([]foreignKeyRow, error) {
	set, err := r.query(foreignKeysSQL, table)
	if err != nil {
		return nil, err
	}
	var keys []foreignKeyRow
	err = set.each(func(f *fields) error {
		key := foreignKeyRow{id: int(f.integer("id")), table: f.text("to_table"), from: f.text("from_column"),
			onUpdate: f.text("on_update"), onDelete: f.text("on_delete"), match: f.text("match_clause")}
		if !f.isNull("to_column") {
			to := f.text("to_column")
			key.to = &to
		}
		keys = append(keys, key)
		return nil
	})
	return keys, err
}

// hasColumns reports whether an object of sqlite_schema has columns.
func hasColumns(object schemaObject) bool { return object.kind == "table" || object.kind == "view" }

// hasIndexes reports whether a table can have indexes and foreign keys: an
// ordinary or shadow table, not a view or a virtual table.
func (s *schema) hasIndexes(object schemaObject) bool {
	return object.kind == "table" && s.kinds[foldName(object.name)].kind != "virtual"
}
