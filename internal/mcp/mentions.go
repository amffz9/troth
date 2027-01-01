package mcp

import (
	"slices"
	"strings"

	"troth/internal/sqltext"

	m "troth/internal/model"
)

// Where the text of a definition names an object, or a column of it. The text
// is read as the names, signs and literals of its engine's SQL, so a name in a
// comment or a text literal is not found. What a name stands for is not worked
// out: this is a match by name.

// mentioned is the object looked for in definitions.
type mentioned struct {
	object  m.Object
	column  string // also looked for, or ""
	dialect *sqltext.Dialect
	// databases are the names its own database goes by in a text.
	databases []string
}

func newMentioned(o m.Object, column string, e *entry) mentioned {
	engine := engineOf(e.held.Engine)
	databases := []string{e.held.Name}
	if engine == m.EngineSQLite {
		databases = append(databases, "main")
	}
	return mentioned{object: o, column: column, dialect: sqltext.DialectOf(engine), databases: databases}
}

// linesIn returns the lines, from 1, of a definition that name the object. With
// a column they are the lines that name the column, in a definition that names
// the object too. definer is the object the text defines.
func (t mentioned) linesIn(text string, definer m.Object) []int {
	var objectAt, columnAt []int
	// The text begins with the name of what it defines: not a use, when that
	// is an overload or has the name looked for in another schema.
	ownName := strings.EqualFold(definer.Name, t.object.Name)
	for _, name := range namesIn(codeOf(t.dialect, text)) {
		if ownName && strings.EqualFold(name.last().Name, definer.Name) {
			ownName = false
			continue
		}
		if at, ok := t.objectNamedBy(name); ok {
			objectAt = append(objectAt, at)
		}
		if t.column != "" && namesColumn(name, t.column) {
			columnAt = append(columnAt, name.last().Start)
		}
	}
	switch {
	case t.column == "":
		return linesOf(text, objectAt)
	case len(objectAt) == 0:
		return nil
	}
	return linesOf(text, columnAt)
}

// objectNamedBy reports whether a name in a text can mean the object, and the
// place of the part that does.
func (t mentioned) objectNamedBy(name nameInText) (at int, ok bool) {
	for i, part := range name.parts {
		if !strings.EqualFold(part.Name, t.object.Name) || !t.canStandBehind(name.parts[:i]) {
			continue
		}
		isLast := i == len(name.parts)-1
		switch t.object.Key.Class {
		case m.ClassFunction:
			ok = isLast && name.called // without arguments it is a column or an alias
		case m.ClassProcedure:
			ok = isLast
		default:
			ok = !name.isNewAlias()
		}
		if ok {
			return part.Start, true
		}
	}
	return 0, false
}

// canStandBehind reports whether the parts written before the object's name
// lead to it: none, its schema, or its database and schema. Anything else is
// another schema, another database or the alias of a table.
func (t mentioned) canStandBehind(before []sqltext.Token) bool {
	isDatabase := func(part sqltext.Token) bool {
		return slices.ContainsFunc(t.databases, func(name string) bool { return strings.EqualFold(name, part.Name) })
	}
	if len(before) == 0 {
		return true
	}
	nearest := before[len(before)-1]
	if t.object.Schema == "" { // an engine without schemas
		return len(before) == 1 && isDatabase(nearest)
	}
	switch len(before) {
	case 1:
		return strings.EqualFold(nearest.Name, t.object.Schema)
	case 2: // Database..Table leaves the schema out
		return isDatabase(before[0]) && (nearest.Name == "" || strings.EqualFold(nearest.Name, t.object.Schema))
	}
	return false
}

func namesColumn(name nameInText, column string) bool {
	return strings.EqualFold(name.last().Name, column) && !name.called && !name.isNewAlias()
}

// nameInText is a name of one or more parts, such as dbo.Orders.Id. A part
// left out, as the schema in Billing..Orders, has no text.
type nameInText struct {
	parts   []sqltext.Token
	afterAs bool
	called  bool // a bracket follows
}

func (n nameInText) last() sqltext.Token { return n.parts[len(n.parts)-1] }

// isNewAlias reports a name that somebody makes up here: SELECT x AS Total.
func (n nameInText) isNewAlias() bool { return n.afterAs && len(n.parts) == 1 }

// namesIn finds the names in the tokens of a text.
func namesIn(tokens []sqltext.Token) []nameInText {
	isDot := func(i int) bool { return i < len(tokens) && tokens[i].IsOp(".") }
	isPart := func(i int) bool {
		return i < len(tokens) && (tokens[i].Kind == sqltext.Word || tokens[i].Kind == sqltext.Quoted)
	}
	var names []nameInText
	for i := 0; i < len(tokens); i++ {
		if !isPart(i) || (tokens[i].IsKeyword() && !isDot(i+1)) {
			continue
		}
		name := nameInText{parts: []sqltext.Token{tokens[i]}, afterAs: i > 0 && tokens[i-1].Is("AS")}
		for isDot(i + 1) {
			i++
			var part sqltext.Token // nothing, as in Billing..Orders and o.*
			if isPart(i + 1) {
				i++
				part = tokens[i] // behind a dot a keyword is a name too
			}
			name.parts = append(name.parts, part)
		}
		name.called = i+1 < len(tokens) && tokens[i+1].IsOp("(")
		names = append(names, name)
	}
	return names
}

// codeOf splits a definition into tokens without its comments. PostgreSQL
// gives the body of a routine as a text in dollar quotes: that body is read as
// code, and a text within it stays a text.
func codeOf(d *sqltext.Dialect, text string) []sqltext.Token {
	var code []sqltext.Token
	for _, token := range sqltext.Code(d.Tokens(text)) {
		if token.Kind != sqltext.String || !strings.HasPrefix(token.Text, "$") {
			code = append(code, token)
			continue
		}
		openingQuote := strings.IndexByte(token.Text[1:], '$') + 2
		for _, inner := range sqltext.Code(d.Tokens(token.Name)) {
			inner.Start += token.Start + openingQuote
			inner.End += token.Start + openingQuote
			code = append(code, inner)
		}
	}
	return code
}

// linesOf turns places in a text, in order, into line numbers without repeats.
func linesOf(text string, places []int) []int {
	var lines []int
	line, counted := 1, 0
	for _, at := range places {
		line += strings.Count(text[counted:at], "\n")
		counted = at
		if len(lines) == 0 || lines[len(lines)-1] != line {
			lines = append(lines, line)
		}
	}
	return lines
}
