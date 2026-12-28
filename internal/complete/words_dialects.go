package complete

import "troth/internal/sqltext"

// The keywords and types each dialect offers. They differ where it matters
// when writing a query: TOP against LIMIT, RETURNING and ILIKE, APPLY against
// LATERAL, AUTO_INCREMENT. A modest list is enough; anything else is typed.
type wordSet struct {
	start, any, source []string
	afterValue         map[sqltext.Clause][]string
	inside             map[sqltext.Clause][]string
	types              []string
	functions          []string // the engine's own (functions.go)
}

func wordsOf(d *sqltext.Dialect) *wordSet {
	switch d {
	case sqltext.PostgreSQL:
		return pgWords
	case sqltext.MySQL:
		return mysqlWords
	case sqltext.SQLite:
		return sqliteWords
	}
	return tsqlWords
}

var tsqlWords = &wordSet{start: startWords, any: anyWords, source: sourceWords, afterValue: wordsAfterValue, inside: wordsInside, types: dataTypes, functions: tsqlFunctions}

// standardAfter is what follows a value in the three other dialects: LIMIT
// instead of OFFSET ... FETCH, and no OPTION.
var standardAfter = map[sqltext.Clause][]string{
	sqltext.ClauseSelect: {"FROM", "AS", "OVER", "THEN", "ELSE", "END", "WHEN", "UNION ALL"},
	sqltext.ClauseWhere: {"AND", "OR", "IS NULL", "IS NOT NULL", "IN", "NOT IN", "BETWEEN", "LIKE", "GROUP BY", "ORDER BY", "LIMIT",
		"UNION ALL", "THEN", "ELSE", "END"},
	sqltext.ClauseOn:     {"AND", "OR", "JOIN", "LEFT JOIN", "INNER JOIN", "WHERE", "GROUP BY", "ORDER BY", "IS NULL"},
	sqltext.ClauseGroup:  {"HAVING", "ORDER BY", "LIMIT"},
	sqltext.ClauseHaving: {"AND", "OR", "ORDER BY", "LIMIT"},
	sqltext.ClauseOrder:  {"ASC", "DESC", "LIMIT", "OFFSET"},
	sqltext.ClauseSet:    {"WHERE", "FROM", "RETURNING"},
}

func withAfter(extra map[sqltext.Clause][]string) map[sqltext.Clause][]string {
	out := map[sqltext.Clause][]string{}
	for clause, words := range standardAfter {
		out[clause] = append(append([]string{}, words...), extra[clause]...)
	}
	return out
}

var pgWords = &wordSet{
	start: []string{"SELECT", "WITH", "INSERT INTO", "UPDATE", "DELETE FROM", "CALL", "SET", "SHOW", "EXPLAIN", "BEGIN", "COMMIT",
		"ROLLBACK", "CREATE", "ALTER", "DROP"},
	any: []string{"SELECT", "FROM", "WHERE", "JOIN", "ON", "AND", "OR", "AS", "GROUP BY", "ORDER BY", "LIMIT", "INSERT INTO", "UPDATE",
		"DELETE FROM", "VALUES", "SET", "RETURNING", "NULL"},
	source: []string{"AS", "JOIN", "LEFT JOIN", "INNER JOIN", "RIGHT JOIN", "FULL JOIN", "CROSS JOIN", "JOIN LATERAL", "ON", "USING", "WHERE",
		"GROUP BY", "ORDER BY", "LIMIT", "SET", "VALUES", "SELECT", "RETURNING", "UNION ALL"},
	afterValue: withAfter(map[sqltext.Clause][]string{sqltext.ClauseWhere: {"ILIKE", "IS DISTINCT FROM"}, sqltext.ClauseOrder: {"NULLS FIRST", "NULLS LAST"}}),
	inside: map[sqltext.Clause][]string{
		sqltext.ClauseSelect: {"DISTINCT", "DISTINCT ON", "CASE", "COUNT", "SUM", "MIN", "MAX", "AVG", "COALESCE", "NULLIF", "CAST", "now()", "NULL", "FROM"},
		sqltext.ClauseWhere:  {"NOT", "EXISTS", "NULL", "CASE", "SELECT", "COALESCE", "CAST", "ANY", "now()"},
		sqltext.ClauseOn:     {"NOT", "EXISTS", "NULL", "CASE"},
		sqltext.ClauseGroup:  {"BY"},
		sqltext.ClauseHaving: {"COUNT", "SUM", "MIN", "MAX", "AVG", "NOT"},
		sqltext.ClauseOrder:  {"BY", "CASE"},
		sqltext.ClauseSet:    {"NULL", "DEFAULT", "CASE", "COALESCE", "now()"},
	},
	types: []string{"integer", "bigint", "smallint", "boolean", "numeric(18, 2)", "real", "double precision", "text", "varchar(50)",
		"char(10)", "date", "timestamp", "timestamptz", "time", "interval", "uuid", "bytea", "json", "jsonb", "serial", "bigserial"},
	functions: pgFunctions,
}

var mysqlWords = &wordSet{
	start: []string{"SELECT", "WITH", "INSERT INTO", "REPLACE INTO", "UPDATE", "DELETE FROM", "CALL", "USE", "SET", "SHOW", "DESCRIBE",
		"EXPLAIN", "START TRANSACTION", "COMMIT", "ROLLBACK", "CREATE", "ALTER", "DROP"},
	any: []string{"SELECT", "FROM", "WHERE", "JOIN", "ON", "AND", "OR", "AS", "GROUP BY", "ORDER BY", "LIMIT", "INSERT INTO", "UPDATE",
		"DELETE FROM", "VALUES", "SET", "NULL"},
	source: []string{"AS", "JOIN", "LEFT JOIN", "INNER JOIN", "RIGHT JOIN", "CROSS JOIN", "STRAIGHT_JOIN", "ON", "USING", "WHERE",
		"GROUP BY", "ORDER BY", "LIMIT", "SET", "VALUES", "SELECT", "UNION ALL"},
	afterValue: withAfter(map[sqltext.Clause][]string{sqltext.ClauseWhere: {"REGEXP"}, sqltext.ClauseSet: {"ON DUPLICATE KEY UPDATE"}}),
	inside: map[sqltext.Clause][]string{
		sqltext.ClauseSelect: {"DISTINCT", "CASE", "COUNT", "SUM", "MIN", "MAX", "AVG", "COALESCE", "IFNULL", "CAST", "CONCAT", "NOW()", "NULL", "FROM"},
		sqltext.ClauseWhere:  {"NOT", "EXISTS", "NULL", "CASE", "SELECT", "COALESCE", "IFNULL", "CAST", "NOW()"},
		sqltext.ClauseOn:     {"NOT", "EXISTS", "NULL", "CASE"},
		sqltext.ClauseGroup:  {"BY"},
		sqltext.ClauseHaving: {"COUNT", "SUM", "MIN", "MAX", "AVG", "NOT"},
		sqltext.ClauseOrder:  {"BY", "CASE"},
		sqltext.ClauseSet:    {"NULL", "DEFAULT", "CASE", "COALESCE", "NOW()"},
	},
	types: []string{"int", "bigint", "smallint", "tinyint", "decimal(18, 2)", "double", "float", "varchar(50)", "char(10)", "text",
		"longtext", "date", "datetime", "timestamp", "time", "json", "blob", "varbinary(255)", "enum('a', 'b')", "int AUTO_INCREMENT"},
	functions: mysqlFunctions,
}

var sqliteWords = &wordSet{
	start: []string{"SELECT", "WITH", "INSERT INTO", "INSERT OR REPLACE INTO", "UPDATE", "DELETE FROM", "PRAGMA", "EXPLAIN QUERY PLAN",
		"BEGIN", "COMMIT", "ROLLBACK", "CREATE", "ALTER", "DROP"},
	any: []string{"SELECT", "FROM", "WHERE", "JOIN", "ON", "AND", "OR", "AS", "GROUP BY", "ORDER BY", "LIMIT", "INSERT INTO", "UPDATE",
		"DELETE FROM", "VALUES", "SET", "RETURNING", "NULL"},
	source: []string{"AS", "JOIN", "LEFT JOIN", "INNER JOIN", "CROSS JOIN", "ON", "USING", "WHERE", "GROUP BY", "ORDER BY", "LIMIT", "SET",
		"VALUES", "SELECT", "RETURNING", "UNION ALL"},
	afterValue: withAfter(map[sqltext.Clause][]string{sqltext.ClauseWhere: {"GLOB", "IS NOT"}}),
	inside: map[sqltext.Clause][]string{
		sqltext.ClauseSelect: {"DISTINCT", "CASE", "COUNT", "SUM", "MIN", "MAX", "AVG", "COALESCE", "IFNULL", "CAST", "datetime('now')", "NULL", "FROM"},
		sqltext.ClauseWhere:  {"NOT", "EXISTS", "NULL", "CASE", "SELECT", "COALESCE", "IFNULL", "CAST"},
		sqltext.ClauseOn:     {"NOT", "EXISTS", "NULL", "CASE"},
		sqltext.ClauseGroup:  {"BY"},
		sqltext.ClauseHaving: {"COUNT", "SUM", "MIN", "MAX", "AVG", "NOT"},
		sqltext.ClauseOrder:  {"BY", "CASE"},
		sqltext.ClauseSet:    {"NULL", "DEFAULT", "CASE", "COALESCE"},
	},
	types:     []string{"INTEGER", "INTEGER PRIMARY KEY", "REAL", "TEXT", "BLOB", "NUMERIC"},
	functions: sqliteFunctions,
}
