package query

import (
	"strconv"

	m "troth/internal/model"
	"troth/internal/sqltext"
)

// postgresDialect is PostgreSQL's. A session belongs to one database, so
// tables are named by schema and name only.
type postgresDialect struct{}

func (postgresDialect) Text() *sqltext.Dialect { return sqltext.PostgreSQL }

func (postgresDialect) Table(_, schema, name string) string {
	return qualified(sqltext.PostgreSQL, schema, name)
}

// Literal writes numbers as they are and everything else quoted: a quoted
// literal has no type of its own, so the server reads it as the type of the
// column it meets, bytea's \x... text and booleans' t and f included.
func (postgresDialect) Literal(value, columnType string) string {
	if isPostgresNumber(columnType) && numberText.MatchString(value) {
		return value
	}
	return sqltext.PostgreSQL.Text(value)
}

func isPostgresNumber(columnType string) bool {
	switch lowerBase(columnType) {
	case "smallint", "integer", "bigint", "int2", "int4", "int8", "numeric", "decimal", "real", "double precision", "float4", "float8", "oid":
		return true
	}
	return false
}

// Value sends the text with no type, which the server reads as it reads a
// quoted literal in the same place (adapter/postgres/query_params.go).
func (postgresDialect) Value(name, text, _ string) (string, *m.QueryParameter) {
	return "$" + name, &m.QueryParameter{Name: name, Kind: m.ParamText, Text: text}
}

func (postgresDialect) ParameterName(_ string, _, overall int) string { return strconv.Itoa(overall) }
func (postgresDialect) Shown(name string) string                      { return "$" + name }

func (postgresDialect) Savepoint(name string) string { return standardSavepoint(name) }
func (postgresDialect) BackTo(name string) string    { return standardBackTo(name) }

func (postgresDialect) Counted(change rowChange) (string, func(*editHeard) (int64, string)) {
	return returning(change)
}

func (postgresDialect) Fixed(column *m.OutlineColumn) string { return identityOrComputed(column) }

// Overriding: an identity column GENERATED ALWAYS takes a value only with
// OVERRIDING SYSTEM VALUE; one BY DEFAULT accepts the words too.
func (postgresDialect) Overriding(string) (string, string, string) {
	return "", "", "OVERRIDING SYSTEM VALUE "
}

// NotInTransaction: SQLSTATE 25001, active_sql_transaction, for statements
// such as CREATE DATABASE and VACUUM.
func (postgresDialect) NotInTransaction(message m.QueryMessage) bool {
	return message.State == "25001"
}

// ServerReadOnly: the session of a read-only database is opened with
// default_transaction_read_only on, and the gate refuses to switch it off.
func (postgresDialect) ServerReadOnly() bool { return true }

func (postgresDialect) Opened() string {
	return " In PostgreSQL an error leaves the transaction able only to roll back."
}

// Structure: CREATE, ALTER, DROP and SELECT INTO. Names without quotes are
// folded to lower case, as the server does; one without a schema is in
// public. What a DO block, a function or CALL does is not seen.
func (postgresDialect) Structure(statement sqltext.Statement, database string) []ChangedObject {
	if found := postgresNaming.structureOf(statement, database); found != nil {
		return found
	}
	return postgresNaming.selectInto(statement, database)
}
