// What the demo's server answers to a statement: invented rows that fit the
// types of the columns. A WHERE that names a row by its key finds that one
// row, and an UPDATE of one row is remembered (changes.go); nothing else is
// stored, so other changes show no effect.

package fakecore

import (
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"
	"time"

	"troth/internal/complete"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

const (
	rowsOfTable  = 1240
	rowsFiltered = 7 // with a WHERE
)

func reply(catalog complete.Catalog, statement sqltext.Statement, receive m.QueryReceiver, changes *sessionChanges) *m.QueryMessage {
	out := complete.OutputOf(statement, catalog)
	if out.Unknown != "" {
		return &m.QueryMessage{Number: 208, Text: fmt.Sprintf("Invalid object name '%s'.", out.Unknown)}
	}
	found := lookUp(catalog, statement, changes)
	switch {
	case statement.First == "PRINT":
		receive.Message(m.QueryMessage{Text: wordsOf(statement)})
	case statement.First == "INSERT":
		receive.Affected(1)
	case statement.Has("UPDATE", "DELETE", "MERGE"):
		if !found.byKey {
			receive.Affected(rowsFiltered)
			break
		}
		if set, ok := pairs(clause(statement, "SET", "WHERE", "FROM", "OUTPUT"), isComma); ok && statement.First == "UPDATE" {
			if row, ok := rowKey(found.table, found.primary, found.where); ok {
				changes.set(row, set)
			}
		}
		receive.Affected(1)
	case len(out.Columns) > 0:
		sendRows(out, statement, receive, found)
	}
	return nil
}

// lookup is what a statement says about the rows of its table.
type lookup struct {
	table   string   // Database.schema.name, for remembered changes
	primary []string // the columns of its primary key
	where   map[string]m.QueryValue
	byKey   bool // the WHERE names one row by a key
	changes *sessionChanges
}

func lookUp(catalog complete.Catalog, statement sqltext.Statement, changes *sessionChanges) lookup {
	found := lookup{changes: changes}
	reading := sqltext.Read(statement)
	if len(reading.Blocks) != 1 || len(reading.Blocks[0].Sources) != 1 {
		return found
	}
	parts := reading.Blocks[0].Sources[0].Parts
	var database *complete.Database
	for i := range catalog.Databases {
		named := len(parts) == 3 && strings.EqualFold(catalog.Databases[i].Name, parts[0])
		if named || (len(parts) < 3 && catalog.Databases[i].Own) {
			database = &catalog.Databases[i]
		}
	}
	if database == nil || database.Names == nil {
		return found
	}
	schema := "dbo"
	if len(parts) > 1 && parts[len(parts)-2] != "" {
		schema = parts[len(parts)-2]
	}
	var keys [][]string
	for _, object := range database.Names.Objects {
		if strings.EqualFold(object.Schema, schema) && strings.EqualFold(object.Name, parts[len(parts)-1]) {
			found.table = database.Name + "." + object.Schema + "." + object.Name
			for _, key := range database.Names.Outlines[object.Key].Keys {
				if key.Primary {
					found.primary = key.Columns
				}
				if key.Primary || key.Unique {
					keys = append(keys, key.Columns)
				}
			}
		}
	}
	found.where, _ = pairs(clause(statement, "WHERE", "ORDER", "GROUP", "OPTION"), isAnd)
	for _, key := range keys {
		covered := true
		for _, column := range key {
			_, named := found.where[strings.ToLower(column)]
			covered = covered && named
		}
		found.byKey = found.byKey || covered
	}
	return found
}

// wordsOf is the text that PRINT is given.
func wordsOf(statement sqltext.Statement) string {
	var text strings.Builder
	for _, token := range statement.Tokens[1:] {
		text.WriteString(token.Name)
	}
	return text.String()
}

func sendRows(out complete.Output, statement sqltext.Statement, receive m.QueryReceiver, found lookup) {
	columns := make([]m.QueryColumn, len(out.Columns))
	constants := constantsOf(statement)
	for i, column := range out.Columns {
		columns[i] = m.QueryColumn{Name: column.Name, Type: column.Type}
		if column.Type == "" {
			columns[i].Type = "int"
			if constants[i].Kind == sqltext.String {
				columns[i].Type = "varchar(50)"
			}
		}
		kind, _, _ := strings.Cut(columns[i].Type, "(")
		switch kind {
		case "tinyint", "smallint", "int", "bigint", "decimal", "numeric", "money", "smallmoney", "float", "real":
			columns[i].Numeric = true
		}
	}
	receive.Columns(columns)
	count := countOf(statement)
	if found.byKey {
		count = 1
	}
	for row := range count {
		values := make([]m.QueryValue, len(columns))
		for i, column := range out.Columns {
			switch constant, isConstant := constants[i]; {
			case isConstant && constant.Kind == sqltext.String:
				values[i] = textPtr(constant.Name)
			case isConstant:
				values[i] = textPtr(constant.Text)
			case column.Type == "": // an expression, mostly COUNT or SUM
				values[i] = textPtr(strconv.Itoa(rowsOfTable - row*3))
			default:
				values[i] = invent(column, row)
			}
		}
		found.fit(out, values)
		if !receive.Row(values) {
			return
		}
	}
	receive.Affected(int64(count))
}

// constantsOf returns, by column, the numbers and texts that stand in a select
// list. With a * in it, the positions of the columns are not those of the list.
func constantsOf(statement sqltext.Statement) map[int]sqltext.Token {
	constants := map[int]sqltext.Token{}
	for i, item := range sqltext.Read(statement).Blocks[0].Items {
		if _, star := item.Star(); star {
			return nil
		}
		if len(item.Tokens) > 0 && (item.Tokens[0].Kind == sqltext.String || item.Tokens[0].Kind == sqltext.Number) {
			constants[i] = item.Tokens[0]
		}
	}
	return constants
}

// countOf says how many rows a query gives.
func countOf(statement sqltext.Statement) int {
	count := rowsOfTable
	switch {
	case !statement.Has("FROM"):
		return 1
	case statement.Has("WHERE", "GROUP"):
		count = rowsFiltered
	}
	for i, token := range statement.Tokens {
		switch name := strings.ToUpper(token.Text); {
		case (name == "COUNT" || name == "SUM" || name == "MAX" || name == "MIN" || name == "AVG") && !statement.Has("GROUP"):
			return 1
		case name == "TOP":
			for _, next := range statement.Tokens[i+1 : min(i+3, len(statement.Tokens))] {
				if limit, err := strconv.Atoi(next.Text); err == nil {
					count = min(count, limit)
				}
			}
		}
	}
	return count
}

func textPtr(text string) m.QueryValue { return &text }

var (
	firstDay = time.Date(2026, 11, 2, 8, 14, 3, 0, time.UTC)
	words    = []string{"Amber", "Birch", "Cedar", "Dahlia", "Elm", "Fern", "Ginkgo", "Hazel", "Iris", "Juniper", "Larch", "Maple"}
)

// invent makes a value that fits a column. The same row and column always have
// the same one. Every fifth value is NULL where it may be, and some text is
// empty, because the window has to show those two apart.
func invent(column complete.OutputColumn, row int) m.QueryValue {
	hash := fnv.New32a()
	fmt.Fprint(hash, column.Name, row)
	chance := int(hash.Sum32() >> 1)
	if column.Nullable && chance%5 == 0 {
		return nil
	}
	kind, _, _ := strings.Cut(column.Type, "(")
	switch kind {
	case "int", "bigint", "smallint", "tinyint":
		if column.Name == "Id" {
			return textPtr(strconv.Itoa(1001 + row))
		}
		return textPtr(strconv.Itoa(chance % 200))
	case "bit":
		return textPtr(strconv.Itoa(chance % 2))
	case "decimal", "numeric", "money", "float", "real":
		return textPtr(fmt.Sprintf("%d.%02d", chance%900, chance%100))
	case "date":
		return textPtr(firstDay.AddDate(0, 0, row%40).Format("2006-01-02"))
	case "datetime", "datetime2", "smalldatetime":
		return textPtr(firstDay.Add(time.Duration(row*97) * time.Minute).Format("2006-01-02 15:04:05.000"))
	case "uniqueidentifier":
		return textPtr(fmt.Sprintf("%08X-1D2E-4F00-9A1B-%012X", chance, row+1))
	case "varbinary", "binary", "rowversion", "timestamp":
		return textPtr(fmt.Sprintf("0x%016X", chance))
	}
	switch {
	case chance%11 == 0:
		return textPtr("")
	case strings.Contains(column.Type, "max"):
		return textPtr(strings.Repeat(words[chance%len(words)]+" and "+words[row%len(words)]+". ", 1+chance%400))
	}
	return textPtr(words[chance%len(words)] + " " + strconv.Itoa(row+1))
}

// fit gives a row the values that the WHERE asks for, and those that were
// changed in it.
func (found lookup) fit(out complete.Output, values []m.QueryValue) {
	byName := map[string]m.QueryValue{}
	for i, column := range out.Columns {
		name := strings.ToLower(column.Name)
		if value, ok := found.where[name]; ok {
			values[i] = value
		}
		byName[name] = values[i]
	}
	row, ok := rowKey(found.table, found.primary, byName)
	if !ok || found.changes == nil {
		return
	}
	changed := found.changes.valuesOf(row)
	for i, column := range out.Columns {
		if value, ok := changed[strings.ToLower(column.Name)]; ok {
			values[i] = value
		}
	}
}
