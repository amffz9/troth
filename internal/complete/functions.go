package complete

import (
	"strings"

	"troth/internal/api"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// The functions each engine has of its own, by the names most often written.
// They are offered where a value stands, once something is typed, after the
// columns: a database's own functions come from what was read of it, these
// are known without one. The lists are not complete, and are not meant to be.

var tsqlFunctions = []string{"ABS", "AVG", "CAST", "CEILING", "CHARINDEX", "COALESCE", "CONCAT", "CONCAT_WS", "CONVERT", "COUNT",
	"COUNT_BIG", "DATEADD", "DATEDIFF", "DATEFROMPARTS", "DATENAME", "DATEPART", "DAY", "DB_NAME", "DENSE_RANK", "EOMONTH", "FLOOR",
	"FORMAT", "GETDATE", "GETUTCDATE", "IIF", "ISJSON", "ISNULL", "ISNUMERIC", "JSON_QUERY", "JSON_VALUE", "LAG", "LEAD", "LEFT", "LEN",
	"LOWER", "LTRIM", "MAX", "MIN", "MONTH", "NEWID", "NULLIF", "OBJECT_ID", "PATINDEX", "RANK", "REPLACE", "REPLICATE", "RIGHT", "ROUND",
	"ROW_NUMBER", "RTRIM", "SCOPE_IDENTITY", "STRING_AGG", "STUFF", "SUBSTRING", "SUM", "SYSDATETIME", "SYSUTCDATETIME", "TRIM",
	"TRY_CAST", "TRY_CONVERT", "UPPER", "YEAR"}

var pgFunctions = []string{"abs", "age", "array_agg", "avg", "ceil", "char_length", "coalesce", "concat", "concat_ws", "count",
	"date_part", "date_trunc", "dense_rank", "extract", "floor", "format", "gen_random_uuid", "greatest", "jsonb_agg",
	"jsonb_build_object", "lag", "lead", "least", "left", "length", "lower", "lpad", "ltrim", "max", "min", "now", "nullif", "position",
	"rank", "regexp_replace", "replace", "right", "round", "row_number", "rpad", "rtrim", "split_part", "string_agg", "substring", "sum",
	"to_char", "to_date", "to_timestamp", "trim", "upper"}

var mysqlFunctions = []string{"ABS", "AVG", "CEIL", "CHAR_LENGTH", "COALESCE", "CONCAT", "CONCAT_WS", "COUNT", "CURDATE", "DATE_ADD",
	"DATE_FORMAT", "DATE_SUB", "DATEDIFF", "DAY", "DENSE_RANK", "FLOOR", "GREATEST", "GROUP_CONCAT", "IF", "IFNULL", "INSTR",
	"JSON_EXTRACT", "LAG", "LAST_INSERT_ID", "LEAD", "LEAST", "LEFT", "LENGTH", "LOCATE", "LOWER", "LPAD", "LTRIM", "MAX", "MIN", "MONTH",
	"NOW", "NULLIF", "RANK", "REPLACE", "RIGHT", "ROUND", "ROW_NUMBER", "RPAD", "RTRIM", "STR_TO_DATE", "SUBSTRING", "SUM",
	"TIMESTAMPDIFF", "TRIM", "UNIX_TIMESTAMP", "UPPER", "UUID", "YEAR"}

var sqliteFunctions = []string{"abs", "avg", "coalesce", "count", "date", "datetime", "dense_rank", "group_concat", "ifnull", "iif",
	"instr", "json_extract", "julianday", "lag", "last_insert_rowid", "lead", "length", "lower", "ltrim", "max", "min", "nullif",
	"printf", "random", "rank", "replace", "round", "row_number", "rtrim", "strftime", "substr", "sum", "time", "total", "trim",
	"typeof", "upper"}

// builtIns offers the engine's own functions that begin as typed. A word the
// keywords of this place have offered already, as COUNT or GETDATE(), is not
// offered twice.
func (a *answer) builtIns() {
	offered := map[string]bool{}
	for _, item := range a.Items {
		offered[strings.ToUpper(strings.TrimSuffix(item.Label, "()"))] = true
	}
	for _, name := range a.words.functions {
		// Only a name that begins as typed: among the columns of a table, a
		// function whose letters merely occur in that order is noise.
		if offered[strings.ToUpper(name)] || !strings.HasPrefix(strings.ToUpper(name), strings.ToUpper(a.place.typed)) {
			continue
		}
		name = a.cased(name)
		a.offer(rankKeyword, name, api.Suggestion{Kind: api.SuggestFunction, Label: name, Insert: name + "(", Type: "built-in function", BuiltIn: true})
	}
}

// WithoutNames is the catalog of no database at all: one that is the tab's
// own and holds nothing. Completion over it offers what the text alone
// allows, which is the keywords, data types and functions of the engine.
func WithoutNames(d *sqltext.Dialect) Catalog {
	return Catalog{Dialect: d, Databases: []Database{{Own: true, Names: &m.NamesAndEdges{}}}}
}
