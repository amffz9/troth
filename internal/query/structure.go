package query

import (
	"slices"
	"strings"

	"troth/internal/api"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// What a text changed of structure, and when the host is told, so that it can
// read those objects again (Host.StructureChanged). Only statements that the
// server ran count: those of a batch without an error, and in a batch with
// one those that end on a line before it. A batch that was cut off, or whose
// end is not known, counts whole, since reading again is harmless. The host
// is told once the change can be seen from another session: at once without a
// transaction, after the commit with one, never after a rollback; MySQL keeps
// a change of structure at once, whatever the transaction.

// ChangedObject is an object whose structure a statement changed, as far as
// the text shows it.
type ChangedObject struct {
	Database string // the database it is in, by name
	Schema   string // "" on engines without schemas
	// Name is "" when the text does not show what changed: a procedure ran, or
	// a schema was made. Then only the names of the database are read again.
	Name string
	// Part is set when Name is an index or a trigger whose table the text does
	// not name: the tables that have one of that name are read again.
	Part bool
	// Exact is set when names compare as written (PostgreSQL: the text has
	// folded those without quotes already); otherwise case does not count.
	Exact bool
}

// pendingStructure is what a run changed, with where it ran.
type pendingStructure struct {
	target  Target
	objects []ChangedObject
}

// naming is how an engine's names of objects read.
type naming struct {
	defaultSchema string // "" for engines without schemas
	fold          bool   // names without quotes are folded to lower case (PostgreSQL)
	attached      bool   // the first of two parts is an attached file: main is the file itself (SQLite)
	tableDotIndex bool   // DROP INDEX table.index, without ON (SQL Server)
}

var (
	tsqlNaming     = naming{defaultSchema: "dbo", tableDotIndex: true}
	postgresNaming = naming{defaultSchema: "public", fold: true}
	mysqlNaming    = naming{}
	sqliteNaming   = naming{attached: true}
)

// part reads one part of a name.
func (n naming) part(token sqltext.Token) (string, bool) {
	switch {
	case token.Kind == sqltext.Quoted:
		return token.Name, true
	case token.Kind == sqltext.Word && n.fold:
		return strings.ToLower(token.Text), true
	case token.Kind == sqltext.Word:
		return token.Text, true
	}
	return "", false
}

// nameAt reads a name of several parts at tokens[i]: its parts and the index
// after it. A part left out, as in Archive..Orders, is empty.
func (n naming) nameAt(tokens []sqltext.Token, i int) (parts []string, next int, ok bool) {
	if i >= len(tokens) {
		return nil, i, false
	}
	first, ok := n.part(tokens[i])
	if !ok {
		return nil, i, false
	}
	parts = []string{first}
	for i++; i < len(tokens) && tokens[i].IsOp("."); {
		i++
		if i < len(tokens) {
			if part, ok := n.part(tokens[i]); ok {
				parts = append(parts, part)
				i++
				continue
			}
		}
		parts = append(parts, "")
	}
	return parts, i, true
}

// object places a name in a database. ok is false for a temporary object, a
// name on another server, or one that is not a name.
func (n naming) object(parts []string, database string) (ChangedObject, bool) {
	object := ChangedObject{Database: database, Exact: n.fold}
	last := len(parts) - 1
	if n.defaultSchema == "" {
		if len(parts) > 2 {
			return object, false
		}
		if len(parts) == 2 {
			switch {
			case n.attached && strings.EqualFold(parts[0], "main"):
			case n.attached && strings.EqualFold(parts[0], "temp"):
				return object, false
			case parts[0] != "":
				object.Database = parts[0]
			}
		}
	} else {
		if len(parts) > 3 {
			return object, false // a linked server
		}
		object.Schema = n.defaultSchema
		if len(parts) == 3 && parts[0] != "" {
			object.Database = parts[0]
		}
		if len(parts) >= 2 && parts[last-1] != "" {
			object.Schema = parts[last-1]
		}
		if strings.EqualFold(object.Schema, "pg_temp") {
			return object, false
		}
	}
	object.Name = parts[last]
	if object.Name == "" || strings.HasPrefix(object.Name, "#") {
		return object, false
	}
	return object, true
}

// kinds are the words after CREATE, ALTER and DROP that name an object of a
// database; modifiers may stand before them.
var (
	kinds     = []string{"TABLE", "VIEW", "PROC", "PROCEDURE", "FUNCTION", "TRIGGER", "SEQUENCE", "SYNONYM", "TYPE", "INDEX", "SCHEMA", "DOMAIN", "EVENT", "AGGREGATE"}
	modifiers = []string{"OR", "REPLACE", "ALTER", "TEMP", "TEMPORARY", "UNLOGGED", "GLOBAL", "LOCAL", "UNIQUE", "CLUSTERED", "NONCLUSTERED",
		"COLUMNSTORE", "FULLTEXT", "SPATIAL", "XML", "PRIMARY", "MATERIALIZED", "VIRTUAL", "RECURSIVE", "CONSTRAINT", "FOREIGN", "ONLINE", "OFFLINE", "IGNORE"}
	// After these MySQL writes clauses of its own before the kind:
	// DEFINER = user@host, SQL SECURITY INVOKER, ALGORITHM = MERGE.
	clauses = []string{"DEFINER", "ALGORITHM", "SQL", "SECURITY"}
)

// kindOf finds the kind word of CREATE, ALTER or DROP: its index, or -1, and
// whether the object is temporary.
func kindOf(tokens []sqltext.Token) (at int, temporary bool) {
	lenient := false
	for i := 1; i < len(tokens) && i < 24; i++ {
		token := tokens[i]
		switch {
		case token.Is(kinds...):
			return i, temporary
		case token.Is("TEMP", "TEMPORARY"):
			temporary = true
		case token.Is(clauses...):
			lenient = true
		case token.Is(modifiers...), lenient:
		default:
			return -1, false
		}
	}
	return -1, false
}

// skipWords passes over any of these words.
func skipWords(tokens []sqltext.Token, i int, words ...string) int {
	for i < len(tokens) && tokens[i].Is(words...) {
		i++
	}
	return i
}

// skipParens passes over a bracketed list at tokens[i], such as a function's
// arguments.
func skipParens(tokens []sqltext.Token, i int) int {
	if i >= len(tokens) || !tokens[i].IsOp("(") {
		return i
	}
	depth := 0
	for ; i < len(tokens); i++ {
		switch {
		case tokens[i].IsOp("("):
			depth++
		case tokens[i].IsOp(")"):
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return i
}

// findWord returns the index of the first of these words from i on, or -1.
func findWord(tokens []sqltext.Token, i int, words ...string) int {
	for ; i < len(tokens); i++ {
		if tokens[i].Is(words...) {
			return i
		}
	}
	return -1
}

// structureOf reads CREATE, ALTER, DROP and MySQL's RENAME TABLE: which
// objects they change. database is where the statement runs. It returns nil
// for a statement that changes no structure of a database.
func (n naming) structureOf(statement sqltext.Statement, database string) []ChangedObject {
	tokens := statement.Tokens
	switch statement.First {
	case "CREATE", "ALTER", "DROP":
	case "RENAME":
		return n.renameTables(tokens, database)
	default:
		return nil
	}
	at, temporary := kindOf(tokens)
	if at < 0 || temporary {
		return nil
	}
	kind := strings.ToUpper(tokens[at].Text)
	if kind == "SCHEMA" {
		return []ChangedObject{{Database: database}}
	}
	i := skipWords(tokens, at+1, "IF", "NOT", "EXISTS", "CONCURRENTLY", "ONLY")
	var found []ChangedObject
	seen := false // a name was read; a temporary one is no change of the database
	add := func(parts []string, part bool) (ChangedObject, bool) {
		seen = true
		object, ok := n.object(parts, database)
		if ok {
			object.Part = part
			found = append(found, object)
		}
		return object, ok
	}
	for {
		parts, next, ok := n.nameAt(tokens, i)
		if kind == "INDEX" && ok && tokens[i].Is("ON") {
			parts, next = nil, i // PostgreSQL's CREATE INDEX ON t, without a name
		}
		if !ok {
			break
		}
		next = skipParens(tokens, next)
		switch kind {
		case "INDEX":
			if on := next; on < len(tokens) && tokens[on].Is("ON") {
				if table, after, ok := n.nameAt(tokens, skipWords(tokens, on+1, "ONLY")); ok {
					add(table, false)
					next = after
				}
			} else if n.tableDotIndex && len(parts) > 1 {
				add(parts[:len(parts)-1], false)
			} else if parts != nil {
				add(parts, true)
			}
		case "TRIGGER":
			add(parts, true)
			if on := findWord(tokens, next, "ON"); on >= 0 && on+1 < len(tokens) && !tokens[on+1].Is("DATABASE", "ALL") {
				if table, after, ok := n.nameAt(tokens, skipWords(tokens, on+1, "ONLY")); ok {
					add(table, false)
					next = after
				}
			}
		default:
			old, ok := add(parts, false)
			if ok && statement.First == "ALTER" {
				n.renamedTo(tokens, next, old, add)
			}
		}
		// DROP TABLE a, b names several.
		if statement.First != "DROP" || next >= len(tokens) || !tokens[next].IsOp(",") {
			break
		}
		i = next + 1
	}
	if !seen {
		return []ChangedObject{{Database: database}}
	}
	return found
}

// renamedTo adds the new name of ALTER ... RENAME TO and of PostgreSQL's
// ALTER ... SET SCHEMA.
func (n naming) renamedTo(tokens []sqltext.Token, i int, old ChangedObject, add func([]string, bool) (ChangedObject, bool)) {
	for ; i+2 < len(tokens); i++ {
		switch {
		case tokens[i].Is("RENAME") && tokens[i+1].Is("TO", "AS"):
			if parts, _, ok := n.nameAt(tokens, i+2); ok {
				if len(parts) == 1 && old.Schema != "" {
					parts = []string{old.Schema, parts[0]}
				}
				if len(parts) <= 2 && n.defaultSchema != "" && old.Database != "" {
					parts = append([]string{old.Database}, parts...)
				}
				add(parts, false)
			}
			return
		case tokens[i].Is("SET") && tokens[i+1].Is("SCHEMA"):
			if schema, ok := n.part(tokens[i+2]); ok {
				add([]string{old.Database, schema, old.Name}, false)
			}
			return
		}
	}
}

// renameTables reads MySQL's RENAME TABLE a TO b, c TO d.
func (n naming) renameTables(tokens []sqltext.Token, database string) []ChangedObject {
	if len(tokens) < 2 || !tokens[1].Is("TABLE", "TABLES") {
		return nil
	}
	var found []ChangedObject
	for i := 2; i < len(tokens); i++ {
		parts, next, ok := n.nameAt(tokens, i)
		if !ok {
			break
		}
		if object, ok := n.object(parts, database); ok {
			found = append(found, object)
		}
		i = next
		if i < len(tokens) && tokens[i].IsOp(",") {
			continue
		}
		if i >= len(tokens) || !tokens[i].Is("TO") {
			break
		}
	}
	if len(found) == 0 {
		return []ChangedObject{{Database: database}}
	}
	return found
}

// selectInto reads SELECT ... INTO a new table (SQL Server, PostgreSQL).
func (n naming) selectInto(statement sqltext.Statement, database string) []ChangedObject {
	isQuery := statement.First == "SELECT" || statement.First == "WITH" && !statement.Has("INSERT", "UPDATE", "DELETE", "MERGE")
	if !isQuery {
		return nil
	}
	tokens, depth := statement.Tokens, 0
	for i, token := range tokens {
		switch {
		case token.IsOp("("):
			depth++
		case token.IsOp(")"):
			depth--
		case depth == 0 && token.Is("INTO"):
			at := skipWords(tokens, i+1, "UNLOGGED", "TABLE")
			if at < len(tokens) && tokens[at].Is("TEMP", "TEMPORARY") {
				return nil
			}
			if parts, _, ok := n.nameAt(tokens, at); ok {
				if object, ok := n.object(parts, database); ok {
					return []ChangedObject{object}
				}
			}
			return nil
		}
	}
	return nil
}

// tsqlReadingProcedures are system procedures that only read; running one
// says nothing about structure.
var tsqlReadingProcedures = map[string]bool{"sp_help": true, "sp_helptext": true, "sp_helpindex": true, "sp_helpdb": true,
	"sp_helpconstraint": true, "sp_who": true, "sp_who2": true, "sp_lock": true, "sp_columns": true, "sp_tables": true,
	"sp_spaceused": true, "sp_databases": true, "sp_depends": true, "sp_fkeys": true, "sp_pkeys": true,
	"sp_stored_procedures": true, "sp_describe_first_result_set": true, "sp_server_info": true, "sp_statistics": true}

// tsqlStructure is SQL Server's: what CREATE, ALTER, DROP, SELECT INTO and
// sp_rename change, and that a procedure or dynamic SQL may have changed
// anything (a ChangedObject without a name).
func tsqlStructure(statement sqltext.Statement, database string) []ChangedObject {
	if found := tsqlNaming.structureOf(statement, database); found != nil {
		return found
	}
	if found := tsqlNaming.selectInto(statement, database); found != nil {
		return found
	}
	tokens := statement.Tokens
	call := -1 // where the procedure's name stands
	switch {
	case statement.First == "EXEC" || statement.First == "EXECUTE":
		call = 1
	case statement.First == "INSERT" && statement.Has("EXEC", "EXECUTE"):
		call = statement.Find("EXEC", "EXECUTE") + 1
	case statement.First != "" && statement.RunsHiddenCode() && !statement.Has("EXEC", "EXECUTE"):
		call = 0 // a procedure called without EXEC, first in its batch
	default:
		return nil
	}
	if call+1 < len(tokens) && tokens[call].Kind == sqltext.Variable && tokens[call+1].IsOp("=") {
		call += 2 // EXEC @result = procedure
	}
	parts, next, ok := tsqlNaming.nameAt(tokens, call)
	if !ok || len(parts) > 3 {
		return []ChangedObject{{Database: database}}
	}
	if len(parts) == 3 && parts[0] != "" {
		database = parts[0]
	}
	procedure := strings.ToLower(parts[len(parts)-1])
	switch {
	case procedure == "sp_rename":
		return spRename(tokens[next:], database)
	case tsqlReadingProcedures[procedure]:
		return nil
	}
	return []ChangedObject{{Database: database}}
}

// spRename reads the arguments of sp_rename: @objname, @newname, @objtype.
// A column, an index or statistics are renamed in their table.
func spRename(tokens []sqltext.Token, database string) []ChangedObject {
	values := map[string]string{}
	order := []string{"@objname", "@newname", "@objtype"}
	position := 0
	for i := 0; i < len(tokens); i++ {
		name := ""
		if i+1 < len(tokens) && tokens[i].Kind == sqltext.Variable && tokens[i+1].IsOp("=") {
			name, i = strings.ToLower(tokens[i].Text), i+2
		} else if position < len(order) {
			name = order[position]
		}
		position++
		if i < len(tokens) && (tokens[i].Kind == sqltext.String || tokens[i].Kind == sqltext.Word || tokens[i].Kind == sqltext.Quoted) {
			values[name] = tokens[i].Name
		}
		for i+1 < len(tokens) && !tokens[i+1].IsOp(",") {
			i++
		}
		i++ // the comma
	}
	unknown := []ChangedObject{{Database: database}}
	parts, _, ok := tsqlNaming.nameAt(sqltext.TSQL.Tokens(values["@objname"]), 0)
	if !ok {
		return unknown
	}
	switch strings.ToUpper(values["@objtype"]) {
	case "COLUMN", "INDEX", "STATISTICS":
		if len(parts) < 2 {
			return unknown
		}
		if table, ok := tsqlNaming.object(parts[:len(parts)-1], database); ok {
			return []ChangedObject{table}
		}
		return unknown
	}
	old, ok := tsqlNaming.object(parts, database)
	if !ok {
		return unknown
	}
	renamed := old
	renamed.Name = values["@newname"]
	if renamed.Name == "" {
		return []ChangedObject{old}
	}
	return []ChangedObject{old, renamed}
}

// --------------------------------------------------------------- in a run

// ranInBatch returns the statements of a batch that the server ran, or may
// have. sent tells whether the batch reached the server, runErr is how
// sending it ended, and errorLine the line of the batch where the server's
// first error stands: 0 for none, -1 for one whose place is not known.
func ranInBatch(batch sqltext.Batch, sent bool, runErr error, errorLine, errorStart int) []sqltext.Statement {
	switch {
	case !sent:
		return nil
	case runErr != nil || errorLine == 0:
		return batch.Statements // cut off: what of it ran is not known
	case errorLine < 0:
		return nil
	}
	var ran []sqltext.Statement
	for _, statement := range batch.Statements {
		// SQLite reports the byte where preparation of the failed statement
		// began, even when several statements occupy the same line.
		if errorStart > 0 {
			if statement.End-batch.Start >= errorStart {
				break
			}
		} else {
			lastLine := 1 + strings.Count(batch.Text[:max(0, min(len(batch.Text), statement.End-batch.Start))], "\n")
			if lastLine >= errorLine {
				break
			}
		}
		ran = append(ran, statement)
	}
	// PostgreSQL runs the statements of one message in one transaction,
	// which an error undoes up to the last COMMIT among them.
	if batch.Dialect() == sqltext.PostgreSQL {
		kept := 0
		for i, statement := range ran {
			if statement.Is("COMMIT", "END") {
				kept = i + 1
			}
		}
		ran = ran[:kept]
	}
	return ran
}

// noteStructure adds to a run what the statements of a batch that ran
// changed. database is where the batch began; a USE moves it.
func (e *Engine) noteStructure(on *run, dialect Dialect, ran []sqltext.Statement, database string) {
	var found []ChangedObject
	for _, statement := range ran {
		if statement.First == "USE" && len(statement.Tokens) > 1 {
			database = statement.Tokens[1].Name
			continue
		}
		found = append(found, dialect.Structure(statement, database)...)
	}
	if len(found) == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, object := range found {
		if !slices.Contains(on.structure, object) { // a script that changes a table fifty times names it once
			on.structure = append(on.structure, object)
		}
	}
}

// structureAfterRun tells the host what a run changed, now or, inside a
// transaction that the tab holds, once that is committed. What transactions
// that ended meanwhile held is told too.
func (e *Engine) structureAfterRun(tab *tab, ended *run, state api.RunState) {
	e.mu.Lock()
	changed := pendingStructure{target: ended.target, objects: ended.structure}
	ended.structure = nil
	atOnce := state == api.RunUnknown || changed.target.Engine == m.EngineMySQL || tab.transaction == nil
	if len(changed.objects) > 0 {
		if atOnce {
			tab.released = append(tab.released, changed)
		} else {
			tab.transaction.pending = append(tab.transaction.pending, changed)
		}
	}
	e.mu.Unlock()
	e.tellReleased(tab)
}

// tellReleased tells the host what is visible now: the changes of the tab
// that are no longer held back by a transaction.
func (e *Engine) tellReleased(tab *tab) {
	e.mu.Lock()
	released := tab.released
	tab.released = nil
	e.mu.Unlock()
	e.tellStructure(released)
}

func (e *Engine) tellStructure(changes []pendingStructure) {
	for _, change := range changes {
		e.host.StructureChanged(change.target, change.objects)
	}
}
