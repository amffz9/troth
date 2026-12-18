package query

import (
	"strconv"
	"strings"

	m "troth/internal/model"
	"troth/internal/sqltext"
)

// sqliteDialect is SQLite's. A tab's file is the database "main"; tables of
// attached files are not followed, so names are never qualified.
type sqliteDialect struct{}

func (sqliteDialect) Text() *sqltext.Dialect { return sqltext.SQLite }

func (sqliteDialect) Table(_, _, name string) string { return sqltext.SQLite.Quote(name) }

// Literal writes numbers as they are for columns of a numeric affinity, bytes
// as X'...' for columns declared to hold them, and other values quoted.
// SQLite converts a quoted number to the affinity of the column it meets.
func (sqliteDialect) Literal(value, columnType string) string {
	switch {
	case sqliteNumeric(columnType) && numberText.MatchString(value):
		return value
	case sqliteBytes(columnType) && hexText.MatchString(value):
		return "X'" + value[2:] + "'"
	}
	return sqltext.SQLite.Text(value)
}

// sqliteNumeric reports a declared type with INTEGER, REAL or NUMERIC
// affinity, by SQLite's rules for the words in it.
func sqliteNumeric(columnType string) bool {
	upper := strings.ToUpper(columnType)
	switch {
	case upper == "":
		return false
	case strings.Contains(upper, "INT"):
		return true
	case strings.Contains(upper, "CHAR"), strings.Contains(upper, "CLOB"), strings.Contains(upper, "TEXT"), strings.Contains(upper, "BLOB"):
		return false
	}
	return true
}

func sqliteBytes(columnType string) bool {
	upper := strings.ToUpper(columnType)
	return strings.Contains(upper, "BLOB") || strings.Contains(upper, "BINARY")
}

// Value binds the text, which SQLite converts by the column's affinity, or
// bytes for a column declared to hold them.
func (sqliteDialect) Value(name, text, columnType string) (string, *m.QueryParameter) {
	if sqliteBytes(columnType) && hexText.MatchString(text) {
		return "@" + name, &m.QueryParameter{Name: name, Kind: m.ParamBytes, Text: text[2:]}
	}
	return "@" + name, &m.QueryParameter{Name: name, Kind: m.ParamText, Text: text}
}

func (sqliteDialect) ParameterName(prefix string, number, _ int) string {
	return prefix + strconv.Itoa(number)
}

func (sqliteDialect) Shown(name string) string { return "@" + name }

func (sqliteDialect) Savepoint(name string) string { return standardSavepoint(name) }
func (sqliteDialect) BackTo(name string) string    { return standardBackTo(name) }

func (sqliteDialect) Counted(change rowChange) (string, func(*editHeard) (int64, string)) {
	return returning(change)
}

func (sqliteDialect) Fixed(column *m.OutlineColumn) string { return identityOrComputed(column) }

// Overriding: SQLite takes a value for any column.
func (sqliteDialect) Overriding(string) (string, string, string) { return "", "", "" }

// NotInTransaction: SQLite says so in words, as for VACUUM and some PRAGMAs.
func (sqliteDialect) NotInTransaction(message m.QueryMessage) bool {
	text := strings.ToLower(message.Text)
	return strings.Contains(text, "from within a transaction") || strings.Contains(text, "inside a transaction")
}

// ServerReadOnly: the file of a read-only database is opened read-only, with
// query_only on.
func (sqliteDialect) ServerReadOnly() bool { return true }

func (sqliteDialect) Opened() string { return " While it is open, nobody else can write to this file." }

// Structure: CREATE, ALTER and DROP. main.t is the file's own table; one in
// temp is no change of it, and another first part is an attached file.
func (sqliteDialect) Structure(statement sqltext.Statement, database string) []ChangedObject {
	return sqliteNaming.structureOf(statement, database)
}
