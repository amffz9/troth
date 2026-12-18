package change

import (
	"fmt"
	"slices"
	"strings"
)

// Warnings in plain words. Troth does not look at the data: a warning says
// what will fail or what is lost if the data is so, and never guesses
// whether it is.

// TypeChange says what changing a column's type does to its values, or
// returns "" for a change that loses nothing, such as int to bigint.
func TypeChange(column, from, to string) string {
	if SameType(from, to) {
		return ""
	}
	fromBase, fromSizes, fromOK := TypeWords(from)
	toBase, toSizes, toOK := TypeWords(to)
	if fromOK && toOK && (fromBase == toBase || widerText(fromBase, toBase)) {
		if why := sizeChange(column, fromBase, fromSizes, toSizes); why != "nothing" {
			return why
		}
		return ""
	}
	if fromOK && toOK && widerNumber(fromBase, toBase) {
		return ""
	}
	return fmt.Sprintf("The values of %s are converted from %s to %s. A value that does not convert makes the change fail, "+
		"and some conversions change values without an error: a fraction can become a whole number, a long text can be cut.", column, from, to)
}

// sizeChange compares the sizes of one kind of type. "nothing" means that no
// value can change.
func sizeChange(column, base string, from, to []int) string {
	larger := func(a, b int) bool { return a == -1 && b != -1 || a > b && b != -1 }
	switch {
	case len(from) == 0 && len(to) == 0:
		return "nothing"
	case len(from) == 1 && len(to) == 1 && slices.Contains(timeTypes, base):
		if from[0] > to[0] {
			return fmt.Sprintf("Fractions of a second in %s are rounded to %d digits, without an error.", column, to[0])
		}
	case len(from) == 1 && len(to) == 1:
		if larger(from[0], to[0]) {
			return fmt.Sprintf("A value of %s longer than %d makes the change fail; where the server is set to allow it, the value is cut instead.", column, to[0])
		}
	case len(from) == 2 && len(to) == 2:
		var words []string
		if from[0]-from[1] > to[0]-to[1] {
			words = append(words, fmt.Sprintf("a value of %s with more than %d digits before the point makes the change fail", column, to[0]-to[1]))
		}
		if from[1] > to[1] {
			words = append(words, fmt.Sprintf("values of %s are rounded to %d decimal places, without an error", column, to[1]))
		}
		if len(words) > 0 {
			return capital(Join(words)) + "."
		}
	default:
		return fmt.Sprintf("The size of %s changes from %v to %v. A value that does not fit makes the change fail, or is cut where the server is set to allow it.", column, from, to)
	}
	return "nothing"
}

func capital(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

var timeTypes = []string{"datetime2", "time", "datetimeoffset", "timestamp", "timestamptz", "datetime", "timestamp with time zone", "timestamp without time zone", "time with time zone", "time without time zone"}

// The ladders of integer types: moving up one loses nothing.
var integerLadders = [][]string{
	{"tinyint", "smallint", "int", "bigint"},
	{"smallint", "integer", "bigint"},
	{"int2", "int4", "int8"},
	{"tinyint", "smallint", "mediumint", "int", "bigint"},
}

func widerNumber(from, to string) bool {
	for _, ladder := range integerLadders {
		i, j := slices.Index(ladder, from), slices.Index(ladder, to)
		if i >= 0 && j >= 0 && i < j {
			return true
		}
	}
	return false
}

// widerText: a text type to one that holds every value of it.
func widerText(from, to string) bool {
	pairs := map[string][]string{
		"char":              {"varchar", "nchar", "nvarchar", "character varying"},
		"varchar":           {"nvarchar"},
		"nchar":             {"nvarchar"},
		"character":         {"character varying", "varchar"},
		"character varying": {"varchar"},
		"binary":            {"varbinary"},
	}
	return slices.Contains(pairs[from], to)
}

// NotNull says what making a column NOT NULL does.
func NotNull(column, table string) string {
	return fmt.Sprintf("If any row of %s has NULL in %s, the change fails. Troth does not look at the data.", table, column)
}

// NewNotNull says what adding a NOT NULL column without a default does.
func NewNotNull(column, table string) string {
	return fmt.Sprintf("If %s has any rows, adding %s fails: a column that does not allow NULL needs a default to fill them.", table, column)
}

// DropsValues says that a column and its values go.
func DropsValues(column, table string) string {
	return fmt.Sprintf("Every value in %s of %s is deleted with the column. The data cannot be brought back by Troth.", column, table)
}

// DropsRows says that a table and its rows go.
func DropsRows(table string, columns int) string {
	return fmt.Sprintf("%s is deleted with every row in it, its %d columns, indexes, constraints and triggers. The data cannot be brought back by Troth.", table, columns)
}

// UsedBy says that the server refuses to change or drop a column while other
// parts use it.
func UsedBy(column, doing string, uses []string) string {
	return fmt.Sprintf("%s is used by %s. The server refuses to %s it while they do; delete them first, then add them again after.", column, Join(uses), doing)
}

// Existing says what a new key or constraint does with the rows already there.
func Existing(what, table string) string {
	return fmt.Sprintf("If rows of %s are already against %s, the change fails. Troth does not look at the data.", table, what)
}

// ReferencedBy names the foreign keys of other tables that use the table.
func ReferencedBy(edges []string, table, doing string) string {
	if len(edges) == 1 {
		return fmt.Sprintf("Foreign key %s points at %s. The server refuses to %s while it does.", edges[0], table, doing)
	}
	return fmt.Sprintf("Foreign keys %s point at %s. The server refuses to %s while they do.", Join(edges), table, doing)
}
