package complete

import (
	"fmt"
	"strings"

	m "troth/internal/model"
	"troth/internal/sqltext"
)

// scope is what the query at the cursor can see.
type scope struct {
	here  []seen // its own tables
	outer []seen // those of the queries around it
	// hidden are tables of an outer query that are not offered, because this
	// query has no FROM yet: nobody knows which table will be meant.
	hidden []seen
}

func (s scope) all() []seen { return append(append([]seen{}, s.here...), s.outer...) }

// seen is a table or query in scope, with what is known of it.
type seen struct {
	source   *sqltext.Source
	called   string    // the name by which the query knows it
	database *Database // nil for a query
	object   *m.Object
	columns  []column
	problem  string // why not all of its columns are known, as a sentence
}

func (s seen) isKnown() bool { return s.problem == "" }

type column struct {
	name, dataType string
	nullable       bool
	identity       bool
	computed       bool
	hasDefault     bool
	inPrimaryKey   bool
}

// resolver looks up what the sources of one statement stand for.
type resolver struct {
	catalog Catalog
	own     *Database
	movedTo string // see answer
	reading *sqltext.Reading
	busy    map[*sqltext.Block]bool // being worked out: a query can read itself
}

func (a *answer) resolver() resolver {
	return resolver{catalog: a.catalog, own: a.own, movedTo: a.movedTo, reading: a.place.reading, busy: map[*sqltext.Block]bool{}}
}

func (a *answer) findScope() scope {
	block := a.place.state.Block
	if a.place.reading == nil || block == nil {
		return scope{}
	}
	r := a.resolver()
	found := scope{here: r.allOf(block)}
	for inner := block; seesAround(inner); inner = inner.Parent {
		found.outer = append(found.outer, r.allOf(inner.Parent)...)
	}
	if len(block.Sources) == 0 {
		found.hidden, found.outer = found.outer, nil
	}
	return found
}

// seesAround reports whether a query sees the tables of the one around it.
func seesAround(block *sqltext.Block) bool {
	return block.Parent != nil && (block.Role == sqltext.RoleSubquery || block.Lateral)
}

// allOf resolves the tables of a block. When UPDATE or DELETE names one by its
// alias, it is listed once, as that alias.
func (r resolver) allOf(block *sqltext.Block) []seen {
	var all []seen
	for _, source := range block.Sources {
		if !isOnlyAnAlias(source, block) {
			all = append(all, r.resolve(source))
		}
	}
	return all
}

func isOnlyAnAlias(target *sqltext.Source, block *sqltext.Block) bool {
	if !target.Target || len(target.Parts) != 1 {
		return false
	}
	for _, source := range block.Sources {
		if source != target && same(source.Called(), target.Parts[0]) {
			return true
		}
	}
	return false
}

func (r resolver) resolve(source *sqltext.Source) seen {
	found := seen{source: source, called: source.Called()}
	if query := r.queryOf(source); query != nil {
		found.columns, found.problem = r.output(query)
		return found
	}
	found.database, found.object, found.problem = r.object(source.Parts)
	if found.object == nil {
		return found
	}
	found.columns = columnsOf(found.database, *found.object)
	if len(found.columns) == 0 {
		found.problem = fmt.Sprintf("The columns of %s are not known.", found.called)
	}
	return found
}

// queryOf returns the query a source stands for: one in brackets, or one
// defined in WITH.
func (r resolver) queryOf(source *sqltext.Source) *sqltext.Block {
	if source.Query != nil || len(source.Parts) != 1 {
		return source.Query
	}
	for _, with := range r.reading.With {
		if same(with.Name, source.Parts[0]) {
			return with
		}
	}
	return nil
}

// object finds what a name in FROM stands for, or says why it is not known.
func (r resolver) object(parts []string) (*Database, *m.Object, string) {
	name, written := parts[len(parts)-1], strings.Join(parts, ".")
	switch {
	case name == "":
		return nil, nil, "This name is not complete."
	case strings.HasPrefix(name, "@"):
		return nil, nil, name + " is a table variable. Troth does not know its columns."
	case strings.HasPrefix(name, "#"):
		return nil, nil, name + " is a temporary table. Troth does not know its columns."
	case len(parts) > 3:
		return nil, nil, written + " is on another server, which Troth does not follow."
	}
	database, schema, why := r.placeOf(parts)
	if why != "" {
		return nil, nil, why
	}
	switch {
	case database == nil:
		return nil, nil, fmt.Sprintf("There is no database %s in the list.", parts[0])
	case database.Refused != "" && !database.Own:
		return nil, nil, database.Refused
	case database.Names == nil:
		return database, nil, fmt.Sprintf("The names in %s are not read yet.", database.Name)
	}
	tried := []string{schema}
	if schema == "" { // the server looks in the login's schema, then in dbo
		tried = []string{database.defaultSchema(), database.standardSchema()}
	}
	for _, schema := range tried {
		if object, ok := database.object(schema, name); ok {
			return database, &object, ""
		}
	}
	return database, nil, fmt.Sprintf("%s is not among the names that were read in %s.", written, database.Name)
}

// unclear says why a name without its database is not looked up below a USE.
func (r resolver) unclear(written string) string {
	return fmt.Sprintf("USE %s stands above, so %s can be in %s or, if only this part is run, in %s. With its database in front it is clear.",
		r.movedTo, written, r.movedTo, r.own.Name)
}

// columnsOf returns the columns of an object. A synonym has none of its own.
func columnsOf(database *Database, object m.Object) []column {
	outline := database.Names.Outlines[object.Key]
	inPrimaryKey := map[string]bool{}
	for _, key := range outline.Keys {
		for _, name := range key.Columns {
			inPrimaryKey[name] = inPrimaryKey[name] || key.Primary
		}
	}
	columns := make([]column, 0, len(outline.Columns))
	for _, known := range outline.Columns {
		columns = append(columns, column{name: known.Name, dataType: known.Type, nullable: known.Nullable, identity: known.Identity,
			computed: known.Computed, hasDefault: known.HasDefault, inPrimaryKey: inPrimaryKey[known.Name]})
	}
	return columns
}

// output returns the columns that a query puts out.
func (r resolver) output(block *sqltext.Block) (columns []column, problem string) {
	if r.busy[block] {
		return nil, "A query reads itself, so Troth cannot tell its columns."
	}
	r.busy[block] = true
	defer delete(r.busy, block)

	sources := r.allOf(block)
	for _, item := range block.Items {
		qualifier, star := item.Star()
		if !star {
			columns = append(columns, r.itemColumn(item, sources))
			continue
		}
		for _, source := range sources {
			if qualifier != "" && !same(source.called, qualifier) {
				continue
			}
			columns = append(columns, source.columns...)
			if !source.isKnown() {
				problem = source.problem
			}
		}
		if qualifier == "" && len(sources) > 1 && joinsByName(r.reading, block) {
			problem = "Its * is over tables joined with NATURAL or USING, which gives their shared columns once."
		}
	}
	if len(block.Columns) == 0 {
		return columns, problem
	}
	// Names in a list replace those of the query, in order.
	renamed := make([]column, len(block.Columns))
	for i, name := range block.Columns {
		if i < len(columns) && problem == "" {
			renamed[i] = columns[i]
		}
		renamed[i].name = name
	}
	return renamed, ""
}

// itemColumn is the column that one entry of a select list puts out. Its type
// is known when the entry is a column of exactly one table.
func (r resolver) itemColumn(item sqltext.Item, sources []seen) column {
	out := column{name: item.Name()}
	parts := item.Column()
	if len(parts) == 0 {
		return out
	}
	name, path := parts[len(parts)-1], parts[:len(parts)-1]
	var found []column
	for _, source := range sources {
		for _, known := range source.columns {
			if same(known.name, name) && source.isNamedBy(path) {
				found = append(found, known)
			}
		}
	}
	if len(found) == 1 {
		out.dataType, out.nullable = found[0].dataType, found[0].nullable
	}
	return out
}

// isNamedBy reports whether the names before a column can mean this table.
// Every name that is written counts: Audit.dbo.Customers is not
// Billing.dbo.Customers. A table with an alias is known by that alone.
func (s seen) isNamedBy(path []string) bool {
	if len(path) == 0 {
		return true
	}
	if s.source.Alias != "" || s.database == nil {
		return len(path) == 1 && same(s.called, path[0])
	}
	schema := s.database.defaultSchema()
	if s.object != nil {
		schema = s.object.Schema
	}
	full := []string{s.database.Name, schema, s.called}
	switch s.database.dialect {
	case sqltext.PostgreSQL:
		full = full[1:]
	case sqltext.MySQL:
		full = []string{s.database.Name, s.called}
	case sqltext.SQLite:
		full = []string{"main", s.called}
	}
	if len(path) > len(full) {
		return false
	}
	for i, name := range full[len(full)-len(path):] {
		isDefaultSchema := path[i] == "" && same(schema, s.database.defaultSchema())
		if !same(path[i], name) && !isDefaultSchema {
			return false
		}
	}
	return true
}

// Output is what a SELECT puts out, as far as it is known from the structure.
type Output struct {
	Columns []OutputColumn
	// Unknown is the first table, as written, that is not among the names.
	Unknown string
}

type OutputColumn struct {
	Name, Type string // Type is empty where it is not known
	Nullable   bool
}

// OutputOf returns what the first query of a statement puts out.
func OutputOf(statement sqltext.Statement, catalog Catalog) Output {
	var out Output
	catalog = catalog.prepared()
	r := resolver{catalog: catalog, own: catalog.own(), reading: sqltext.Read(statement), busy: map[*sqltext.Block]bool{}}
	first := r.reading.Blocks[0]
	for _, source := range r.allOf(first) {
		if isTable := source.source.Query == nil && r.queryOf(source.source) == nil; isTable && source.object == nil && out.Unknown == "" {
			out.Unknown = strings.Join(source.source.Parts, ".")
		}
	}
	columns, _ := r.output(first)
	for _, column := range columns {
		out.Columns = append(out.Columns, OutputColumn{Name: column.name, Type: column.dataType, Nullable: column.nullable})
	}
	return out
}
