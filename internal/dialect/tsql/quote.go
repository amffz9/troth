package tsql

import (
	"strings"
)

// QuoteIdent brackets an identifier, doubling any closing bracket.
func QuoteIdent(text string) string {
	return "[" + strings.ReplaceAll(text, "]", "]]") + "]"
}

// QuoteString makes a Unicode string literal, doubling single quotes.
func QuoteString(text string) string {
	return "N'" + strings.ReplaceAll(text, "'", "''") + "'"
}

// Qualified quotes schema and name as [schema].[name]. An empty schema gives
// just the quoted name.
func Qualified(schema, name string) string {
	if schema == "" {
		return QuoteIdent(name)
	}
	return QuoteIdent(schema) + "." + QuoteIdent(name)
}

func quoteList(columns []string) string {
	quoted := make([]string, len(columns))
	for i, column := range columns {
		quoted[i] = QuoteIdent(column)
	}
	return strings.Join(quoted, ", ")
}
