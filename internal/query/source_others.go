package query

import (
	"fmt"
	"strings"

	"troth/internal/sqltext"
)

// Tracing results on PostgreSQL, MySQL and SQLite (source.go has the rest).

// otherYield says how many results a statement of PostgreSQL, MySQL or SQLite
// gives. RETURNING makes a change give one; SELECT ... INTO gives none.
func otherYield(statement sqltext.Statement) yield {
	switch statement.First {
	case "SELECT":
		if statement.Has("INTO") {
			return yieldsNone
		}
		return yieldsOne
	case "VALUES", "TABLE", "SHOW", "EXPLAIN", "DESCRIBE", "DESC":
		return yieldsOne
	case "WITH", "INSERT", "UPDATE", "DELETE", "REPLACE", "MERGE":
		switch {
		case statement.Has("RETURNING"):
			return yieldsOne
		case statement.First == "WITH" && !statement.Has("INSERT", "UPDATE", "DELETE", "MERGE"):
			return yieldsOne
		case statement.First == "WITH":
			return yieldsUnknown
		}
		return yieldsNone
	case "SET", "USE", "BEGIN", "START", "COMMIT", "END", "ROLLBACK", "ABORT", "SAVEPOINT", "RELEASE", "CREATE", "ALTER",
		"DROP", "TRUNCATE", "GRANT", "REVOKE", "RENAME", "ATTACH", "DETACH", "LOCK", "UNLOCK", "COMMENT", "RESET":
		return yieldsNone
	}
	return yieldsUnknown
}

// place says in which database and schemas a table's name is looked up.
// schemas nil means the login's default schema and then the dialect's.
func (in where) place(parts []string) (database string, schemas []string, why string) {
	database = in.database
	text := in.target.dialect().Text()
	switch text {
	case sqltext.MySQL:
		// database.table; MySQL has no schemas within a database.
		if len(parts) == 2 && parts[0] != "" {
			database = parts[0]
		}
		return database, []string{""}, ""
	case sqltext.SQLite:
		// main.table, or the table alone: Troth reads the file's own tables.
		if len(parts) == 2 && !strings.EqualFold(parts[0], "main") {
			return "", nil, fmt.Sprintf("%s is not this file's own database (main). Troth follows only main's tables.", parts[0])
		}
		return database, []string{""}, ""
	case sqltext.PostgreSQL:
		if len(parts) == 3 && parts[0] != "" && !strings.EqualFold(parts[0], database) {
			return "", nil, fmt.Sprintf("A PostgreSQL session reads only its own database, %s.", database)
		}
	default:
		if len(parts) == 3 && parts[0] != "" {
			database = parts[0]
		}
	}
	if len(parts) > 1 && parts[len(parts)-2] != "" {
		schemas = []string{parts[len(parts)-2]}
	}
	return database, schemas, ""
}
