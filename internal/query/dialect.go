package query

import (
	"fmt"
	"regexp"
	"strings"

	"troth/internal/dialect/tsql"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// Dialect is what the engine needs to know of a database engine beyond how
// its text reads (sqltext.Dialect): how a table and a value are written, how
// a change of one row is sent, counted and taken back, and what the engine
// does with transactions. A tab's dialect is chosen by its target's engine;
// dialect_*.go hold one each.
type Dialect interface {
	// Text is how the engine's text reads, and how names are quoted.
	Text() *sqltext.Dialect
	// Table names a table for a statement of a session; database is the one
	// the table is in, which only engines whose sessions reach other
	// databases write.
	Table(database, schema, name string) string
	// Literal writes a value of a column of this type, as the server reads it
	// back: a value arrives as the exact text that Troth shows.
	Literal(value, columnType string) string
	// Value writes a value of a change: as a parameter named name, or, where
	// a parameter would not compare alike, as a literal (param nil).
	Value(name, value, columnType string) (expression string, param *m.QueryParameter)
	// ParameterName names a parameter of a change: prefix and number (v1,
	// k2) where names are free, or its place among all of them (overall,
	// from 1) where parameters are numbered.
	ParameterName(prefix string, number, overall int) string
	// Shown is how a parameter stands in the text: @v1, $1.
	Shown(name string) string
	// Savepoint marks a place in the open transaction; BackTo goes back to it.
	Savepoint(name string) string
	BackTo(name string) string
	// Counted writes a change of one row so that the answer says how many
	// rows it found, and for an insert the value the server gave the column
	// that identity names (quoted), when it is not "".
	Counted(change rowChange) (text string, counted func(*editHeard) (rows int64, identity string))
	// Fixed says why the server does not take a value for a column, or "".
	Fixed(column *m.OutlineColumn) string
	// Overriding is what INSERT statements that give an identity column its
	// value need: statements before and after them, and words before VALUES.
	Overriding(table string) (before, after, inStatement string)
	// NotInTransaction reports the server's error for a statement that
	// cannot run inside a transaction.
	NotInTransaction(message m.QueryMessage) bool
	// ServerReadOnly is set when a session opened for a read-only database
	// is read-only at the server too (model.QueryOptions.Careful).
	ServerReadOnly() bool
	// Opened is said after Troth opens a transaction: what it means on this
	// engine, beginning with a space, or "".
	Opened() string
	// Structure says which objects a statement changes the structure of, run
	// in database (structure.go): nil for one that changes none, an object
	// without a name where the text does not show which.
	Structure(statement sqltext.Statement, database string) []ChangedObject
}

// rowChange is a change of one row, written out, for Counted.
type rowChange struct {
	statement string // ending in a semicolon
	insert    bool
	update    bool
	table     string // as written in the statement
	where     string // the key condition, for an update or a delete
	identity  string // the quoted column whose value the server gives, or ""
}

// dialectOf returns the dialect of an engine; an unknown one is T-SQL's.
func dialectOf(engine string) Dialect {
	switch engine {
	case m.EnginePostgres:
		return postgresDialect{}
	case m.EngineMySQL:
		return mysqlDialect{}
	case m.EngineSQLite:
		return sqliteDialect{}
	}
	return tsqlDialect{}
}

// dialect is the target's.
func (t Target) dialect() Dialect { return dialectOf(t.Engine) }

// dialectOr returns T-SQL's dialect for nil.
func dialectOr(d Dialect) Dialect {
	if d == nil {
		return tsqlDialect{}
	}
	return d
}

// ---------------------------------------------------------------- shared

var (
	numberText = regexp.MustCompile(`^-?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)
	hexText    = regexp.MustCompile(`^0x[0-9A-Fa-f]*$`)
)

// identityOrComputed says why the server gives a column's value itself. Every
// engine refuses a value for a computed column; an identity column takes one
// in some, but its values are the server's to give.
func identityOrComputed(column *m.OutlineColumn) string {
	switch {
	case column.Identity:
		return fmt.Sprintf("%s is an identity column; the server gives its values.", column.Name)
	case column.Computed:
		return fmt.Sprintf("%s is computed from other columns.", column.Name)
	}
	return ""
}

// standardSavepoint is how PostgreSQL, MySQL and SQLite mark a place.
func standardSavepoint(name string) string { return "SAVEPOINT " + name + ";" }
func standardBackTo(name string) string    { return "ROLLBACK TO SAVEPOINT " + name + ";" }

// returning counts a change by the rows that RETURNING gives back, one for
// each row the change touched. PostgreSQL and SQLite have it.
func returning(change rowChange) (string, func(*editHeard) (int64, string)) {
	what := "1"
	if change.identity != "" {
		what = change.identity
	}
	text := strings.TrimSuffix(change.statement, ";") + "\nRETURNING " + what + ";"
	return text, func(heard *editHeard) (int64, string) {
		last := heard.last()
		identity := ""
		if change.identity != "" && len(last.rows) > 0 && len(last.rows[0]) > 0 && last.rows[0][0] != nil {
			identity = *last.rows[0][0]
		}
		return last.seen, identity
	}
}

// qualified joins quoted parts, leaving out empty ones.
func qualified(text *sqltext.Dialect, parts ...string) string {
	var quoted []string
	for _, part := range parts {
		if part != "" {
			quoted = append(quoted, text.Quote(part))
		}
	}
	return strings.Join(quoted, ".")
}

// objectShown is a table's name for messages: schema.name, or the name
// alone where the engine has no schemas.
func objectShown(schema, name string) string {
	if schema == "" {
		return name
	}
	return schema + "." + name
}

// lowerBase is a type's name in lower case without its length or what
// follows it: varchar for "VARCHAR(20)", int for "INT UNSIGNED" and for
// "UNSIGNED INT", as MySQL's driver names it.
func lowerBase(columnType string) string {
	base := strings.TrimPrefix(tsql.BaseType(columnType), "unsigned ")
	switch {
	case strings.HasPrefix(base, "double"), strings.HasPrefix(base, "character"), strings.HasPrefix(base, "bit"),
		strings.HasPrefix(base, "time"), strings.HasPrefix(base, "timestamp"):
		return base
	}
	word, _, _ := strings.Cut(base, " ")
	return word
}
