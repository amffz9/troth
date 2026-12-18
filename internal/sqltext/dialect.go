package sqltext

import (
	"strings"

	m "troth/internal/model"
)

// Dialect is how one engine writes SQL, as far as reading a text needs to
// know: its quotes and comments, its reserved words, how a text is cut into
// statements, which statements only read, and how a value given apart from
// the text is written. Each token, statement and batch remembers the dialect
// it was read in, so that what is asked of it later is answered in the same
// one. The functions of the package without a dialect read T-SQL.
type Dialect struct {
	Engine string
	// CrossDatabase is set when a statement can name another database of the
	// server (model.EngineInfo).
	CrossDatabase bool
	// Schemas is set when a database holds schemas; DefaultSchema is where an
	// unqualified name is looked for when the login's own is not known.
	Schemas       bool
	DefaultSchema string
	// CanMove is set when a statement (USE) can move a session to another
	// database of the server.
	CanMove bool

	lex   lexical
	words map[string]bool // reserved: cannot name anything without quotes
	// starts are the first words of statements that the dialect knows; a
	// statement that begins otherwise may change anything.
	starts map[string]bool
	// gate says what of a statement keeps it from a read-only database.
	gate func(Statement) (Finding, bool)
	// reads are the first words of statements that may only read.
	reads map[string]bool
}

// lexical is how the characters of a text group into tokens.
type lexical struct {
	brackets           bool // [a name]
	backticks          bool // `a name`
	doubleQuoteStrings bool // "text" is text, not a name
	backslashEscapes   bool // a backslash escapes the next character in text
	escapeStrings      bool // E'text' holds backslash escapes
	dollarQuotes       bool // $tag$ text $tag$
	hashComments       bool // # to the end of the line
	dashNeedsSpace     bool // -- is a comment only before a space or the end
	nestedComments     bool // /* /* */ */
	runComments        bool // /*! ... */ holds SQL that the server runs
	atVariables        bool // @x and @@x are variables
	hashNames          bool // #temp is a name
	dollarParameters   bool // $1 stands for a value
	operatorRuns       bool // a run of signs is one operator, as in PostgreSQL
	goBatches          bool // a line with GO ends a batch
}

// The dialects of the engines Troth knows.
var (
	TSQL = &Dialect{Engine: m.EngineSQLServer, CrossDatabase: true, Schemas: true, DefaultSchema: "dbo", CanMove: true,
		lex:   lexical{brackets: true, nestedComments: true, atVariables: true, hashNames: true, goBatches: true},
		words: keywords, starts: starters}
	PostgreSQL = &Dialect{Engine: m.EnginePostgres, Schemas: true, DefaultSchema: "public",
		lex:   lexical{escapeStrings: true, dollarQuotes: true, nestedComments: true, dollarParameters: true, operatorRuns: true},
		words: pgWords, starts: pgStarts}
	MySQL = &Dialect{Engine: m.EngineMySQL, CrossDatabase: true, CanMove: true,
		lex: lexical{backticks: true, doubleQuoteStrings: true, backslashEscapes: true, hashComments: true,
			dashNeedsSpace: true, runComments: true, atVariables: true},
		words: mysqlWords, starts: mysqlStarts}
	SQLite = &Dialect{Engine: m.EngineSQLite,
		lex:   lexical{brackets: true, backticks: true, atVariables: true},
		words: sqliteWords, starts: sqliteStarts}
)

func init() {
	TSQL.gate, TSQL.reads = notReading, readingStarts
	PostgreSQL.gate, PostgreSQL.reads = pgNotReading, pgReads
	MySQL.gate, MySQL.reads = mysqlNotReading, mysqlReads
	SQLite.gate, SQLite.reads = sqliteNotReading, sqliteReads
}

// DialectOf returns the dialect of an engine. An empty or unknown engine is
// SQL Server, as in model.EngineOf.
func DialectOf(engine string) *Dialect {
	switch engine {
	case m.EnginePostgres:
		return PostgreSQL
	case m.EngineMySQL:
		return MySQL
	case m.EngineSQLite:
		return SQLite
	}
	return TSQL
}

// or returns the dialect, T-SQL for none.
func (d *Dialect) or() *Dialect {
	if d == nil {
		return TSQL
	}
	return d
}

// IsTSQL reports SQL Server's dialect.
func (d *Dialect) IsTSQL() bool { return d.or() == TSQL }

// IsReserved reports a word that needs quotes to be a name.
func (d *Dialect) IsReserved(word string) bool { return d.or().words[strings.ToUpper(word)] }

// QuoteName writes a name so that it stands for itself: as it is if it can,
// else in the dialect's quotes.
func (d *Dialect) QuoteName(name string) string {
	d = d.or()
	tokens := d.Tokens(name)
	if len(tokens) == 1 && tokens[0].Kind == Word && tokens[0].Text == name && !tokens[0].IsKeyword() && plainName(d, name) {
		return name
	}
	return d.Quote(name)
}

// Quote writes a name in the dialect's quotes, always.
func (d *Dialect) Quote(name string) string {
	switch d.or() {
	case TSQL:
		return "[" + strings.ReplaceAll(name, "]", "]]") + "]"
	case MySQL:
		return "`" + strings.ReplaceAll(name, "`", "``") + "`"
	}
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// plainName reports a name that the engine keeps as written without quotes.
// PostgreSQL folds a name without quotes to lower case, so one with capitals
// needs them.
func plainName(d *Dialect, name string) bool {
	if d == PostgreSQL {
		return name == strings.ToLower(name)
	}
	return true
}

// Text writes a text literal that the engine reads back as exactly the text.
func (d *Dialect) Text(text string) string {
	quoted := "'" + strings.ReplaceAll(text, "'", "''") + "'"
	switch d.or() {
	case MySQL:
		// A backslash escapes in MySQL's strings unless the session's
		// sql_mode has NO_BACKSLASH_ESCAPES, so no way of writing one in
		// quotes is read alike by both. Hex, with the character set named,
		// is.
		if strings.ContainsRune(text, '\\') {
			return "_utf8mb4 X'" + hexOf(text) + "'"
		}
	case PostgreSQL:
		// With standard_conforming_strings off, a backslash escapes in quotes;
		// in E'...' it always does, so doubled it reads alike either way.
		if strings.ContainsRune(text, '\\') {
			return "E'" + strings.NewReplacer(`\`, `\\`, "'", "''").Replace(text) + "'"
		}
	case TSQL:
		return "N" + quoted
	}
	return quoted
}

func hexOf(text string) string {
	const digits = "0123456789ABCDEF"
	out := make([]byte, 0, 2*len(text))
	for i := 0; i < len(text); i++ {
		out = append(out, digits[text[i]>>4], digits[text[i]&15])
	}
	return string(out)
}

// Tokens splits a text in this dialect.
func (d *Dialect) Tokens(text string) []Token {
	d = d.or()
	var tokens []Token
	for at := 0; at < len(text); {
		if isSpace(text[at]) {
			at++
			continue
		}
		token := d.tokenAt(text, at)
		token.dialect = d
		tokens = append(tokens, token)
		at = token.End
	}
	return tokens
}

// Statements returns the statements of all batches of a text.
func (d *Dialect) Statements(text string) []Statement {
	var statements []Statement
	for _, batch := range d.Batches(text) {
		statements = append(statements, batch.Statements...)
	}
	return statements
}
