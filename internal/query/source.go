package query

import (
	"fmt"
	"strings"

	"troth/internal/api"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// Which table a result shows the rows of. Only what is proven counts: one
// SELECT of one table, without joins, grouping or worked-out columns, whose
// columns match the table's columns as the names that were read describe them.
// Then a row of the result is a row of the table, and with a key it can be
// found again: to follow a foreign key from it, or to change it. Where any of
// that is not certain, the result has no source, and a sentence says why.

// origin is what the engine knows of a result's table, beyond the view.
type origin struct {
	view     api.ResultSource
	database string
	// columns are the table's columns, one for each column of the result;
	// nil where a result column is not one of them.
	columns []*m.OutlineColumn
	links   []m.Edge // the foreign keys of view.Links, in the same order
	dialect Dialect
	// bare is the table's name as the SELECT wrote it when it wrote no
	// schema, on an engine whose session can be asked what such a name
	// means (m.NameAsker); "" otherwise. A change asks first (edit_apply.go).
	bare string
}

// results counts what a batch gives, to tell which statement each result
// comes from.
type yield int

const (
	yieldsNone yield = iota
	yieldsOne
	yieldsUnknown
)

// yieldOf says how many results a statement gives. Anything that can run code
// or run only sometimes is unknown.
func yieldOf(statement sqltext.Statement) yield {
	if !statement.Dialect().IsTSQL() {
		return otherYield(statement)
	}
	switch statement.First {
	case "SELECT":
		if statement.Has("INTO") || assigns(statement) {
			return yieldsNone
		}
		return yieldsOne
	case "WITH":
		if statement.Has("INSERT", "UPDATE", "DELETE", "MERGE") {
			return yieldsUnknown
		}
		return yieldsOne
	case "INSERT", "UPDATE", "DELETE", "MERGE":
		if statement.Has("OUTPUT") {
			return yieldsUnknown
		}
		return yieldsNone
	case "DECLARE", "SET", "PRINT", "USE", "COMMIT", "ROLLBACK", "SAVE", "CREATE", "ALTER", "DROP", "TRUNCATE", "GRANT", "DENY", "REVOKE", "RAISERROR", "THROW":
		return yieldsNone
	case "BEGIN":
		if beginsTransaction(statement) {
			return yieldsNone
		}
	}
	return yieldsUnknown
}

// assigns reports SELECT @x = ..., which gives no result.
func assigns(statement sqltext.Statement) bool {
	tokens := sqltext.Code(statement.Tokens)
	return len(tokens) > 2 && tokens[1].Kind == sqltext.Variable && tokens[2].IsOp("=")
}

// statementOf finds the statement that gave a batch's result number index.
func statementOf(batch sqltext.Batch, index int) (sqltext.Statement, string) {
	for _, statement := range batch.Statements {
		switch yieldOf(statement) {
		case yieldsUnknown:
			return sqltext.Statement{}, "Troth cannot tell which statement of the batch gave this result."
		case yieldsOne:
			if index == 0 {
				return statement, ""
			}
			index--
		}
	}
	return sqltext.Statement{}, "Troth cannot tell which statement of the batch gave this result."
}

// where is what a result is traced in: the databases of the connection, and
// what was read of them.
type where struct {
	target   Target
	held     map[m.DatabaseID]Held
	database string // the one the session was in
	// For a PostgreSQL name written without its schema (source_postgres.go).
	searchPath     []string // of the session when the batch began; nil if not known
	isFirstInBatch bool     // nothing of the batch ran before the statement
	// tableID is the id of the one table that the server says it read the
	// result's columns from; "" if it did not say, or named several.
	tableID string
}

// sourceOf traces a result to its table, or says why it cannot.
func sourceOf(statement sqltext.Statement, columns []m.QueryColumn, in where) (*origin, string) {
	reading := sqltext.Read(statement)
	source, why := onlySource(statement, reading)
	if why != "" {
		return nil, why
	}
	in.tableID = tableReadFrom(columns)
	neighbour, object, outline, why := in.find(source.Parts)
	if why != "" {
		return nil, why
	}
	shown := objectShown(object.Schema, object.Name)
	if twin := capitalsTwin(outline); twin != "" {
		return nil, fmt.Sprintf("%s has columns whose names differ only in capitals (%s), so Troth cannot tell which of them the result holds.", shown, twin)
	}
	found := &origin{database: neighbour.Name, view: api.ResultSource{Database: neighbour.ID, DatabaseName: neighbour.Name, Object: object}, dialect: in.target.dialect()}
	if len(source.Parts) == 1 && in.target.dialect().Text().IsTSQL() {
		found.bare = source.Parts[0]
	}
	var mapped []*m.OutlineColumn
	for _, item := range reading.Blocks[0].Items {
		more, why := itemColumns(item, source, outline, shown)
		if why != "" {
			return nil, why
		}
		mapped = append(mapped, more...)
	}
	if len(mapped) != len(columns) {
		return nil, fmt.Sprintf("The result has other columns than the names that were read give %s. They may be old.", shown)
	}
	for i, column := range mapped {
		name := ""
		if column != nil {
			if !strings.EqualFold(column.Name, columns[i].Name) {
				return nil, fmt.Sprintf("The result has other columns than the names that were read give %s. They may be old.", shown)
			}
			name = column.Name
		}
		found.columns = append(found.columns, column)
		found.view.Columns = append(found.view.Columns, name)
	}
	found.view.Key = keyIn(outline, found.view.Columns)
	found.links, found.view.Links = linksOf(in.held[neighbour.ID].Names, object, found.view.Columns)
	found.view.Fixed = fixedWhy(object, found.view.Key, neighbour, in.target)
	if found.view.Fixed == "" {
		found.view.Fixed = in.unprovenWhy(source, object)
	}
	return found, ""
}

// capitalsTwin returns two column names of a table that differ only in
// capitals, as "Code and code", or "".
func capitalsTwin(outline m.Outline) string {
	seen := map[string]string{}
	for _, column := range outline.Columns {
		folded := strings.ToLower(column.Name)
		if other, ok := seen[folded]; ok && other != column.Name {
			return other + " and " + column.Name
		}
		seen[folded] = column.Name
	}
	return ""
}

// onlySource returns the one table of a plain SELECT.
func onlySource(statement sqltext.Statement, reading *sqltext.Reading) (*sqltext.Source, string) {
	switch {
	case statement.First != "SELECT":
		return nil, "This result does not come from a plain SELECT."
	case len(reading.Blocks) != 1 || len(reading.With) > 0 || reading.Unbalanced:
		return nil, "The SELECT has subqueries or a UNION, so its rows are not those of one table."
	case statement.Has("DISTINCT", "GROUP", "HAVING", "PIVOT", "UNPIVOT"):
		return nil, "The SELECT groups rows or leaves out repeated ones, so a row of the result can stand for several."
	case statement.Has("FOR"):
		return nil, "The SELECT has FOR, so its rows are not the rows of a table as it is now."
	}
	sources := reading.Blocks[0].Sources
	switch {
	case len(sources) == 0:
		return nil, "The SELECT reads no table."
	case len(sources) > 1:
		return nil, "The SELECT reads more than one table."
	}
	source := sources[0]
	name := source.Parts[len(source.Parts)-1]
	switch {
	case source.Function || source.Query != nil:
		return nil, "The SELECT reads a function or a query, not a table."
	case strings.HasPrefix(name, "#"), strings.HasPrefix(name, "@"):
		return nil, name + " is a temporary table or a table variable. Troth does not know its columns."
	case len(source.Parts) > 3:
		return nil, "The table is on another server, which Troth does not follow."
	case len(source.Parts) > 2 && (statement.Dialect() == sqltext.MySQL || statement.Dialect() == sqltext.SQLite):
		return nil, "The table's name has more parts than a table's name has here."
	}
	return source, ""
}

// find looks a table up the way the server does: in the database named, or the
// session's, and without a schema in the login's default schema, then dbo.
func (in where) find(parts []string) (Neighbour, m.Object, m.Outline, string) {
	name, written := parts[len(parts)-1], strings.Join(parts, ".")
	database, schemas, why := in.place(parts)
	if why != "" {
		return Neighbour{}, m.Object{}, m.Outline{}, why
	}
	meant := databasesNamed(in.target.Neighbours, database)
	if len(meant) != 1 {
		return Neighbour{}, m.Object{}, m.Outline{}, fmt.Sprintf("%s lists no database %s.", in.target.Connection, database)
	}
	neighbour := meant[0]
	held := in.held[neighbour.ID]
	switch {
	case held.Names == nil:
		return neighbour, m.Object{}, m.Outline{}, fmt.Sprintf("The names in %s are not read yet.", neighbour.Name)
	case held.Old != "":
		return neighbour, m.Object{}, m.Outline{}, held.Old
	}
	if schemas == nil {
		schemas = []string{held.Names.DefaultSchema, in.target.dialect().Text().DefaultSchema}
		if followed := in.schemasOfSearchPath(); followed != nil {
			schemas = followed // where this session looks, and in its order
		}
	}
	if in.tableID != "" {
		// The server itself said which table it read: no path has to be followed.
		object, why := tableWithID(held.Names, in.tableID, name, written, neighbour.Name)
		if why != "" {
			return neighbour, m.Object{}, m.Outline{}, why
		}
		return neighbour, object, held.Names.Outlines[object.Key], ""
	}
	for _, schema := range schemas {
		if object, ok := objectNamed(held.Names, schema, name); ok {
			if twins := objectsNamedAlike(held.Names, object); twins > 1 {
				return neighbour, m.Object{}, m.Outline{}, fmt.Sprintf("%s has %d objects whose names differ from %s only in capitals, so Troth cannot tell which of them the SELECT reads.", neighbour.Name, twins, written)
			}
			if object.Key.Class != m.ClassTable && object.Key.Class != m.ClassView {
				return neighbour, m.Object{}, m.Outline{}, fmt.Sprintf("%s is a %s, not a table or a view.", written, object.Key.Class)
			}
			return neighbour, object, held.Names.Outlines[object.Key], ""
		}
	}
	return neighbour, m.Object{}, m.Outline{}, fmt.Sprintf("%s is not among the names that were read in %s.", written, neighbour.Name)
}

// objectNamed finds an object by its name as written, or else the only one
// whose name differs in capitals alone.
func objectNamed(names *m.NamesAndEdges, schema, name string) (m.Object, bool) {
	var close []m.Object
	for _, object := range names.Objects {
		if !strings.EqualFold(object.Name, name) || !strings.EqualFold(object.Schema, schema) {
			continue
		}
		if object.Name == name && object.Schema == schema {
			return object, true
		}
		close = append(close, object)
	}
	if len(close) != 1 {
		return m.Object{}, false
	}
	return close[0], true
}

// objectsNamedAlike counts the objects of a schema whose names are that
// object's but for capitals, itself included.
func objectsNamedAlike(names *m.NamesAndEdges, object m.Object) int {
	alike := 0
	for _, other := range names.Objects {
		if strings.EqualFold(other.Name, object.Name) && strings.EqualFold(other.Schema, object.Schema) {
			alike++
		}
	}
	return alike
}

// itemColumns returns the table's columns that one entry of the select list
// puts out, with nil for one given another name.
func itemColumns(item sqltext.Item, source *sqltext.Source, outline m.Outline, shown string) ([]*m.OutlineColumn, string) {
	if qualifier, ok := item.Star(); ok {
		if qualifier != "" && !names(source, qualifier) {
			return nil, "The select list names a table that the SELECT does not read."
		}
		var all []*m.OutlineColumn
		for i := range outline.Columns {
			all = append(all, &outline.Columns[i])
		}
		return all, ""
	}
	parts := item.Column()
	if len(parts) == 0 {
		return nil, fmt.Sprintf("The result has a column that is worked out, so its rows are not exactly those of %s.", shown)
	}
	if len(parts) > 1 && !names(source, parts[len(parts)-2]) {
		return nil, "The select list names a table that the SELECT does not read."
	}
	column := columnNamed(outline, parts[len(parts)-1])
	if column == nil {
		return nil, fmt.Sprintf("%s is not a column of %s in the names that were read. They may be old.", parts[len(parts)-1], shown)
	}
	if !strings.EqualFold(item.Name(), column.Name) {
		return []*m.OutlineColumn{nil}, "" // given another name, it is not proven to be the column
	}
	return []*m.OutlineColumn{column}, ""
}

// names reports whether a qualifier stands for the source.
func names(source *sqltext.Source, qualifier string) bool {
	return strings.EqualFold(source.Called(), qualifier) || (source.Alias == "" && strings.EqualFold(source.Parts[len(source.Parts)-1], qualifier))
}

func columnNamed(outline m.Outline, name string) *m.OutlineColumn {
	var close *m.OutlineColumn
	for i, column := range outline.Columns {
		if column.Name == name {
			return &outline.Columns[i]
		}
		if strings.EqualFold(column.Name, name) {
			close = &outline.Columns[i]
		}
	}
	return close
}

// keyIn returns the primary key, or else a unique one, whose columns are all
// in the result.
func keyIn(outline m.Outline, columns []string) *api.ResultKey {
	for _, primary := range []bool{true, false} {
		for _, key := range outline.Keys {
			if key.Primary != primary || !(key.Primary || key.Unique) {
				continue
			}
			if at, ok := positions(columns, key.Columns); ok {
				return &api.ResultKey{Name: key.Name, Primary: key.Primary, Columns: at}
			}
		}
	}
	return nil
}

// positions finds where each of some columns stands in the result.
func positions(columns []string, wanted []string) ([]int, bool) {
	var at []int
	for _, name := range wanted {
		found := -1
		for i, column := range columns {
			if column != "" && strings.EqualFold(column, name) {
				found = i
				break
			}
		}
		if found < 0 || name == "" {
			return nil, false
		}
		at = append(at, found)
	}
	return at, len(at) > 0
}

// linksOf returns the foreign keys that can be followed from a row: those of
// the table whose columns are all in the result, and those of other tables
// that name columns of the result.
func linksOf(names *m.NamesAndEdges, object m.Object, columns []string) ([]m.Edge, []api.ResultLink) {
	var edges []m.Edge
	var links []api.ResultLink
	referencing := map[string]int{}
	for _, edge := range names.Edges {
		if edge.To.Key == object.Key && edge.To.State == m.EndResolved {
			referencing[edge.From.Schema+"."+edge.From.Name]++
		}
	}
	for _, edge := range names.Edges {
		if edge.From.Key == object.Key {
			if _, ok := positions(columns, edge.From.Columns); ok {
				link := api.ResultLink{Name: edge.Name, Out: true, Label: fmt.Sprintf("Go to %s (%s)", endName(edge.To), edge.Name)}
				if edge.To.State != m.EndResolved {
					link.Off = endWhy(edge.To)
				}
				edges, links = append(edges, edge), append(links, link)
			}
		}
	}
	for _, edge := range names.Edges {
		if edge.To.Key == object.Key && edge.To.State == m.EndResolved && edge.From.State == m.EndResolved {
			if _, ok := positions(columns, edge.To.Columns); ok {
				from := endName(edge.From)
				label := fmt.Sprintf("Rows of %s that reference this", from)
				if referencing[from] > 1 {
					label += " (" + edge.Name + ")"
				}
				edges, links = append(edges, edge), append(links, api.ResultLink{Name: edge.Name, Label: label})
			}
		}
	}
	return edges, links
}

func endName(end m.EdgeEnd) string {
	if end.Name == "" {
		return "a table that was not read"
	}
	return objectShown(end.Schema, end.Name)
}

func endWhy(end m.EdgeEnd) string {
	if end.Reason != "" {
		return sentence(end.Reason)
	}
	return endName(end) + " is not among the names that were read."
}

// fixedWhy says why the rows of a traced result cannot be changed here.
func fixedWhy(object m.Object, key *api.ResultKey, neighbour Neighbour, target Target) string {
	shown := objectShown(object.Schema, object.Name)
	switch {
	case object.Key.Class != m.ClassTable:
		return fmt.Sprintf("%s is a view. Troth changes rows of tables only.", shown)
	case key == nil:
		return fmt.Sprintf("The result does not hold every column of a primary or unique key of %s, so Troth cannot tell a row from others.", shown)
	case neighbour.Unusable != "":
		return neighbour.Unusable
	case neighbour.ReadOnly || (neighbour.ID == target.Ref.ID && target.ReadOnly):
		return fmt.Sprintf("%s is read-only in Troth.", neighbour.Name)
	}
	return ""
}
