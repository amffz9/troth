package complete

import (
	"fmt"
	"strings"

	"troth/internal/sqltext"
)

// Use is one name in a text and what it stands for in the catalog. An editor
// colours the names that are known and marks those that are wrong.
type Use struct {
	From, To int // bytes in the text
	Kind     UseKind
	// Problem says why the name is wrong, as a sentence. Only with UseUnknown.
	Problem string
}

type UseKind int

const (
	UseTable   UseKind = iota + 1 // a table, view or synonym that was read
	UseColumn                     // a column of a table the statement reads
	UseUnknown                    // a name the database does not have
)

// Uses finds the names of tables and columns in a text, in the order they
// are written.
//
// A name is called unknown only where that is certain: everything of its
// database was read and is current, no USE stands above, and the text does
// not create it. A table that is not known is one of these, or it is left
// alone. A column is called unknown only behind the name or alias of a table
// whose columns are known; a bare name that fits no column is left alone,
// because it can be an alias, a variable or a function.
func Uses(text string, catalog Catalog) []Use {
	catalog = catalog.prepared()
	own := catalog.own()
	if own == nil {
		return nil
	}
	d := catalog.Dialect
	created := createdNames(d, text)
	var uses []Use
	for _, batch := range d.Batches(text) {
		for _, statement := range batch.Statements {
			reader := useReader{
				resolver: resolver{catalog: catalog, own: own, movedTo: databaseOfUse(d, text, statement.Start, own.Name),
					reading: sqltext.Read(statement), busy: map[*sqltext.Block]bool{}},
				created: created, seen: map[*sqltext.Block][]seen{},
			}
			uses = append(uses, reader.uses()...)
		}
	}
	return uses
}

// useReader finds the uses of one statement.
type useReader struct {
	resolver
	created map[string]bool // names the text makes itself, in upper case
	seen    map[*sqltext.Block][]seen
}

func (r *useReader) uses() []Use {
	var uses []Use
	tokens := r.reading.Tokens
	inSource := make([]bool, len(tokens)) // the token belongs to a table's name or alias
	for _, block := range r.reading.Blocks {
		for _, source := range block.Sources {
			name := r.nameTokens(source, inSource)
			// UPDATE o ... FROM dbo.Orders AS o: the first o is the alias again.
			if isOnlyAnAlias(source, block) {
				continue
			}
			if use, ok := r.tableUse(source, name); ok {
				uses = append(uses, use)
			}
		}
	}
	var inserted []seen // the table of INSERT INTO, whose column list names its columns
	if into := r.reading.InsertInto; into != nil {
		if use, ok := r.tableUse(into, r.nameTokens(into, inSource)); ok {
			uses = append(uses, use)
		}
		inserted = []seen{r.resolve(into)}
	}
	for i, token := range tokens {
		if inSource[i] || !token.IsName() {
			continue
		}
		followed := i+1 < len(tokens) && (tokens[i+1].IsOp(".") || tokens[i+1].IsOp("("))
		if followed {
			continue // a qualifier, or a function
		}
		state := r.reading.States[i]
		if state.ColumnList && inserted != nil {
			if hasColumn(inserted[0], token.Name) {
				uses = append(uses, Use{From: token.Start, To: token.End, Kind: UseColumn})
			}
			continue
		}
		if use, ok := r.columnUse(token, pathBefore(tokens[:i]), state.Block); ok {
			uses = append(uses, use)
		}
	}
	sortUses(uses)
	return uses
}

// nameTokens marks the tokens of a source, and returns those of its name
// without the alias: the names and dots it begins with.
func (r *useReader) nameTokens(source *sqltext.Source, inSource []bool) []sqltext.Token {
	var name []sqltext.Token
	inName := true
	for i, token := range r.reading.Tokens {
		if token.Start < source.Start || token.End > source.End || source.Query != nil {
			continue
		}
		inSource[i] = true
		inName = inName && (token.IsName() || token.IsOp(".")) && len(name) < 2*len(source.Parts)-1
		if inName {
			name = append(name, token)
		}
	}
	return name
}

// tableUse says what the name of a source stands for. A query, a function
// and a name defined in WITH are nobody's table.
func (r *useReader) tableUse(source *sqltext.Source, name []sqltext.Token) (Use, bool) {
	if len(name) == 0 || source.Function || r.queryOf(source) != nil {
		return Use{}, false
	}
	last := source.Parts[len(source.Parts)-1]
	use := Use{From: name[0].Start, To: name[len(name)-1].End}
	found := r.resolve(source)
	switch {
	case found.object != nil:
		use.Kind = UseTable
	case strings.HasPrefix(last, "@") || strings.HasPrefix(last, "#") || r.created[strings.ToUpper(last)]:
		return Use{}, false
	case found.database != nil && r.isCertain(found.database):
		use.Kind = UseUnknown
		use.Problem = fmt.Sprintf("%s is not among the tables and views Troth read in %s.", strings.Join(source.Parts, "."), found.database.Name)
	default:
		return Use{}, false
	}
	return use, true
}

// columnUse says what a name outside FROM stands for, if it is a column of
// a table the block or one around it reads.
func (r *useReader) columnUse(token sqltext.Token, path []string, block *sqltext.Block) (Use, bool) {
	use := Use{From: token.Start, To: token.End, Kind: UseColumn}
	for ; block != nil; block = block.Parent {
		for _, table := range r.tablesOf(block) {
			if !table.isNamedBy(path) {
				continue
			}
			if hasColumn(table, token.Name) {
				return use, true
			}
			if len(path) > 0 && table.object != nil && table.isKnown() && r.isCertain(table.database) {
				use.Kind = UseUnknown
				use.Problem = fmt.Sprintf("%s is not a column of %s.", token.Name, table.object.Schema+"."+table.object.Name)
				return use, true
			}
		}
	}
	return Use{}, false
}

func (r *useReader) tablesOf(block *sqltext.Block) []seen {
	tables, done := r.seen[block]
	if !done {
		tables = r.allOf(block)
		r.seen[block] = tables
	}
	return tables
}

func hasColumn(table seen, name string) bool {
	for _, column := range table.columns {
		if same(column.name, name) {
			return true
		}
	}
	return false
}

// isCertain reports whether a name that is missing from what was read of a
// database is missing from the database: all of it was read and something
// was found, it is not old, the login sees everything, and no USE above may
// have moved the statement.
func (r *useReader) isCertain(database *Database) bool {
	return r.movedTo == "" && database.Names != nil && len(database.Names.Objects) > 0 && len(database.Names.NotRead) == 0 &&
		database.Old == "" && database.Refused == "" && !database.OnlyVisible
}

// createdNames returns the names a text makes itself, in upper case: what
// follows CREATE up to the first bracket or AS, and the table of SELECT INTO.
// They are not looked for in the database.
func createdNames(d *sqltext.Dialect, text string) map[string]bool {
	created := map[string]bool{}
	for _, batch := range d.Batches(text) {
		for _, statement := range batch.Statements {
			tokens := statement.Tokens
			for i, token := range tokens {
				isCreate := statement.First == "CREATE" && token.IsName() &&
					(i+1 == len(tokens) || tokens[i+1].IsOp("(") || tokens[i+1].Is("AS", "ON"))
				isInto := statement.First != "INSERT" && statement.First != "MERGE" && i > 0 && tokens[i-1].Is("INTO") && token.IsName()
				for j := i; isInto && j+2 < len(tokens) && tokens[j+1].IsOp(".") && tokens[j+2].IsName(); j += 2 {
					token = tokens[j+2] // the last part of a dotted name
				}
				if isCreate || isInto {
					created[strings.ToUpper(token.Name)] = true
				}
				if isCreate {
					break
				}
			}
		}
	}
	return created
}

func sortUses(uses []Use) {
	for i := 1; i < len(uses); i++ {
		for j := i; j > 0 && uses[j].From < uses[j-1].From; j-- {
			uses[j], uses[j-1] = uses[j-1], uses[j]
		}
	}
}
