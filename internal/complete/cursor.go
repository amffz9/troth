package complete

import (
	"strings"

	"troth/internal/sqltext"
)

// expected is what can stand at a place.
type expected int

const (
	nothing          expected = iota // a comment, a string, or a name that is being made up
	statementStart                   // the start of a statement or of a query in brackets
	tableName                        // after FROM, JOIN, INTO, UPDATE
	afterSource                      // after the name of a table
	columnName                       // an expression
	afterValue                       // after an expression
	joinCondition                    // right after ON
	memberName                       // after a name and a dot, in an expression
	insertColumn                     // INSERT INTO t (
	procedureName                    // after EXEC
	databaseName                     // after USE
	typeName                         // CAST(x AS
	columnList                       // right after a * that stands for columns
	somethingUnknown                 // a place that Troth cannot work out
)

var expectedWords = map[expected]string{
	nothing:          "a comment, a text or a new name",
	statementStart:   "the start of a statement",
	tableName:        "the name of a table or view",
	afterSource:      "the text after a table name",
	columnName:       "a column or an expression",
	afterValue:       "an operator or a keyword",
	joinCondition:    "a join condition",
	memberName:       "a column of one table",
	insertColumn:     "a column to insert into",
	procedureName:    "the name of a procedure",
	databaseName:     "the name of a database",
	typeName:         "a data type",
	columnList:       "the columns that * stands for",
	somethingUnknown: "a place Troth cannot work out",
}

func (e expected) words() string { return expectedWords[e] }

// place is the cursor's place in a text.
type place struct {
	expects  expected
	typed    string // what is typed of the name so far
	from, to int    // the name that a suggestion replaces, in bytes
	// path holds the names before it, each followed by a dot: Audit, dbo. A
	// name left out, as in Audit..Customers, is empty.
	path    []string
	reading *sqltext.Reading // the statement; nil at the start of one
	state   sqltext.State    // right before the name
	last    sqltext.Token    // the token before the name
}

// find works out what can stand at a byte position of a text.
func find(d *sqltext.Dialect, text string, at int) place {
	here := place{from: at, to: at}
	for _, token := range d.Tokens(text) {
		if touches := token.Start < at && at <= token.End; !touches {
			continue
		}
		switch token.Kind {
		case sqltext.Comment, sqltext.String:
			isLineComment := strings.HasPrefix(token.Text, "--")
			if at < token.End || token.Open || isLineComment {
				return here // expects nothing
			}
		case sqltext.Variable, sqltext.Number:
			return here
		case sqltext.Word, sqltext.Quoted:
			here.from, here.to = token.Start, token.End
			here.typed = strings.TrimLeft(text[token.Start:at], "[\"`")
		}
	}
	statement, found := statementAt(d, text, here.from)
	if !found {
		here.expects = statementStart
		return here
	}
	here.reading = sqltext.Read(statement)
	here.settle()
	here.takeStar(at)
	return here
}

// takeStar turns the place right after a * that stands for columns into the
// place of that *, together with the table before its dot: what is offered
// there is written in its stead.
func (p *place) takeStar(at int) {
	tokens := p.reading.Tokens
	star := -1
	for i, token := range tokens {
		if token.IsOp("*") && token.End == at {
			star = i
		}
	}
	if star < 0 || p.from != at || p.reading.States[star].Clause != sqltext.ClauseSelect {
		return
	}
	first := star // the first token of table.*
	for first >= 2 && tokens[first-1].IsOp(".") && tokens[first-2].IsName() {
		first -= 2
	}
	if !beginsListItem(tokens[:first]) {
		return
	}
	p.expects = columnList
	p.path = pathBefore(tokens[:star])
	p.from, p.to = tokens[first].Start, tokens[star].End
}

// beginsListItem reports whether what follows these tokens begins an item of
// a SELECT list, where a * means all columns and not "times": right after
// SELECT or a comma, with nothing between but DISTINCT, ALL and TOP.
func beginsListItem(before []sqltext.Token) bool {
	depth := 0
	for i := len(before) - 1; i >= 0; i-- {
		token := before[i]
		switch {
		case token.IsOp(")"):
			depth++
		case token.IsOp("("):
			if depth--; depth < 0 {
				return false // in brackets, as in COUNT(*)
			}
		case depth == 0 && token.IsOp(","):
			return i == len(before)-1
		case depth == 0 && token.Is("SELECT"):
			return len(afterTop(before[i+1:])) == 0
		}
	}
	return false
}

// afterTop returns what follows DISTINCT or ALL and TOP with its number at the
// start of a SELECT list.
func afterTop(list []sqltext.Token) []sqltext.Token {
	if len(list) > 0 && list[0].Is("DISTINCT", "ALL") {
		list = list[1:]
	}
	if len(list) == 0 || !list[0].Is("TOP") {
		return list
	}
	list = list[1:]
	switch {
	case len(list) > 0 && list[0].Kind == sqltext.Number:
		list = list[1:]
	case len(list) > 0 && list[0].IsOp("("):
		closing := 1
		for closing < len(list) && !list[closing].IsOp(")") {
			closing++
		}
		list = list[min(closing+1, len(list)):]
	}
	if len(list) > 0 && list[0].Is("PERCENT") {
		list = list[1:]
	}
	if len(list) > 1 && list[0].Is("WITH") && list[1].Is("TIES") {
		list = list[2:]
	}
	return list
}

// statementAt returns the statement that a name at from belongs to. There is
// none at the start of a batch and after a semicolon.
func statementAt(d *sqltext.Dialect, text string, from int) (sqltext.Statement, bool) {
	var found sqltext.Statement
	for _, batch := range d.Batches(text) {
		if from < batch.Start || from > batch.End {
			continue
		}
		for _, statement := range batch.Statements {
			if statement.Start < from {
				found = statement
			}
		}
	}
	if len(found.Tokens) == 0 {
		return found, false
	}
	last := found.Tokens[len(found.Tokens)-1]
	hasEnded := last.End <= from && strings.Contains(text[last.End:from], ";")
	return found, !hasEnded
}

// databaseOfUse returns the database of the last USE before a place, or "" if
// there is none or it is the tab's own.
func databaseOfUse(d *sqltext.Dialect, text string, before int, own string) string {
	if !d.CanMove {
		return "" // the session stays in its database
	}
	name := ""
	for _, batch := range d.Batches(text) {
		for _, statement := range batch.Statements {
			if statement.First == "USE" && len(statement.Tokens) > 1 && statement.Tokens[1].End < before {
				name = statement.Tokens[1].Name
			}
		}
	}
	if same(name, own) {
		return ""
	}
	return name
}

// settle finds what the tokens before the name allow.
func (p *place) settle() {
	tokens := p.reading.Tokens
	before := -1
	for i, token := range tokens {
		if token.End <= p.from {
			before = i
		}
	}
	if before < 0 {
		p.expects = statementStart
		return
	}
	p.last, p.state = tokens[before], p.reading.States[before]
	p.path = pathBefore(tokens[:before+1])
	p.expects = p.kind()
}

// pathBefore reads the names at the end of tokens that are each followed by a
// dot.
func pathBefore(tokens []sqltext.Token) []string {
	var path []string
	for i := len(tokens) - 1; i > 0 && tokens[i].IsOp("."); {
		switch {
		case tokens[i-1].IsName():
			path = append([]string{tokens[i-1].Name}, path...)
			i -= 2
		case tokens[i-1].IsOp("."):
			path = append([]string{""}, path...)
			i--
		default:
			return path
		}
	}
	return path
}

func (p *place) kind() expected {
	clause := p.state.Clause
	switch {
	case p.state.NewName:
		return nothing
	case p.state.TypeName:
		return typeName
	case p.reading.Unbalanced || clause == sqltext.ClauseOther || clause == sqltext.ClauseValues:
		return somethingUnknown
	case p.state.ColumnList:
		return insertColumn
	case p.state.WantsSource:
		return tableName
	case clause == sqltext.ClauseExec:
		return procedureName
	case clause == sqltext.ClauseUse:
		return databaseName
	case len(p.path) > 0:
		return memberName
	case p.last.IsOp("."):
		return somethingUnknown
	case clause == sqltext.ClauseFrom:
		return afterSource
	case clause == sqltext.ClauseStart:
		if p.last.IsOp("(") || p.last.Is("BEGIN", "ELSE", "AS") {
			return statementStart
		}
		return somethingUnknown
	case p.last.Is("ON"):
		return joinCondition
	case endsValue(p.last):
		return afterValue
	}
	return columnName
}

// endsValue reports a token after which an operator or a keyword follows, and
// not another name.
func endsValue(token sqltext.Token) bool {
	switch token.Kind {
	case sqltext.Number, sqltext.String, sqltext.Variable:
		return true
	}
	return token.IsName() || token.IsOp(")") || token.IsOp("*") || token.Is("NULL", "END")
}
