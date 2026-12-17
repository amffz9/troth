package complete

import (
	"strings"

	"troth/internal/sqltext"
)

var startWords = []string{"SELECT", "WITH", "INSERT INTO", "UPDATE", "DELETE FROM", "EXEC", "USE", "DECLARE", "SET", "IF",
	"BEGIN TRANSACTION", "COMMIT", "ROLLBACK", "CREATE", "ALTER", "DROP"}

var anyWords = []string{"SELECT", "FROM", "WHERE", "JOIN", "ON", "AND", "OR", "AS", "GROUP BY", "ORDER BY", "INSERT INTO", "UPDATE",
	"DELETE FROM", "VALUES", "SET", "NULL"}

// sourceWords follow the name of a table.
var sourceWords = []string{"AS", "JOIN", "LEFT JOIN", "INNER JOIN", "RIGHT JOIN", "FULL JOIN", "CROSS JOIN", "CROSS APPLY", "OUTER APPLY",
	"ON", "WHERE", "GROUP BY", "ORDER BY", "SET", "VALUES", "SELECT", "UNION ALL"}

// wordsAfterValue follow an expression, by clause.
var wordsAfterValue = map[sqltext.Clause][]string{
	sqltext.ClauseSelect: {"FROM", "AS", "INTO", "OVER", "THEN", "ELSE", "END", "WHEN", "UNION ALL"},
	sqltext.ClauseWhere: {"AND", "OR", "IS NULL", "IS NOT NULL", "IN", "NOT IN", "BETWEEN", "LIKE", "GROUP BY", "ORDER BY", "UNION ALL",
		"THEN", "ELSE", "END"},
	sqltext.ClauseOn:     {"AND", "OR", "JOIN", "LEFT JOIN", "INNER JOIN", "WHERE", "GROUP BY", "ORDER BY", "IS NULL"},
	sqltext.ClauseGroup:  {"HAVING", "ORDER BY"},
	sqltext.ClauseHaving: {"AND", "OR", "ORDER BY"},
	sqltext.ClauseOrder:  {"ASC", "DESC", "OFFSET", "ROWS", "FETCH NEXT", "OPTION"},
	sqltext.ClauseSet:    {"WHERE", "FROM"},
}

// wordsInside can stand where an expression begins, by clause.
var wordsInside = map[sqltext.Clause][]string{
	sqltext.ClauseSelect: {"DISTINCT", "TOP", "CASE", "COUNT", "SUM", "MIN", "MAX", "AVG", "COALESCE", "ISNULL", "CAST", "CONVERT", "GETDATE()",
		"NULL", "FROM"},
	sqltext.ClauseWhere:  {"NOT", "EXISTS", "NULL", "CASE", "SELECT", "COALESCE", "CAST", "GETDATE()"},
	sqltext.ClauseOn:     {"NOT", "EXISTS", "NULL", "CASE"},
	sqltext.ClauseGroup:  {"BY"},
	sqltext.ClauseHaving: {"COUNT", "SUM", "MIN", "MAX", "AVG", "NOT"},
	sqltext.ClauseOrder:  {"BY", "CASE"},
	sqltext.ClauseSet:    {"NULL", "DEFAULT", "CASE", "COALESCE", "GETDATE()"},
}

var dataTypes = []string{"int", "bigint", "smallint", "tinyint", "bit", "decimal(18, 2)", "numeric(18, 2)", "money", "float", "real",
	"date", "datetime2", "datetime", "datetimeoffset", "smalldatetime", "time", "varchar(50)", "varchar(max)", "nvarchar(50)",
	"nvarchar(max)", "char(10)", "nchar(10)", "varbinary(max)", "uniqueidentifier", "xml", "sql_variant"}

// quoteName puts a name in brackets if it cannot stand without them.
func quoteName(name string) string {
	tokens := sqltext.Tokens(name)
	isPlain := len(tokens) == 1 && tokens[0].Kind == sqltext.Word && tokens[0].Text == name && !tokens[0].IsKeyword()
	if isPlain {
		return name
	}
	return "[" + strings.ReplaceAll(name, "]", "]]") + "]"
}
