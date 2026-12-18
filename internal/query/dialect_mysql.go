package query

import (
	"fmt"
	"strconv"

	m "troth/internal/model"
	"troth/internal/sqltext"
)

// mysqlDialect is MySQL's and MariaDB's. A session reaches every database of
// the server, so a table is named with its database: `shop`.`orders`.
type mysqlDialect struct{}

func (mysqlDialect) Text() *sqltext.Dialect { return sqltext.MySQL }

func (mysqlDialect) Table(database, _, name string) string {
	return qualified(sqltext.MySQL, database, name)
}

// Literal writes numbers as they are, bytes as 0x..., and other values as
// strings (sqltext's MySQL Text, which needs no backslash).
func (mysqlDialect) Literal(value, columnType string) string {
	switch {
	case isMySQLNumber(columnType) && numberText.MatchString(value):
		return value
	case isMySQLBytes(columnType) && hexText.MatchString(value):
		return value
	}
	return sqltext.MySQL.Text(value)
}

func isMySQLNumber(columnType string) bool {
	switch lowerBase(columnType) {
	case "tinyint", "smallint", "mediumint", "int", "integer", "bigint", "decimal", "numeric", "float", "double", "double precision", "real", "year":
		return true
	}
	return false
}

// isMySQLBytes reports the types that the adapter shows as 0x... (its
// binaryTypeNames, and the column types of the catalog).
func isMySQLBytes(columnType string) bool {
	switch lowerBase(columnType) {
	case "binary", "varbinary", "tinyblob", "blob", "mediumblob", "longblob", "bit", "geometry", "vector":
		return true
	}
	return false
}

// Value writes a literal. Parameters reach MySQL as user variables
// (adapter/mysql), and a user variable carries the session's collation: a
// comparison with a column of another collation fails with error 1267. A
// literal takes the column's collation.
func (d mysqlDialect) Value(_, text, columnType string) (string, *m.QueryParameter) {
	return d.Literal(text, columnType), nil
}

func (mysqlDialect) ParameterName(prefix string, number, _ int) string {
	return prefix + strconv.Itoa(number)
}

func (mysqlDialect) Shown(name string) string { return "@" + name }

func (mysqlDialect) Savepoint(name string) string { return standardSavepoint(name) }
func (mysqlDialect) BackTo(name string) string    { return standardBackTo(name) }

// Counted: MySQL counts the rows an UPDATE changed, not those it found, so a
// value set to what it was counts none. The rows with the key are therefore
// counted and locked before an update. A delete counts what it deleted, and
// an insert gives the AUTO_INCREMENT value it made.
func (mysqlDialect) Counted(change rowChange) (string, func(*editHeard) (int64, string)) {
	switch {
	case change.update:
		text := fmt.Sprintf("SELECT COUNT(*) AS `rows` FROM %s WHERE %s FOR UPDATE;\n%s", change.table, change.where, change.statement)
		return text, func(heard *editHeard) (int64, string) { return heard.number(0, 0), "" }
	case change.insert:
		text := change.statement + "\nSELECT ROW_COUNT() AS `rows`, LAST_INSERT_ID() AS `id`;"
		return text, func(heard *editHeard) (int64, string) {
			last := heard.last()
			identity := ""
			if change.identity != "" && len(last.rows) > 0 && len(last.rows[0]) > 1 && last.rows[0][1] != nil {
				identity = *last.rows[0][1]
			}
			return heard.number(len(heard.results)-1, 0), identity
		}
	}
	text := change.statement + "\nSELECT ROW_COUNT() AS `rows`;"
	return text, func(heard *editHeard) (int64, string) { return heard.number(len(heard.results)-1, 0), "" }
}

func (mysqlDialect) Fixed(column *m.OutlineColumn) string { return identityOrComputed(column) }

// Overriding: an AUTO_INCREMENT column takes the value given.
func (mysqlDialect) Overriding(string) (string, string, string) { return "", "", "" }

// NotInTransaction: MySQL runs everything in a transaction or commits it
// first (transaction.go says when).
func (mysqlDialect) NotInTransaction(m.QueryMessage) bool { return false }

// ServerReadOnly: the session of a read-only database runs with
// SESSION TRANSACTION READ ONLY, and the gate refuses to change that.
func (mysqlDialect) ServerReadOnly() bool { return true }

func (mysqlDialect) Opened() string { return "" }

// Structure: CREATE, ALTER, DROP and RENAME TABLE. db.name is a table of
// another database. What CALL or a prepared statement does is not seen.
func (mysqlDialect) Structure(statement sqltext.Statement, database string) []ChangedObject {
	return mysqlNaming.structureOf(statement, database)
}
