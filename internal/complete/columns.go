package complete

import (
	"fmt"
	"strings"

	"troth/internal/api"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// columns offers every column in scope, the names of the tables, and the whole
// list of a table's columns.
func (a *answer) columns() {
	a.namesOfSelectList()
	if len(a.scope.hidden) > 0 {
		a.leaveOut(callings(a.scope.hidden), "They belong to the outer query. This inner query has no FROM yet, so Troth does not guess which is meant.")
	}
	tables := a.namedTables()
	if len(tables) == 0 {
		if a.place.state.Clause == sqltext.ClauseSelect {
			a.note("No table yet. Columns appear once FROM names one.")
		}
		return
	}
	allKnown := true
	for _, table := range tables {
		allKnown = allKnown && table.isKnown()
	}
	if !allKnown {
		a.leaveOut("Names without a table", "Not every table here is fully known, so a bare name could turn out to be ambiguous.")
	}
	qualify := len(tables) > 1 || !allKnown
	for _, table := range tables {
		a.tellProblem(table)
		a.columnsOfTable(table, qualify, rankUsual)
		a.offer(rankAside, table.called, api.Suggestion{Kind: api.SuggestAlias, Label: table.called, Insert: a.quote(table.called) + ".", Source: a.describe(table), Again: true})
		a.wholeList(table, len(tables) > 1)
	}
}

// namedTables returns the tables in scope that can be named in an expression.
func (a *answer) namedTables() []seen { return named(a.scope.all()) }

// named are the tables that a query can call by a name.
func named(tables []seen) []seen {
	var named []seen
	for _, table := range tables {
		if table.called != "" && !strings.HasPrefix(table.called, "@") {
			named = append(named, table)
		}
	}
	return named
}

func callings(tables []seen) string {
	var names []string
	for _, table := range tables {
		names = append(names, table.called)
	}
	return strings.Join(names, ", ")
}

// namesOfSelectList offers the new names that the select list gives. Only
// ORDER BY knows them.
func (a *answer) namesOfSelectList() {
	if a.place.state.Clause != sqltext.ClauseOrder || a.place.state.Block == nil {
		return
	}
	for _, item := range a.place.state.Block.Items {
		parts, name := item.Column(), item.Name()
		keepsItsName := len(parts) > 0 && parts[len(parts)-1] == name
		if name != "" && !keepsItsName {
			a.offer(rankFirst, name, api.Suggestion{Kind: api.SuggestColumn, Label: name, Insert: a.quote(name), Source: "from the select list"})
		}
	}
}

func (a *answer) tellProblem(table seen) {
	if !table.isKnown() {
		a.note(table.problem)
	}
	if table.database != nil && table.database.Old != "" {
		a.note(table.database.Old)
	}
}

// describe says what a table in scope is.
func (a *answer) describe(table seen) string {
	switch {
	case table.object != nil:
		return a.nameOf(table.database, *table.object)
	case table.database == nil && table.isKnown():
		return "a query in this text"
	}
	return ""
}

// nameOf writes an object's name as a person reads it, with its database when
// that is another one.
func (a *answer) nameOf(database *Database, object m.Object) string {
	name := object.Name
	if object.Schema != "" {
		name = object.Schema + "." + name
	}
	if database != a.own {
		name = database.Name + "." + name
	}
	return name
}

func (a *answer) columnsOfTable(table seen, qualify bool, rank float64) {
	for _, column := range table.columns {
		if column.name != "" {
			a.column(table, column, qualify, rank)
		}
	}
}

func (a *answer) column(table seen, column column, qualify bool, rank float64) {
	insert, source := a.quote(column.name), a.describe(table)
	if qualify {
		insert = a.quote(table.called) + "." + insert
	}
	if table.source.Alias != "" {
		source = strings.TrimSuffix(table.called+", "+source, ", ")
	}
	a.offer(rank, column.name, api.Suggestion{Kind: api.SuggestColumn, Label: column.name, Insert: insert, Type: column.dataType,
		Source: source, Facts: columnFacts(table, column)})
}

func columnFacts(table seen, column column) []string {
	var facts []string
	for _, fact := range []struct {
		isTrue bool
		words  string
	}{
		{column.dataType != "" && !column.nullable, "Not null."},
		{column.inPrimaryKey, "In the primary key."},
		{column.identity, "Filled in by the server (identity)."},
		{column.computed, "Computed."},
		{column.hasDefault, "Has a default."},
	} {
		if fact.isTrue {
			facts = append(facts, fact.words)
		}
	}
	if table.object == nil {
		return facts
	}
	for _, edge := range table.database.Names.Edges {
		if edge.From.Key != table.object.Key || edge.To.State != m.EndResolved {
			continue
		}
		for _, name := range edge.From.Columns {
			if name == column.name {
				facts = append(facts, fmt.Sprintf("Points to %s.%s (%s).", edge.To.Schema, edge.To.Name, strings.Join(edge.To.Columns, ", ")))
			}
		}
	}
	return facts
}

// wholeList offers all columns of a table by name, in place of *.
func (a *answer) wholeList(table seen, qualify bool) {
	names, ok := a.listOf(table, qualify)
	if a.place.state.Clause != sqltext.ClauseSelect || !ok {
		return
	}
	label := table.called + ".*"
	a.offer(rankAside, label, api.Suggestion{Kind: api.SuggestColumns, Label: label, Insert: strings.Join(names, ", "),
		Type: fmt.Sprintf("%d columns by name", len(names)), Source: a.describe(table)})
}

// joinsByName reports whether a query joins tables by the names of their
// columns: NATURAL JOIN, or JOIN ... USING (...). Its * is then not the
// columns of each table one after the other.
func joinsByName(reading *sqltext.Reading, block *sqltext.Block) bool {
	tokens, states := reading.Tokens, reading.States
	for i, token := range tokens {
		if states[i].Block != block {
			continue
		}
		usingList := token.Is("USING") && i+1 < len(tokens) && tokens[i+1].IsOp("(") && reading.First != "MERGE"
		if token.Is("NATURAL") || usingList {
			return true
		}
	}
	return false
}

// listOf returns the names of all columns of a table as a SELECT list writes
// them. ok is false unless every one of them is known.
func (a *answer) listOf(table seen, qualify bool) (names []string, ok bool) {
	if len(table.columns) == 0 || !table.isKnown() {
		return nil, false
	}
	for _, column := range table.columns {
		if column.name == "" {
			return nil, false
		}
		name := a.quote(column.name)
		if qualify {
			name = a.quote(table.called) + "." + name // never a source without a name: see starList
		}
		names = append(names, name)
	}
	return names, true
}

// starList offers what the * before the cursor stands for, to be written in
// its place: the columns of the table before its dot, or those of every table
// of this query, in the order of FROM. A * never stands for the tables of a
// query around it.
func (a *answer) starList() {
	tables := a.scope.here // also a query without a name: its columns are part of a *
	label := "*"
	if len(a.place.path) > 0 {
		label = strings.Join(a.place.path, ".") + ".*"
		var meant []seen
		for _, table := range a.namedTables() {
			if table.isNamedBy(a.place.path) {
				meant = append(meant, table)
			}
		}
		if tables = meant; len(tables) == 0 {
			a.note("Nothing in this query is called " + strings.Join(a.place.path, ".") + ".")
			return
		}
	}
	if len(tables) == 0 {
		a.note("No table yet. A * can be written out once FROM names one.")
		return
	}
	if len(a.place.path) == 0 && len(tables) > 1 && joinsByName(a.place.reading, a.place.state.Block) {
		a.note("With NATURAL or USING, * gives the shared columns once, so it is not written out. table.* can be.")
		return
	}
	qualify := len(tables) > 1 || len(a.place.path) > 0
	if qualify && len(named(tables)) < len(tables) {
		a.note("One of this query's tables has no name to write before its columns, so this * is not written out.")
		return
	}
	var all []string
	for _, table := range tables {
		a.tellProblem(table)
		names, ok := a.listOf(table, qualify)
		if !ok {
			a.note("Not every column of " + table.called + " is known, so this * cannot be written out.")
			return
		}
		all = append(all, names...)
	}
	source := callings(tables)
	if len(tables) == 1 {
		source = a.describe(tables[0])
	}
	a.offer(rankExact, label, api.Suggestion{Kind: api.SuggestColumns, Label: label, Insert: strings.Join(all, ", "),
		Type: fmt.Sprintf("%d columns by name", len(all)), Source: source})
}

// members offers the columns of the one table that stands before the dot.
func (a *answer) members() {
	written := strings.Join(a.place.path, ".")
	for _, table := range a.scope.all() {
		if table.isNamedBy(a.place.path) {
			a.tellProblem(table)
			a.columnsOfTable(table, false, rankFirst)
			return
		}
	}
	for _, table := range a.scope.hidden {
		if table.isNamedBy(a.place.path) {
			a.note(written + " belongs to the outer query. This inner query has no FROM yet, so nothing is offered.")
			return
		}
	}
	a.note("Nothing in this query is called " + written + ".")
}

// insertColumns offers the columns that an INSERT can fill.
func (a *answer) insertColumns() {
	if a.place.reading.InsertInto == nil {
		return
	}
	table := a.resolver().resolve(a.place.reading.InsertInto)
	a.tellProblem(table)
	for _, column := range table.columns {
		switch {
		case column.identity:
			a.leaveOut(column.name, "The server fills it in (identity).")
		case column.computed:
			a.leaveOut(column.name, "It is computed.")
		default:
			a.column(table, column, false, rankFirst)
		}
	}
}
