package change

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	m "troth/internal/model"
)

// Validate finds what is wrong with a change's inputs, before any SQL is
// written: what every engine refuses alike. A dialect adds its own problems.
func Validate(c Change, f Features, at Current) []Problem {
	p := &problems{features: f, at: at}
	if !p.oneInput(c) {
		return p.list
	}
	if c.Kind != CreateTable {
		if c.Table == nil {
			p.add("", "Say which table this is about.")
			return p.list
		}
		if at.Detail == nil {
			p.add("", "Troth has not read this table yet. Open it first.")
			return p.list
		}
		if at.Detail.Object.Key.Class != m.ClassTable {
			p.add("", fmt.Sprintf("%s is a %s, not a table.", at.Detail.Object.Name, at.Detail.Object.Key.Class))
			return p.list
		}
	}
	switch c.Kind {
	case CreateTable:
		p.newTable(*c.CreateTable)
	case RenameTable:
		p.name("newName", c.RenameTable.NewName, "the new name")
		if c.RenameTable.NewName == at.Detail.Object.Name {
			p.add("newName", "That is its name now.")
		}
	case DropTable:
	case AddColumn:
		p.column("", *c.AddColumn)
		if _, taken := FindColumn(at.Detail, c.AddColumn.Name); taken {
			p.add("name", fmt.Sprintf("%s has a column %s already.", at.Detail.Object.Name, c.AddColumn.Name))
		}
	case AlterColumn:
		p.alterColumn(*c.AlterColumn)
	case RenameColumn:
		column := p.existing("column", c.RenameColumn.Column)
		p.name("newName", c.RenameColumn.NewName, "the new name")
		if other, taken := FindColumn(at.Detail, c.RenameColumn.NewName); taken && column != nil && other.Name != column.Name {
			p.add("newName", fmt.Sprintf("%s has a column %s already.", at.Detail.Object.Name, other.Name))
		}
		if column != nil && column.Name == c.RenameColumn.NewName {
			p.add("newName", "That is its name now.")
		}
	case DropColumn:
		if p.existing("name", c.DropColumn.Name) != nil && len(at.Detail.Columns) == 1 {
			p.add("name", "It is the table's only column. Delete the table instead.")
		}
	case AddPrimaryKey:
		if primary := PrimaryKey(at.Detail); primary != nil {
			p.add("", fmt.Sprintf("%s has a primary key already: %s. Delete that one first.", at.Detail.Object.Name, primary.Name))
		}
		p.optionalName("name", c.AddKey.Name)
		p.columnList("columns", c.AddKey.Columns)
	case AddUnique:
		p.optionalName("name", c.AddKey.Name)
		p.columnList("columns", c.AddKey.Columns)
	case AddForeignKey:
		p.foreignKey(*c.AddForeignKey)
	case AddCheck:
		p.optionalName("name", c.AddCheck.Name)
		p.expression("expression", c.AddCheck.Expression, true)
	case DropPrimaryKey:
		primary := PrimaryKey(at.Detail)
		switch {
		case primary == nil:
			p.add("", fmt.Sprintf("%s has no primary key.", at.Detail.Object.Name))
		case c.Drop.Name != "" && c.Drop.Name != primary.Name:
			p.add("name", fmt.Sprintf("The primary key of %s is %s, not %s.", at.Detail.Object.Name, primary.Name, c.Drop.Name))
		}
	case DropUnique:
		if index := FindIndex(at.Detail, c.Drop.Name); index == nil || !index.UniqueConstraint {
			p.add("name", fmt.Sprintf("%s has no unique constraint %s.", at.Detail.Object.Name, c.Drop.Name))
		}
	case DropForeignKey:
		if FindEdge(at.ForeignKeys, c.Drop.Name) == nil {
			p.add("name", fmt.Sprintf("%s has no foreign key %s that Troth knows of.", at.Detail.Object.Name, c.Drop.Name))
		}
	case DropCheck:
		if FindCheck(at.Detail, c.Drop.Name) == nil {
			p.add("name", fmt.Sprintf("%s has no check %s.", at.Detail.Object.Name, c.Drop.Name))
		}
	case CreateIndex:
		p.index(*c.CreateIndex)
	case DropIndex:
		index := FindIndex(at.Detail, c.Drop.Name)
		switch {
		case index == nil:
			p.add("name", fmt.Sprintf("%s has no index %s.", at.Detail.Object.Name, c.Drop.Name))
		case index.PrimaryKey:
			p.add("name", fmt.Sprintf("%s is the primary key. Delete it as the primary key.", index.Name))
		case index.UniqueConstraint:
			p.add("name", fmt.Sprintf("%s is a unique constraint. Delete it as a unique constraint.", index.Name))
		}
	}
	return p.list
}

type problems struct {
	features Features
	at       Current
	list     []Problem
}

func (p *problems) add(field, text string) {
	p.list = append(p.list, Problem{Field: field, Text: text})
}

// oneInput checks that the kind is known and that its input, and no other,
// is set.
func (p *problems) oneInput(c Change) bool {
	inputs := map[Kind]bool{
		CreateTable: c.CreateTable != nil, RenameTable: c.RenameTable != nil, AddColumn: c.AddColumn != nil,
		AlterColumn: c.AlterColumn != nil, RenameColumn: c.RenameColumn != nil, DropColumn: c.DropColumn != nil,
		AddPrimaryKey: c.AddKey != nil, AddUnique: c.AddKey != nil, AddForeignKey: c.AddForeignKey != nil,
		AddCheck: c.AddCheck != nil, CreateIndex: c.CreateIndex != nil,
		DropPrimaryKey: c.Drop != nil, DropUnique: c.Drop != nil, DropForeignKey: c.Drop != nil,
		DropCheck: c.Drop != nil, DropIndex: c.Drop != nil, DropTable: true,
	}
	set, known := inputs[c.Kind]
	if !known {
		p.add("", "Troth does not know this change.")
		return false
	}
	given := 0
	for _, isSet := range []bool{c.CreateTable != nil, c.RenameTable != nil, c.AddColumn != nil, c.AlterColumn != nil,
		c.RenameColumn != nil, c.DropColumn != nil, c.AddKey != nil, c.AddForeignKey != nil, c.AddCheck != nil,
		c.CreateIndex != nil, c.Drop != nil} {
		if isSet {
			given++
		}
	}
	wanted := 1
	if c.Kind == DropTable {
		wanted = 0
	}
	if !set || given != wanted {
		p.add("", "The inputs do not belong to this change.")
		return false
	}
	return true
}

// name checks a name that must be given.
func (p *problems) name(field, name, what string) {
	if strings.TrimSpace(name) == "" {
		p.add(field, "Give "+what+".")
		return
	}
	p.optionalName(field, name)
}

// optionalName checks a name that the dialect makes up when it is empty.
func (p *problems) optionalName(field, name string) {
	switch {
	case name == "":
	case strings.TrimSpace(name) != name:
		p.add(field, "A name cannot begin or end with a space.")
	case strings.IndexFunc(name, unicode.IsControl) >= 0:
		p.add(field, "A name cannot hold a line break, a tab or another control character.")
	case p.features.MaxName > 0 && utf8.RuneCountInString(name) > p.features.MaxName:
		p.add(field, fmt.Sprintf("A name can be at most %d characters long.", p.features.MaxName))
	}
}

func (p *problems) newTable(table NewTable) {
	if p.features.Schemas {
		p.name("schema", table.Schema, "the schema")
	} else if table.Schema != "" {
		p.add("schema", "This engine has no schemas.")
	}
	p.name("name", table.Name, "the table a name")
	if len(table.Columns) == 0 {
		p.add("columns", "A table needs at least one column.")
	}
	seen := map[string]bool{}
	identities := 0
	for i, column := range table.Columns {
		p.column(fmt.Sprintf("columns.%d.", i), column)
		lower := strings.ToLower(column.Name)
		if seen[lower] && column.Name != "" {
			p.add(fmt.Sprintf("columns.%d.name", i), fmt.Sprintf("There is a column %s already.", column.Name))
		}
		seen[lower] = true
		if column.Identity != nil {
			identities++
		}
	}
	if identities > 1 {
		p.add("columns", "A table can have one identity column only.")
	}
	p.optionalName("primaryKeyName", table.PrimaryKeyName)
	keyed := map[string]bool{}
	for _, name := range table.PrimaryKey {
		if !seen[strings.ToLower(name)] {
			p.add("primaryKey", fmt.Sprintf("There is no column %s.", name))
		}
		if keyed[strings.ToLower(name)] {
			p.add("primaryKey", fmt.Sprintf("%s is in the key twice.", name))
		}
		keyed[strings.ToLower(name)] = true
	}
	for i, column := range table.Columns {
		if keyed[strings.ToLower(column.Name)] && column.Nullable {
			p.add(fmt.Sprintf("columns.%d.nullable", i), fmt.Sprintf("%s is in the primary key, so it cannot allow NULL.", column.Name))
		}
	}
}

// column checks a column to create. prefix is put before each field.
func (p *problems) column(prefix string, column Column) {
	p.name(prefix+"name", column.Name, "the column a name")
	p.typeText(prefix+"type", column.Type)
	p.expression(prefix+"default", column.Default, false)
	if column.Identity != nil {
		if !p.features.Identity {
			p.add(prefix+"identity", "This engine has no identity columns.")
		}
		p.identity(prefix, *column.Identity)
		if column.Default != "" {
			p.add(prefix+"default", "An identity column cannot have a default.")
		}
	}
}

func (p *problems) identity(prefix string, identity Identity) {
	for field, text := range map[string]string{"seed": identity.Seed, "increment": identity.Increment} {
		if text != "" && !wholeNumber.MatchString(text) {
			p.add(prefix+field, "Write a whole number, such as 1.")
		}
	}
	if identity.Increment != "" && strings.Trim(identity.Increment, "-0") == "" {
		p.add(prefix+"increment", "The increment cannot be 0.")
	}
}

var wholeNumber = regexp.MustCompile(`^-?[0-9]{1,38}$`)

func (p *problems) alterColumn(wanted ColumnChange) {
	column := p.existing("column", wanted.Column)
	p.typeText("type", wanted.Type)
	p.expression("default", wanted.Default, false)
	if wanted.AddIdentity != nil {
		if !p.features.Identity {
			p.add("addIdentity", "This engine has no identity columns.")
		}
		p.identity("", *wanted.AddIdentity)
	}
	if column == nil {
		return
	}
	if column.Computed.State != m.DefAbsent {
		p.add("column", fmt.Sprintf("%s is computed. Troth does not change computed columns.", column.Name))
	}
	if wanted.AddIdentity != nil && column.Identity != nil {
		p.add("addIdentity", fmt.Sprintf("%s is an identity column already.", column.Name))
	}
}

// existing finds a column of the table, or says that there is none.
func (p *problems) existing(field, name string) *m.Column {
	if name == "" {
		p.add(field, "Say which column.")
		return nil
	}
	column, ok := FindColumn(p.at.Detail, name)
	if !ok {
		p.add(field, fmt.Sprintf("%s has no column %s.", p.at.Detail.Object.Name, name))
		return nil
	}
	return column
}

// columnList checks columns of the table, given in order.
func (p *problems) columnList(field string, names []string) {
	if len(names) == 0 {
		p.add(field, "Choose at least one column.")
	}
	seen := map[string]bool{}
	for _, name := range names {
		if column, ok := FindColumn(p.at.Detail, name); !ok {
			p.add(field, fmt.Sprintf("%s has no column %s.", p.at.Detail.Object.Name, name))
		} else if seen[column.Name] {
			p.add(field, fmt.Sprintf("%s is named twice.", column.Name))
		} else {
			seen[column.Name] = true
		}
	}
}

func (p *problems) foreignKey(key ForeignKey) {
	p.optionalName("name", key.Name)
	p.columnList("columns", key.Columns)
	if p.features.Schemas {
		p.name("refSchema", key.RefSchema, "the schema of the table it points to")
	}
	p.name("refTable", key.RefTable, "the table it points to")
	if len(key.RefColumns) != len(key.Columns) {
		p.add("refColumns", fmt.Sprintf("Name as many columns of %s as there are columns in the key (%d).", key.RefTable, len(key.Columns)))
	}
	for _, name := range key.RefColumns {
		p.name("refColumns", name, "each column it points to")
	}
	for field, action := range map[string]string{"onDelete": key.OnDelete, "onUpdate": key.OnUpdate} {
		if action != "" && !slices.Contains(p.features.Actions, action) {
			p.add(field, fmt.Sprintf("Choose one of %s.", strings.Join(p.features.Actions, ", ")))
		}
	}
}

func (p *problems) index(index Index) {
	p.optionalName("name", index.Name)
	if index.Name != "" && FindIndex(p.at.Detail, index.Name) != nil {
		p.add("name", fmt.Sprintf("%s has an index %s already.", p.at.Detail.Object.Name, index.Name))
	}
	var names []string
	for _, column := range index.Columns {
		names = append(names, column.Name)
		if column.Descending && !p.features.Descending {
			p.add("columns", "This engine has no descending index columns.")
		}
	}
	p.columnList("columns", names)
	if len(index.Include) > 0 {
		if !p.features.Include {
			p.add("include", "This engine cannot carry columns in an index.")
		}
		for _, name := range index.Include {
			column, ok := FindColumn(p.at.Detail, name)
			switch {
			case !ok:
				p.add("include", fmt.Sprintf("%s has no column %s.", p.at.Detail.Object.Name, name))
			case slices.ContainsFunc(names, func(key string) bool { return strings.EqualFold(key, column.Name) }):
				p.add("include", fmt.Sprintf("%s is a key column already.", column.Name))
			}
		}
	}
	if index.Filter != "" && !p.features.Filter {
		p.add("filter", "This engine has no filtered indexes.")
	}
	p.expression("filter", index.Filter, false)
}

// typeText checks that a type is written as one: words, with a list of
// numbers or quoted words in brackets. It keeps a type from carrying a
// statement of its own into the plan.
func (p *problems) typeText(field, text string) {
	if strings.TrimSpace(text) == "" {
		p.add(field, "Give the type, such as int or nvarchar(50).")
		return
	}
	if why := TypeProblem(text); why != "" {
		p.add(field, why)
	}
}

// TypeProblem says why a text cannot be a type, or returns "".
func TypeProblem(text string) string {
	depth := 0
	for i := 0; i < len(text); i++ {
		switch character := text[i]; {
		case character == '\'':
			end := strings.IndexByte(text[i+1:], '\'')
			if end < 0 {
				return "A quote in the type is not closed."
			}
			i += end + 1
		case character == '(':
			depth++
		case character == ')':
			depth--
			if depth < 0 {
				return "The brackets in the type do not match."
			}
		case character == ';', character == '-' && strings.HasPrefix(text[i:], "--"), character == '/' && strings.HasPrefix(text[i:], "/*"):
			return "A type is one name, with its size in brackets; it cannot hold a statement or a comment."
		case character < ' ':
			return "A type cannot hold a line break or a tab."
		}
	}
	if depth != 0 {
		return "The brackets in the type do not match."
	}
	first, _ := utf8.DecodeRuneInString(text)
	if !unicode.IsLetter(first) && first != '[' && first != '"' && first != '`' {
		return "A type begins with its name, such as int."
	}
	return ""
}

// expression checks an SQL expression: a default, a check or a filter. It
// must be one expression, so its quotes and brackets must close and it
// cannot end a statement.
func (p *problems) expression(field, text string, required bool) {
	if strings.TrimSpace(text) == "" {
		if required {
			p.add(field, "Write the condition, such as Amount > 0.")
		}
		return
	}
	if why := ExpressionProblem(text); why != "" {
		p.add(field, why)
	}
}

// ExpressionProblem says why a text cannot be one expression, or returns "".
func ExpressionProblem(text string) string {
	depth := 0
	closing := map[byte]byte{'\'': '\'', '"': '"', '[': ']', '`': '`'}
	for i := 0; i < len(text); i++ {
		character := text[i]
		if end, quote := closing[character]; quote {
			j := i + 1
			for ; j < len(text); j++ {
				if text[j] == end {
					if j+1 < len(text) && text[j+1] == end && end != ']' {
						j++ // a doubled quote stands for itself
						continue
					}
					break
				}
			}
			if j >= len(text) {
				return "A quote or a bracket is not closed."
			}
			i = j
			continue
		}
		switch {
		case character == '(':
			depth++
		case character == ')':
			depth--
			if depth < 0 {
				return "The brackets do not match."
			}
		case character == ';':
			return "Write one expression, without a semicolon."
		case strings.HasPrefix(text[i:], "--"), strings.HasPrefix(text[i:], "/*"):
			return "Write the expression without comments."
		case character == '\n' || character == '\r':
			return "Write the expression on one line."
		}
	}
	if depth != 0 {
		return "The brackets do not match."
	}
	return ""
}

// FindColumn finds a column by its name: as written, or else the one column
// whose name differs only in capitals.
func FindColumn(detail *m.ObjectDetail, name string) (*m.Column, bool) {
	if detail == nil || name == "" {
		return nil, false
	}
	var similar []*m.Column
	for i := range detail.Columns {
		column := &detail.Columns[i]
		if column.Name == name {
			return column, true
		}
		if strings.EqualFold(column.Name, name) {
			similar = append(similar, column)
		}
	}
	if len(similar) == 1 {
		return similar[0], true
	}
	return nil, false
}

// PrimaryKey returns the table's primary key, or nil.
func PrimaryKey(detail *m.ObjectDetail) *m.Index {
	for i := range detail.Indexes {
		if detail.Indexes[i].PrimaryKey {
			return &detail.Indexes[i]
		}
	}
	return nil
}

// FindIndex finds an index, also one that backs a key, by its exact name.
func FindIndex(detail *m.ObjectDetail, name string) *m.Index {
	for i := range detail.Indexes {
		if detail.Indexes[i].Name == name && name != "" {
			return &detail.Indexes[i]
		}
	}
	return nil
}

// FindCheck finds a check by its exact name.
func FindCheck(detail *m.ObjectDetail, name string) *m.Check {
	for i := range detail.Checks {
		if detail.Checks[i].Name == name && name != "" {
			return &detail.Checks[i]
		}
	}
	return nil
}

// FindEdge finds a foreign key by its exact name.
func FindEdge(edges []m.Edge, name string) *m.Edge {
	for i := range edges {
		if edges[i].Name == name && name != "" {
			return &edges[i]
		}
	}
	return nil
}

// KeyColumns returns the columns of an index that it is ordered by.
func KeyColumns(index m.Index) []string {
	var names []string
	for _, part := range index.Parts {
		// A prefix of a column orders by less than the column.
		if part.Kind == m.PartColumn && !part.Included && part.PrefixLength == 0 {
			names = append(names, part.Text)
		}
	}
	return names
}

// Uses lists the indexes, foreign keys and checks of the table that use a
// column, as sentences' subjects such as "index IX_Orders_Date".
func Uses(at Current, column string) []string {
	var uses []string
	for _, index := range at.Detail.Indexes {
		for _, part := range index.Parts {
			if part.Kind == m.PartColumn && strings.EqualFold(part.Text, column) {
				uses = append(uses, indexWords(index)+" "+index.Name)
				break
			}
		}
		if index.Filter.State == m.DefPresent && mentions(index.Filter.Text, column) && !slices.Contains(uses, indexWords(index)+" "+index.Name) {
			uses = append(uses, indexWords(index)+" "+index.Name)
		}
	}
	for _, edge := range at.ForeignKeys {
		if slices.ContainsFunc(edge.From.Columns, func(name string) bool { return strings.EqualFold(name, column) }) {
			uses = append(uses, "foreign key "+edge.Name)
		}
	}
	for _, edge := range at.ReferencedBy {
		if slices.ContainsFunc(edge.To.Columns, func(name string) bool { return strings.EqualFold(name, column) }) {
			uses = append(uses, fmt.Sprintf("foreign key %s of %s", edge.Name, edge.From.Name))
		}
	}
	for _, check := range at.Detail.Checks {
		if check.Definition.State == m.DefPresent && mentions(check.Definition.Text, column) {
			uses = append(uses, "check "+check.Name)
		}
	}
	for _, other := range at.Detail.Columns {
		if other.Computed.State == m.DefPresent && !strings.EqualFold(other.Name, column) && mentions(other.Computed.Text, column) {
			uses = append(uses, "computed column "+other.Name)
		}
	}
	return uses
}

func indexWords(index m.Index) string {
	switch {
	case index.PrimaryKey:
		return "primary key"
	case index.UniqueConstraint:
		return "unique constraint"
	}
	return "index"
}

// mentions reports whether an expression seems to name a column. It is a
// guess from the words, made only to warn.
func mentions(expression, column string) bool {
	lower := strings.ToLower(expression)
	name := strings.ToLower(column)
	for at := strings.Index(lower, name); at >= 0; {
		before, after := at-1, at+len(name)
		isWordBefore := before >= 0 && isNamePart(rune(lower[before]))
		isWordAfter := after < len(lower) && isNamePart(rune(lower[after]))
		if !isWordBefore && !isWordAfter {
			return true
		}
		next := strings.Index(lower[at+1:], name)
		if next < 0 {
			break
		}
		at += next + 1
	}
	return false
}

func isNamePart(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// Join lists names for a sentence: "a", "a and b", "a, b and c".
func Join(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
