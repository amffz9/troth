package complete

import (
	"fmt"
	"strings"

	"troth/internal/api"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// tables offers what can stand after FROM and JOIN. The names already written
// before the cursor say on which level that is: Database.schema.table.
func (a *answer) tables() {
	path := a.place.path
	if !a.d.IsTSQL() {
		a.otherTables()
		return
	}
	switch len(path) {
	case 0:
		a.tablesOf(a.own, "")
		if a.movedTo == "" {
			a.schemasOf(a.own)
		}
		a.databases(rankAside, ".")
		for _, with := range a.place.reading.With {
			a.offer(rankExact, with.Name, api.Suggestion{Kind: api.SuggestWith, Label: with.Name, Insert: a.quote(with.Name), Source: "defined in WITH"})
		}
	case 1: // the name can be a schema, a database, or both
		isSchema := a.own.hasSchema(path[0])
		switch {
		case isSchema && a.movedTo != "":
			a.note(a.resolver().unclear(path[0]))
		case isSchema:
			a.tablesOf(a.own, path[0])
		}
		database := a.catalog.database(path[0])
		switch {
		case database != nil:
			if !a.isRefused(database) && a.isRead(database) {
				a.schemasOf(database)
			}
		case !isSchema:
			a.note(fmt.Sprintf("No schema and no database is called %s, among what was read.", path[0]))
		}
	case 2:
		a.tablesOfNamed(path[0], path[1])
	default:
		a.note("Troth does not follow names on another server.")
	}
}

func (a *answer) tablesOfNamed(name, schema string) {
	database := a.catalog.database(name)
	if database == nil {
		a.note(fmt.Sprintf("There is no database %s in the list.", name))
		return
	}
	if a.isRefused(database) {
		return
	}
	if schema == "" {
		schema = database.defaultSchema()
	}
	a.tablesOf(database, schema)
}

// isRefused reports, with a note, a database that this query may not name.
func (a *answer) isRefused(database *Database) bool {
	if database.Refused == "" || database.Own {
		return false
	}
	a.note(fmt.Sprintf("Nothing from %s. %s", database.Name, database.Refused))
	return true
}

// isRead reports whether a database's names are there, and notes what is
// missing of them.
func (a *answer) isRead(database *Database) bool {
	if database.Names == nil {
		a.note(fmt.Sprintf("The names in %s are not read yet.", database.Name))
		return false
	}
	if database.Old != "" {
		a.note(database.Old)
	}
	if database.OnlyVisible {
		a.note(fmt.Sprintf("Only what %s can see. There may be more.", a.catalog.User))
	}
	return true
}

var kindOfClass = map[m.Class]api.SuggestionKind{
	m.ClassTable:    api.SuggestTable,
	m.ClassView:     api.SuggestView,
	m.ClassSynonym:  api.SuggestSynonym,
	m.ClassFunction: api.SuggestFunction,
}

// tablesOf offers the tables of a database, or of one of its schemas.
func (a *answer) tablesOf(database *Database, schema string) {
	if !a.isRead(database) {
		return
	}
	for _, object := range database.Names.Objects {
		outline := database.Names.Outlines[object.Key]
		// A function without columns returns one value, not a table.
		isTable := isReadable(object.Key.Class) && (object.Key.Class != m.ClassFunction || len(outline.Columns) > 0)
		if !isTable || (schema != "" && !same(object.Schema, schema)) || a.isOverload(database, object) {
			continue
		}
		rank := float64(rankOther)
		if same(object.Schema, database.defaultSchema()) {
			rank = rankUsual
		}
		insert := a.written(database, object)
		if object.Key.Class == m.ClassFunction {
			insert += "("
		}
		a.offerRoutine(rank, database, object, api.Suggestion{Kind: kindOfClass[object.Key.Class], Label: a.nameOf(database, object), Insert: insert,
			Type: string(object.Key.Class), Facts: listColumns(outline)})
		if len(a.place.path) == 0 && a.place.last.Is("JOIN") {
			a.wholeJoins(database, object, insert)
		}
	}
}

// offerObject offers an object by its own name or by the name with its schema,
// whichever fits better.
func (a *answer) offerObject(rank float64, object m.Object, item api.Suggestion) {
	name, withSchema := object.Name, object.Schema+"."+object.Name
	byName, nameFits := fit(name, a.place.typed)
	bySchema, schemaFits := fit(withSchema, a.place.typed)
	if len(a.place.path) == 0 && object.Schema != "" && schemaFits && (!nameFits || bySchema < byName) {
		name = withSchema
	}
	a.offer(rank, name, item)
}

func listColumns(outline m.Outline) []string {
	var names []string
	for _, column := range outline.Columns {
		names = append(names, column.Name)
	}
	if len(names) == 0 {
		return nil
	}
	return []string{"Columns: " + strings.Join(names, ", ") + "."}
}

// written is an object's name as it goes into the text. After a dot that is
// only its last part. The database is written when it is another one, and when
// the query writes full names.
func (a *answer) written(database *Database, object m.Object) string {
	if len(a.place.path) > 0 {
		return a.quote(object.Name)
	}
	switch {
	case a.d == sqltext.PostgreSQL:
		return a.quote(object.Schema) + "." + a.quote(object.Name)
	case a.d == sqltext.SQLite:
		return a.quote(object.Name)
	case a.d == sqltext.MySQL:
		name := a.quote(object.Name)
		if database != a.own || a.fullNames || a.movedTo != "" || a.usesFullNames() {
			name = a.quote(database.Name) + "." + name
		}
		return name
	}
	name := a.quote(object.Schema) + "." + a.quote(object.Name)
	if database != a.own || a.fullNames || a.movedTo != "" || a.usesFullNames() {
		name = a.quote(database.Name) + "." + name
	}
	return name
}

// usesFullNames reports that the statement already names a table with its
// database.
func (a *answer) usesFullNames() bool {
	for _, block := range a.place.reading.Blocks {
		for _, source := range block.Sources {
			if len(source.Parts) == a.fullParts() && source.Parts[0] != "" {
				return true
			}
		}
	}
	return false
}

func (a *answer) schemasOf(database *Database) {
	source := ""
	if len(a.place.path) > 0 {
		source = database.Name
	}
	for _, schema := range database.schemas() {
		a.offer(rankAside, schema, api.Suggestion{Kind: api.SuggestSchema, Label: schema, Insert: a.quote(schema) + ".", Type: "schema", Source: source, Again: true})
	}
}

// databases offers the databases that a query here may name. end follows the
// name: a dot before a schema, or the semicolon of a USE.
func (a *answer) databases(rank float64, end string) {
	for i := range a.catalog.Databases {
		database := &a.catalog.Databases[i]
		if database.Name == "" {
			continue // a text read with no database at hand
		}
		if database.Refused != "" && !database.Own {
			a.leaveOut(database.Name, database.Refused)
			continue
		}
		a.offer(rank, database.Name, api.Suggestion{Kind: api.SuggestDatabase, Label: database.Name, Insert: a.quote(database.Name) + end, Type: "database", Again: end == "."})
	}
}

// procedures offers what can stand after EXEC, with its parameters.
func (a *answer) procedures() {
	database, schema, path := a.own, "", a.place.path
	if len(path) > 0 {
		schema = path[len(path)-1]
	}
	if len(path) == 2 {
		database = a.catalog.database(path[0])
	}
	if database == nil || a.isRefused(database) || !a.isRead(database) {
		return
	}
	for _, object := range database.Names.Objects {
		if object.Key.Class != m.ClassProcedure || (schema != "" && !same(object.Schema, schema)) || a.isOverload(database, object) {
			continue
		}
		var parameters []string
		for _, parameter := range database.Names.Outlines[object.Key].Parameters {
			if isReturnValue := parameter.Ordinal == 0; !isReturnValue {
				parameters = append(parameters, parameter.Name+" = ")
			}
		}
		insert := strings.TrimSuffix(a.written(database, object)+" "+strings.Join(parameters, ", "), " ")
		a.offerRoutine(rankFirst, database, object, api.Suggestion{Kind: api.SuggestProcedure, Label: a.nameOf(database, object), Insert: insert, Type: "procedure"})
	}
}
