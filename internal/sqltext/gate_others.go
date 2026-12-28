package sqltext

import "strings"

// The gate for PostgreSQL, MySQL and SQLite. As for T-SQL (gate.go) it names
// what it knows to only read and refuses the rest. A function can still do
// more than its name says; the adapters therefore also open the session of a
// read-only database read-only at the server, which a function cannot get
// past, and this gate refuses what would switch that off.

// pgReads, mysqlReads and sqliteReads are the first words of statements that
// may only read, or change nothing but the session.
var (
	pgReads     = setOf(`SELECT WITH VALUES TABLE SHOW EXPLAIN SET`)
	mysqlReads  = setOf(`SELECT WITH VALUES TABLE SHOW EXPLAIN DESCRIBE DESC HELP USE SET`)
	sqliteReads = setOf(`SELECT WITH VALUES EXPLAIN PRAGMA`)
)

// changesData are words that stand only in statements that change data or
// structure, or that run code the text does not show.
var (
	pgChanges     = setOf(`INSERT UPDATE DELETE MERGE TRUNCATE CREATE ALTER DROP GRANT REVOKE INTO COPY CALL DO`)
	mysqlChanges  = setOf(`INSERT UPDATE DELETE REPLACE TRUNCATE CREATE ALTER DROP RENAME GRANT REVOKE INTO CALL LOAD HANDLER`)
	sqliteChanges = setOf(`INSERT UPDATE DELETE REPLACE CREATE ALTER DROP ATTACH DETACH VACUUM REINDEX INTO`)
)

// changingFunctions change something on the server although they are called
// in a SELECT. They are refused by name; other functions cannot be seen into.
var (
	pgFunctions = setOf(`SET_CONFIG NEXTVAL SETVAL PG_TERMINATE_BACKEND PG_CANCEL_BACKEND PG_RELOAD_CONF PG_ADVISORY_LOCK
		PG_ADVISORY_LOCK_SHARED PG_ADVISORY_XACT_LOCK PG_ADVISORY_XACT_LOCK_SHARED PG_TRY_ADVISORY_LOCK PG_TRY_ADVISORY_XACT_LOCK
		LO_IMPORT LO_EXPORT LO_UNLINK LO_CREATE LO_FROM_BYTEA LO_PUT DBLINK DBLINK_EXEC DBLINK_CONNECT PG_SWITCH_WAL
		PG_CREATE_RESTORE_POINT PG_PROMOTE PG_NOTIFY PG_STAT_RESET PG_LOGICAL_EMIT_MESSAGE PG_CREATE_LOGICAL_REPLICATION_SLOT
		PG_CREATE_PHYSICAL_REPLICATION_SLOT PG_DROP_REPLICATION_SLOT TXID_CURRENT PG_CURRENT_XACT_ID`)
	mysqlFunctions  = setOf(`GET_LOCK RELEASE_LOCK RELEASE_ALL_LOCKS NEXTVAL SETVAL`)
	sqliteFunctions = setOf(`LOAD_EXTENSION`)
)

// Settings that a read-only database may change for its session: none of
// them changes how text is read or whether the session may write, nor the
// careful session's limits on waiting (lock_timeout, max_execution_time).
var (
	pgSettings = setOf(`SEARCH_PATH STATEMENT_TIMEOUT TIMEZONE TIME DATESTYLE
		INTERVALSTYLE EXTRA_FLOAT_DIGITS APPLICATION_NAME WORK_MEM BYTEA_OUTPUT CLIENT_MIN_MESSAGES JIT PLAN_CACHE_MODE
		RANDOM_PAGE_COST SEQ_PAGE_COST EFFECTIVE_CACHE_SIZE MAX_PARALLEL_WORKERS_PER_GATHER`)
	mysqlSettings = setOf(`SQL_SELECT_LIMIT TIME_ZONE LC_TIME_NAMES GROUP_CONCAT_MAX_LEN
		DIV_PRECISION_INCREMENT CTE_MAX_RECURSION_DEPTH PROFILING OPTIMIZER_SWITCH`)
	// SQLite pragmas that only read, also with an argument in brackets.
	sqliteReadingPragmas = setOf(`TABLE_INFO TABLE_XINFO TABLE_LIST INDEX_INFO INDEX_XINFO INDEX_LIST FOREIGN_KEY_LIST
		FOREIGN_KEY_CHECK INTEGRITY_CHECK QUICK_CHECK`)
	// SQLite pragmas that do something although they are given no value.
	sqliteActingPragmas = setOf(`OPTIMIZE WAL_CHECKPOINT INCREMENTAL_VACUUM SHRINK_MEMORY`)
)

func refusedWord(token Token, word string) (Finding, bool) {
	return at(token, "%s is not sent to a read-only database. Troth sends only statements that read.", word), true
}

func notAmongReading(token Token) (Finding, bool) {
	return at(token, "%s is not among the statements that Troth knows to only read, so it is not sent to a read-only database.", token.Text), true
}

// scanned is what the gates of these dialects look for in every token.
type scanned struct {
	changes, functions map[string]bool
}

// scan returns the first token that keeps a statement from a read-only
// database: a word that changes something, a function that does, or a
// lock taken on the rows read.
func (s scanned) scan(tokens []Token) (Finding, bool) {
	for i, token := range tokens {
		calls := i+1 < len(tokens) && tokens[i+1].IsOp("(")
		// "set_config"(...) calls the same function as set_config(...).
		if token.Kind == Quoted && calls && s.functions[strings.ToUpper(token.Name)] {
			return at(token, "%s changes something on the server, so it is not sent to a read-only database.", token.Name), true
		}
		if token.Kind != Word {
			continue
		}
		word := strings.ToUpper(token.Text)
		switch {
		case s.functions[word] && calls:
			return at(token, "%s changes something on the server, so it is not sent to a read-only database.", token.Text), true
		case isMemberName(tokens, i):
		case word == "FOR" && i+1 < len(tokens) && tokens[i+1].Is("UPDATE", "SHARE", "NO", "KEY"),
			word == "LOCK" && i+1 < len(tokens) && tokens[i+1].Is("IN"):
			return at(token, "This locks the rows it reads, which can hold up other people's work, so it is not sent to a read-only database."), true
		case s.changes[word]:
			return refusedWord(token, word)
		case movesSequence(tokens, i):
			return at(token, "NEXT VALUE FOR moves a sequence on, so it is not sent to a read-only database."), true
		}
	}
	return Finding{}, false
}

// explained returns the statement that EXPLAIN runs, if it runs one: only
// with ANALYZE does it carry the statement out.
func explained(statement Statement) (Statement, bool) {
	tokens := statement.Tokens
	i := 1
	runs := false
	if i < len(tokens) && tokens[i].IsOp("(") {
		for i < len(tokens) && !tokens[i].IsOp(")") {
			runs = runs || tokens[i].Is("ANALYZE", "ANALYSE")
			i++
		}
		i++
	}
	for i < len(tokens) && tokens[i].Is("ANALYZE", "ANALYSE", "VERBOSE", "FORMAT", "EXTENDED", "PARTITIONS") {
		runs = runs || tokens[i].Is("ANALYZE", "ANALYSE")
		i++
	}
	if !runs || i >= len(tokens) {
		return Statement{}, false
	}
	inner := Statement{Tokens: tokens[i:], Start: tokens[i].Start, End: statement.End, dialect: statement.dialect}
	if tokens[i].Kind == Word {
		inner.First = strings.ToUpper(tokens[i].Text)
	}
	return inner, true
}

func pgNotReading(statement Statement) (Finding, bool) {
	if statement.First == "EXPLAIN" {
		if inner, runs := explained(statement); runs {
			return pgNotReading(inner)
		}
		return Finding{}, false // a plan, nothing is carried out
	}
	if finding, refused := (scanned{pgChanges, pgFunctions}).scan(statement.Tokens); refused {
		return finding, true
	}
	if !pgReads[statement.First] {
		return notAmongReading(statement.Tokens[0])
	}
	if statement.First == "SET" {
		return badPGSetting(statement)
	}
	return Finding{}, false
}

// badPGSetting refuses a SET of anything but the session's harmless settings,
// so that default_transaction_read_only, a role or a transaction's mode
// cannot be changed.
func badPGSetting(statement Statement) (Finding, bool) {
	tokens := statement.Tokens
	i := 1
	if i < len(tokens) && tokens[i].Is("SESSION", "LOCAL") && i+1 < len(tokens) && !tokens[i+1].Is("CHARACTERISTICS", "AUTHORIZATION") {
		i++
	}
	if i < len(tokens) && pgSettings[strings.ToUpper(tokens[i].Name)] {
		return Finding{}, false
	}
	if i >= len(tokens) {
		i = 0
	}
	return at(tokens[i], "SET %s is not sent to a read-only database.", tokens[i].Text), true
}

func mysqlNotReading(statement Statement) (Finding, bool) {
	if statement.First == "EXPLAIN" || statement.First == "DESCRIBE" || statement.First == "DESC" {
		if inner, runs := explained(statement); runs {
			return mysqlNotReading(inner)
		}
		return Finding{}, false
	}
	if finding, refused := (scanned{mysqlChanges, mysqlFunctions}).scan(statement.Tokens); refused {
		return finding, true
	}
	if !mysqlReads[statement.First] {
		return notAmongReading(statement.Tokens[0])
	}
	if statement.First == "SET" {
		return badMySQLSetting(statement)
	}
	return Finding{}, false
}

// badMySQLSetting allows SET of user variables (@x) and of a few settings of
// the session. sql_mode, the character set and the transaction's mode change
// how a text is read or whether the session may write, so they are refused.
func badMySQLSetting(statement Statement) (Finding, bool) {
	tokens := statement.Tokens
	depth := 0
	for i := 1; i < len(tokens); i++ {
		token := tokens[i]
		switch {
		case token.IsOp("("):
			depth++
			continue
		case token.IsOp(")"):
			depth--
			continue
		case depth > 0 || !(tokens[i-1].IsOp(",") || i == 1):
			continue
		}
		if token.Is("SESSION", "LOCAL") && i+1 < len(tokens) {
			i++
			token = tokens[i]
		}
		name := token.Name
		if token.Kind == Variable && strings.HasPrefix(token.Text, "@@") {
			name = strings.TrimPrefix(token.Text, "@@")
			if i+2 < len(tokens) && tokens[i+1].IsOp(".") && strings.EqualFold(name, "SESSION") {
				name = tokens[i+2].Name
			}
		} else if token.Kind == Variable {
			continue // a user variable lasts as long as the session
		}
		if !mysqlSettings[strings.ToUpper(name)] {
			return at(token, "SET %s is not sent to a read-only database.", token.Text), true
		}
	}
	return Finding{}, false
}

func sqliteNotReading(statement Statement) (Finding, bool) {
	if statement.First == "EXPLAIN" {
		return Finding{}, false // SQLite only shows how it would run the statement
	}
	if finding, refused := (scanned{sqliteChanges, sqliteFunctions}).scan(statement.Tokens); refused {
		return finding, true
	}
	if !sqliteReads[statement.First] {
		return notAmongReading(statement.Tokens[0])
	}
	if statement.First == "PRAGMA" {
		return writingPragma(statement)
	}
	return Finding{}, false
}

// writingPragma refuses a PRAGMA that is given a value, or that does
// something by itself. Given no value, a pragma reads its setting.
func writingPragma(statement Statement) (Finding, bool) {
	tokens := statement.Tokens
	name := 1
	if name+2 < len(tokens) && tokens[name+1].IsOp(".") {
		name += 2 // schema.pragma
	}
	if name >= len(tokens) {
		return Finding{}, false
	}
	pragma := strings.ToUpper(tokens[name].Name)
	switch {
	case sqliteActingPragmas[pragma]:
		return at(tokens[name], "PRAGMA %s changes the file, so it is not sent to a read-only database.", tokens[name].Text), true
	case name+1 < len(tokens) && tokens[name+1].IsOp("="),
		name+1 < len(tokens) && tokens[name+1].IsOp("(") && !sqliteReadingPragmas[pragma]:
		return at(tokens[name], "PRAGMA %s with a value changes a setting, so it is not sent to a read-only database.", tokens[name].Text), true
	}
	return Finding{}, false
}

// mayChange reports a statement of PostgreSQL, MySQL or SQLite that changes
// data or structure, or may: one that the dialect does not know to read, or
// that holds a word of a change.
func (d *Dialect) mayChange(statement Statement) bool {
	if !d.reads[statement.First] {
		return true
	}
	if statement.First == "EXPLAIN" || statement.First == "DESCRIBE" || statement.First == "DESC" {
		inner, runs := explained(statement)
		return runs && d.mayChange(inner)
	}
	changes := map[*Dialect]map[string]bool{PostgreSQL: pgChanges, MySQL: mysqlChanges, SQLite: sqliteChanges}[d]
	for i, token := range statement.Tokens {
		switch {
		case token.Kind == Unknown:
			return true
		case token.Kind == Word && changes[strings.ToUpper(token.Text)] && !isMemberName(statement.Tokens, i):
			return !(token.Is("UPDATE") && i > 0 && statement.Tokens[i-1].Is("FOR", "KEY", "NO"))
		}
	}
	if statement.First == "PRAGMA" {
		_, writes := writingPragma(statement)
		return writes
	}
	return false
}

// mysqlDatabaseNames finds where a MySQL text names a database: USE, the
// first of two parts of a table's name, and the first of three of a
// column's.
func mysqlDatabaseNames(text string) []DatabaseName {
	var names []DatabaseName
	for _, statement := range MySQL.Statements(text) {
		if statement.First == "USE" && len(statement.Tokens) > 1 {
			names = append(names, DatabaseName{Name: statement.Tokens[1].Name, Token: statement.Tokens[1], Use: true})
			continue
		}
		for _, chain := range chainsOf(statement.Tokens) {
			least := 3
			if chain.position == namesObject {
				least = 2
			}
			if len(chain.parts) >= least {
				names = append(names, DatabaseName{Name: chain.parts[0], Token: chain.first})
			}
		}
	}
	return names
}
