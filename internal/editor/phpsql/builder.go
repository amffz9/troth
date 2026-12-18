package phpsql

import "strings"

// BuilderKind says what a query builder method takes.
type BuilderKind int

const (
	BuilderTable     BuilderKind = iota + 1 // a table, such as ->table('Orders o')
	BuilderColumns                          // a column list
	BuilderCondition                        // a condition such as ->where('o.Id = ?')
	BuilderRaw                              // free SQL
)

// Builder configures one method of a query builder. Only configured methods
// are believed to take SQL; a method named "query" is nothing special.
type Builder struct {
	Method      string
	SQLArgument int // zero-based
	Kind        BuilderKind
}

// Table is a table named in the table argument of a builder call.
type Table struct {
	Name  []string // Billing.dbo.Orders is {"Billing", "dbo", "Orders"}
	Alias string
}

// BuilderContext describes a string that is an argument of a configured call.
type BuilderContext struct {
	Method   string
	Kind     BuilderKind
	Fragment Fragment
	// Tables are the tables that the same method chain names with literal
	// text, in order, apart from the call the cursor is in.
	Tables []Table
	// Complete is false when a table argument of the chain could not be read
	// with certainty, so the list may be missing a table.
	Complete bool
}

// BuilderAt reports the builder call whose SQL argument holds offset, and the
// tables the same chain has established, such as
// $qb->table('Billing.dbo.Orders o')->where('o.Id = ?').
func BuilderAt(source string, offset int, builders []Builder) (BuilderContext, bool) {
	if offset < 0 || offset > len(source) {
		return BuilderContext{}, false
	}
	p := lex(source)
	s := p.stringAt(offset)
	if s < 0 {
		return BuilderContext{}, false
	}
	open, arg := p.enclosingCall(s)
	if open < 1 || p.at(open-1).kind != tkIdent || !p.isOp(open-2, "->", "?->", "::") {
		return BuilderContext{}, false
	}
	b, ok := findBuilder(builders, p.at(open-1).text, arg)
	if !ok {
		return BuilderContext{}, false
	}
	ctx := BuilderContext{Method: b.Method, Kind: b.Kind, Fragment: p.fragment(s, offset), Complete: true}

	for _, c := range p.chainCalls(open) {
		if c.open == open || c.close < 0 {
			continue
		}
		tb, ok := findBuilder(builders, p.at(c.name).text, -1)
		if !ok || tb.Kind != BuilderTable {
			continue
		}
		t, ok := p.tableArg(c, tb.SQLArgument)
		if !ok {
			ctx.Complete = false
			continue
		}
		ctx.Tables = append(ctx.Tables, t)
	}
	return ctx, true
}

// findBuilder looks a method up by name, ignoring case as PHP does. An
// argument of -1 matches any.
func findBuilder(builders []Builder, method string, arg int) (Builder, bool) {
	for _, b := range builders {
		if strings.EqualFold(b.Method, method) && (arg < 0 || b.SQLArgument == arg) {
			return b, true
		}
	}
	return Builder{}, false
}

// enclosingCall finds the "(" of the call that has the token s as (part of)
// one of its arguments, and the number of that argument. It gives -1 when s
// stands in an array, a block or on its own.
func (p *lexed) enclosingCall(s int) (open, arg int) {
	for k := s - 1; k >= 0; k-- {
		t := p.toks[k]
		switch {
		case t.kind == tkBreak:
			return -1, 0
		case t.kind != tkOp:
		case t.text == ")" || t.text == "]" || t.text == "}":
			if p.match[k] < 0 {
				return -1, 0
			}
			k = p.match[k]
		case t.text == "(":
			return k, arg
		case t.text == "[" || t.text == "{" || t.text == ";":
			return -1, 0
		case t.text == ",":
			arg++
		}
	}
	return -1, 0
}

type call struct{ name, open, close int }

// chainCalls lists the calls of the method chain that holds the call opened at
// open, in order, from the first ->name( to the last.
func (p *lexed) chainCalls(open int) []call {
	cur := call{name: open - 1, open: open, close: p.match[open]}
	calls := []call{cur}
	for c := cur; p.isOp(c.name-1, "->", "?->", "::") && p.isOp(c.name-2, ")"); {
		o := p.match[c.name-2]
		if o < 1 || p.at(o-1).kind != tkIdent {
			break
		}
		c = call{name: o - 1, open: o, close: c.name - 2}
		calls = append([]call{c}, calls...)
	}
	for c := cur; c.close >= 0; {
		a := c.close + 1
		if !p.isOp(a, "->", "?->") || p.at(a+1).kind != tkIdent || !p.isOp(a+2, "(") || p.match[a+2] < 0 {
			break
		}
		c = call{name: a + 1, open: a + 2, close: p.match[a+2]}
		calls = append(calls, c)
	}
	return calls
}

// tableArg reads the table named by one argument of a call, when that argument
// is nothing but literal text.
func (p *lexed) tableArg(c call, n int) (Table, bool) {
	first, last, arg := c.open+1, c.close-1, 0
	for k := c.open + 1; k < c.close; k++ {
		t := p.toks[k]
		switch {
		case t.kind != tkOp:
		case t.text == "(" || t.text == "[" || t.text == "{":
			if p.match[k] < 0 {
				return Table{}, false
			}
			k = p.match[k]
		case t.text == ",":
			if arg == n {
				last = k - 1
			}
			arg++
			if arg == n {
				first = k + 1
			}
		}
	}
	if arg < n || last < first {
		return Table{}, false
	}
	spans, end, ok := p.operands(first)
	if !ok || end != last {
		return Table{}, false
	}
	for _, sp := range spans {
		if sp.first == sp.last && p.toks[sp.first].kind == tkString {
			f := p.fragment(sp.first, p.toks[sp.first].lit.from)
			if !f.Complete || len(f.Holes) > 0 {
				return Table{}, false
			}
			return parseTable(f.SQL)
		}
	}
	return Table{}, false
}

// parseTable reads "Billing.dbo.Orders o" or "Orders AS o". Anything else, such
// as a subquery or a list, is not a table that can be relied on.
func parseTable(sql string) (Table, bool) {
	toks := significant(sqlScan(sql))
	var t Table
	i := 0
	for {
		if i >= len(toks) || !isName(toks[i]) {
			return Table{}, false
		}
		t.Name = append(t.Name, unquote(toks[i]))
		i++
		if i < len(toks) && isOp(toks[i], ".") {
			i++
			continue
		}
		break
	}
	if i < len(toks) && toks[i].is("AS") {
		i++
		if i >= len(toks) {
			return Table{}, false
		}
	}
	if i < len(toks) {
		if !isName(toks[i]) {
			return Table{}, false
		}
		t.Alias = unquote(toks[i])
		i++
	}
	return t, i == len(toks)
}

func unquote(t sqlTok) string {
	if t.kind != sqQuoted || len(t.text) < 2 {
		return t.text
	}
	return t.text[1 : len(t.text)-1]
}
