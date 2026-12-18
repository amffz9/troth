package query

import (
	"fmt"
	"strconv"

	"troth/internal/dialect/tsql"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// tsqlDialect is SQL Server's.
type tsqlDialect struct{}

func (tsqlDialect) Text() *sqltext.Dialect { return sqltext.TSQL }

func (tsqlDialect) Table(database, schema, name string) string {
	return tsql.FullName(database, schema, name)
}

func (tsqlDialect) Literal(value, columnType string) string { return tsql.Literal(value, columnType) }

// Value sends a value as text, which the server converts to the column's
// type where it meets it. Two kinds of column need help: bytes are read from
// their 0x... text, and datetime is written in the one form that every
// language of a session reads alike.
func (tsqlDialect) Value(name, text, columnType string) (string, *m.QueryParameter) {
	expression := "@" + name
	switch {
	case tsql.IsBytesType(columnType):
		expression = "CONVERT(varbinary(max), @" + name + ", 1)"
	case tsql.IsOldDateType(columnType):
		text = tsql.DateText(text)
	}
	kind := m.ParamNText
	switch tsql.BaseType(columnType) {
	case "char", "varchar", "text":
		if isASCII(text) {
			kind = m.ParamText // so that an index of the column can be used
		}
	}
	return expression, &m.QueryParameter{Name: name, Kind: kind, Text: text}
}

func (tsqlDialect) ParameterName(prefix string, number, _ int) string {
	return prefix + strconv.Itoa(number)
}

func (tsqlDialect) Shown(name string) string { return "@" + name }

func (tsqlDialect) Savepoint(name string) string { return "SAVE TRANSACTION " + name + ";" }
func (tsqlDialect) BackTo(name string) string    { return "ROLLBACK TRANSACTION " + name + ";" }

// Counted asks after the change how many rows it touched, and the identity
// value it made in this scope (not a trigger's).
func (tsqlDialect) Counted(change rowChange) (string, func(*editHeard) (int64, string)) {
	// SET ROWCOUNT, which the user may have set in the session, would stop
	// the change at that many rows and hide that more had the key.
	text := "SET ROWCOUNT 0;\n" + change.statement + "\nSELECT @@ROWCOUNT AS [rows], SCOPE_IDENTITY() AS [id];"
	return text, func(heard *editHeard) (int64, string) {
		last := heard.last()
		if len(last.rows) == 0 || len(last.rows[0]) < 2 || last.rows[0][0] == nil {
			return 0, ""
		}
		rows, _ := strconv.ParseInt(*last.rows[0][0], 10, 64)
		identity := ""
		if last.rows[0][1] != nil {
			identity = *last.rows[0][1]
		}
		return rows, identity
	}
}

func (tsqlDialect) Fixed(column *m.OutlineColumn) string {
	if why := identityOrComputed(column); why != "" {
		return why
	}
	switch base := tsql.BaseType(column.Type); base {
	case "timestamp", "rowversion":
		return fmt.Sprintf("%s changes by itself with every change of the row.", column.Name)
	case "sql_variant", "hierarchyid", "geometry", "geography":
		return fmt.Sprintf("Troth cannot write a value of type %s back.", base)
	}
	return ""
}

func (tsqlDialect) Overriding(table string) (string, string, string) {
	return fmt.Sprintf("SET IDENTITY_INSERT %s ON;\n", table), fmt.Sprintf("SET IDENTITY_INSERT %s OFF;\n", table), ""
}

// NotInTransaction: error 226, for statements such as CREATE DATABASE.
func (tsqlDialect) NotInTransaction(message m.QueryMessage) bool { return message.Number == 226 }

// ServerReadOnly: SQL Server has no read-only session; what a login may do
// is its rights (right.go).
func (tsqlDialect) ServerReadOnly() bool { return false }

func (tsqlDialect) Opened() string { return "" }

// Structure: CREATE, ALTER, DROP, SELECT INTO and sp_rename. Any other
// procedure, and dynamic SQL, may have changed something.
func (tsqlDialect) Structure(statement sqltext.Statement, database string) []ChangedObject {
	return tsqlStructure(statement, database)
}
