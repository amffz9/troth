package hostsql

// Straight-line appends: "$sql = '...'; $sql .= '...';", or with "+=". Statements join only
// when they follow each other directly, at the same level, and each one is
// nothing but the assignment. Anything else between them (a branch, a loop, a
// function, another statement) ends the join, and then only what is certain is
// used.

type stmt struct {
	name       string
	add        bool // adds to the variable rather than setting it
	first      int  // the variable
	start, end int  // the chain on the right
}

// assignment recognises "$name = chain;" and "$name .= chain;" when it starts a
// statement and the chain is all it holds. In the other languages a type may
// stand before the name, or after it and a colon.
func (p *lexed) assignment(start, end int) (stmt, bool) {
	adds := p.isOp(start-1, p.lang.appendTo)
	if !adds && !p.isOp(start-1, "=", ":=") {
		return stmt{}, false
	}
	v := start - 2
	if p.lang != PHP && !adds && p.isOp(v-1, ":") {
		v -= 2 // name: Type = ...
	}
	if p.at(v).kind != p.lang.variable || !p.startsStatement(v, adds) || !p.endsStatement(end+1) {
		return stmt{}, false
	}
	return stmt{name: p.at(v).text, add: adds, first: v, start: start, end: end}, true
}

// startsStatement reports whether the variable at v is where its statement
// begins, apart from words that declare it.
func (p *lexed) startsStatement(v int, adds bool) bool {
	if v == 0 || p.at(v-1).kind == tkBreak || p.isOp(v-1, ";", "{", "}") {
		return true
	}
	if p.lang == PHP {
		return false
	}
	if adds {
		return p.at(v).first
	}
	return !p.isMember(v-1) && !p.isOp(v-1, ",", "(")
}

// endsStatement reports whether a statement is over before the token at n.
func (p *lexed) endsStatement(n int) bool {
	t := p.at(n)
	if t.kind == 0 || t.kind == tkBreak || p.isOp(n, ";") {
		return true
	}
	return p.lang.lineEnds && (t.first || p.isOp(n, "}"))
}

// statementBefore returns the last token of the statement that ends right
// before the token at k.
func (p *lexed) statementBefore(k int) (int, bool) {
	if p.isOp(k-1, ";") {
		return k - 2, k >= 2
	}
	return k - 1, k >= 1 && p.lang.lineEnds && p.at(k).first
}

// statementAfter returns the first token after a statement that ends at end.
func (p *lexed) statementAfter(end int) (int, bool) {
	if p.isOp(end+1, ";") {
		return end + 2, true
	}
	return end + 1, p.lang.lineEnds && p.at(end+1).first
}

// group gathers the statements around cur that build the same variable. It
// reports false for complete when the value may also be changed elsewhere.
func (p *lexed) group(cur stmt) (stmts []stmt, complete bool) {
	stmts, complete = []stmt{cur}, true
	for first := cur; first.add; {
		last, ok := p.statementBefore(first.first)
		if !ok {
			complete = false
			break
		}
		prev, ok := p.assignment(p.chainStart(last), last)
		if !ok || prev.name != cur.name {
			complete = false
			break
		}
		stmts = append([]stmt{prev}, stmts...)
		first = prev
	}
	last := cur
	for {
		v, ok := p.statementAfter(last.end)
		if !ok || p.at(v).kind != p.lang.variable || p.at(v).text != cur.name || !p.isOp(v+1, p.lang.appendTo) {
			break
		}
		_, end, _ := p.operands(v + 2)
		next, ok := p.assignment(v+2, end)
		if !ok {
			break
		}
		stmts = append(stmts, next)
		last = next
	}
	if p.appendsLater(last.end+1, cur.name) {
		complete = false
	}
	return stmts, complete
}

// maxLookAhead limits how far appendsLater reads, in tokens.
const maxLookAhead = 5000

// appendsLater reports whether the rest of the block adds to the variable in
// a way the join did not cover, such as inside an if.
func (p *lexed) appendsLater(from int, name string) bool {
	depth := 0
	for k := from; k < min(len(p.toks), from+maxLookAhead); k++ {
		switch t := p.toks[k]; {
		case t.kind == tkOp && t.text == "{":
			depth++
		case t.kind == tkOp && t.text == "}":
			if depth--; depth < 0 {
				return false
			}
		case t.kind == p.lang.variable && t.text == name:
			if p.isOp(k+1, p.lang.appendTo) {
				return true
			}
			if p.isOp(k+1, "=", ":=") {
				return false
			}
		}
	}
	return false
}
