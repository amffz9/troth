package change

import (
	"fmt"
	"strings"
	"unicode/utf8"

	m "troth/internal/model"
)

// NameFor makes a name for a key, a constraint or an index that the user left
// unnamed, such as PK_Orders or IX_Orders_Date. It is not one the table uses
// already, and not longer than max characters.
func NameFor(prefix string, at Current, table string, columns []string, max int) string {
	base := prefix + "_" + table
	for _, column := range columns {
		base += "_" + column
	}
	if max <= 0 {
		max = 128
	}
	base = cut(base, max)
	if !taken(at, base) {
		return base
	}
	for i := 2; ; i++ {
		suffix := fmt.Sprintf("_%d", i)
		candidate := cut(base, max-len(suffix)) + suffix
		if !taken(at, candidate) {
			return candidate
		}
	}
}

func cut(text string, max int) string {
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	return string([]rune(text)[:max])
}

// taken reports whether the table has a part of that name. Constraint names
// are unique in a schema, so this is only what Troth can see; the server
// refuses one that another table uses.
func taken(at Current, name string) bool {
	if at.Detail == nil {
		return false
	}
	for _, index := range at.Detail.Indexes {
		if strings.EqualFold(index.Name, name) {
			return true
		}
	}
	for _, check := range at.Detail.Checks {
		if strings.EqualFold(check.Name, name) {
			return true
		}
	}
	for _, column := range at.Detail.Columns {
		if strings.EqualFold(column.DefaultName, name) {
			return true
		}
	}
	for _, edges := range [][]m.Edge{at.ForeignKeys, at.ReferencedBy} {
		for _, edge := range edges {
			if strings.EqualFold(edge.Name, name) {
				return true
			}
		}
	}
	return false
}

// Shown writes a table's name for sentences: dbo.Orders, or Orders without a
// schema.
func Shown(schema, name string) string {
	if schema == "" {
		return name
	}
	return schema + "." + name
}

// Title says what a change does, such as "Add column Email to dbo.Customers".
func Title(c Change, at Current) string {
	table := ""
	if at.Detail != nil {
		table = Shown(at.Detail.Object.Schema, at.Detail.Object.Name)
	}
	switch c.Kind {
	case CreateTable:
		return "Create table " + Shown(c.CreateTable.Schema, c.CreateTable.Name)
	case RenameTable:
		return fmt.Sprintf("Rename table %s to %s", table, c.RenameTable.NewName)
	case DropTable:
		return "Delete table " + table
	case AddColumn:
		return fmt.Sprintf("Add column %s to %s", c.AddColumn.Name, table)
	case AlterColumn:
		return fmt.Sprintf("Change column %s of %s", c.AlterColumn.Column, table)
	case RenameColumn:
		return fmt.Sprintf("Rename column %s of %s to %s", c.RenameColumn.Column, table, c.RenameColumn.NewName)
	case DropColumn:
		return fmt.Sprintf("Delete column %s of %s", c.DropColumn.Name, table)
	case AddPrimaryKey:
		return fmt.Sprintf("Add a primary key to %s", table)
	case AddUnique:
		return fmt.Sprintf("Add a unique constraint to %s", table)
	case AddForeignKey:
		return fmt.Sprintf("Add a foreign key from %s to %s", table, Shown(c.AddForeignKey.RefSchema, c.AddForeignKey.RefTable))
	case AddCheck:
		return fmt.Sprintf("Add a check to %s", table)
	case CreateIndex:
		return fmt.Sprintf("Add an index to %s", table)
	case DropPrimaryKey:
		return fmt.Sprintf("Delete the primary key of %s", table)
	case DropUnique:
		return fmt.Sprintf("Delete unique constraint %s of %s", c.Drop.Name, table)
	case DropForeignKey:
		return fmt.Sprintf("Delete foreign key %s of %s", c.Drop.Name, table)
	case DropCheck:
		return fmt.Sprintf("Delete check %s of %s", c.Drop.Name, table)
	case DropIndex:
		return fmt.Sprintf("Delete index %s of %s", c.Drop.Name, table)
	}
	return Words[c.Kind]
}

// Unsupported is the plan for an operation that an engine does not do.
func UnsupportedPlan(c Change, at Current, why string) Plan {
	return Plan{Title: Title(c, at), Mark: Unsupported, Why: why, Warnings: []string{}, Steps: []Step{}}
}

// TypeWords splits a type such as decimal(12, 2) into its lower-case name and
// its numbers; a size of max is -1. ok is false when the arguments are not
// numbers.
func TypeWords(text string) (base string, sizes []int, ok bool) {
	text = strings.TrimSpace(text)
	open := strings.IndexByte(text, '(')
	if open < 0 {
		return strings.ToLower(strings.Join(strings.Fields(text), " ")), nil, true
	}
	base = strings.ToLower(strings.Join(strings.Fields(text[:open]), " "))
	end := strings.LastIndexByte(text, ')')
	if end < open {
		return base, nil, false
	}
	for _, part := range strings.Split(text[open+1:end], ",") {
		part = strings.ToLower(strings.TrimSpace(part))
		if part == "max" {
			sizes = append(sizes, -1)
			continue
		}
		var number int
		if _, err := fmt.Sscanf(part, "%d", &number); err != nil || fmt.Sprint(number) != part {
			return base, nil, false
		}
		sizes = append(sizes, number)
	}
	return base, sizes, true
}

// SameType reports whether two types are written alike, apart from spaces
// and capitals.
func SameType(a, b string) bool {
	squeeze := func(text string) string {
		return strings.ToLower(strings.Join(strings.Fields(strings.NewReplacer("(", " ( ", ")", " ) ", ",", " , ").Replace(text)), ""))
	}
	return squeeze(a) == squeeze(b)
}
