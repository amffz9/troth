package tsql

import (
	"regexp"
	"strings"
)

// Literals for values that a query returned. Each value arrives as the exact
// text that Troth shows (adapter/mssql/query_values.go), with the type of its
// column, and is written back so that the server reads the same value: numbers
// as they are, bytes as 0x..., and everything else as a string that the server
// converts where it meets the column.

var (
	number = regexp.MustCompile(`^-?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)
	hexed  = regexp.MustCompile(`^0x[0-9A-Fa-f]*$`)
)

// BaseType is a type's name without its length, in lower case: decimal for
// decimal(12,2).
func BaseType(columnType string) string {
	name, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(columnType)), "(")
	return strings.TrimSpace(name)
}

// IsNumberType reports the types whose values are written as numbers.
func IsNumberType(columnType string) bool {
	switch BaseType(columnType) {
	case "tinyint", "smallint", "int", "bigint", "decimal", "numeric", "money", "smallmoney", "float", "real", "bit":
		return true
	}
	return false
}

// IsBytesType reports the types whose values are written as 0x....
func IsBytesType(columnType string) bool {
	switch BaseType(columnType) {
	case "binary", "varbinary", "image", "timestamp", "rowversion":
		return true
	}
	return false
}

// IsOldDateType reports datetime and smalldatetime, which read the text
// 2026-01-31 08:00 according to the session's language. With a T in place of
// the space, the same value is read the same way in every language.
func IsOldDateType(columnType string) bool {
	switch BaseType(columnType) {
	case "datetime", "smalldatetime":
		return true
	}
	return false
}

// DateText writes a value of datetime or smalldatetime so that every language
// reads it alike: 2026-01-31T08:00:00.000. Other text is returned as it is.
func DateText(value string) string {
	if len(value) > 10 && value[4] == '-' && value[7] == '-' && value[10] == ' ' {
		return value[:10] + "T" + value[11:]
	}
	return value
}

// Literal writes a value of a column of this type as a literal.
func Literal(value, columnType string) string {
	switch {
	case IsNumberType(columnType) && number.MatchString(value):
		return value
	case IsBytesType(columnType) && hexed.MatchString(value):
		return value
	case IsOldDateType(columnType):
		return "'" + strings.ReplaceAll(DateText(value), "'", "''") + "'"
	case isNarrowText(columnType) && isPlain(value):
		// A varchar literal for a varchar column, so that its index can be used.
		return "'" + strings.ReplaceAll(value, "'", "''") + "'"
	}
	return QuoteString(value)
}

func isNarrowText(columnType string) bool {
	switch BaseType(columnType) {
	case "char", "varchar", "text":
		return true
	}
	return false
}

// isPlain reports text of ASCII only, which every code page holds alike.
func isPlain(text string) bool {
	for i := 0; i < len(text); i++ {
		if text[i] >= 0x80 {
			return false
		}
	}
	return true
}

// FullName quotes a table's name with its database and schema:
// [Billing].[dbo].[Orders]. Without a database it is [dbo].[Orders].
func FullName(database, schema, name string) string {
	if database == "" {
		return Qualified(schema, name)
	}
	if schema == "" {
		return QuoteIdent(database) + ".." + QuoteIdent(name)
	}
	return QuoteIdent(database) + "." + Qualified(schema, name)
}
