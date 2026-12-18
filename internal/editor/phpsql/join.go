package phpsql

// Straight-line appends: "$sql = '...'; $sql .= '...';". Statements join only
// when they follow each other directly, at the same level, and each one is
// nothing but the assignment. Anything else between them (a branch, a loop, a
// function, another statement) ends the join, and then only what is certain is
// used.

type stmt struct {
	name       string
	add        bool // ".=" rather than "="
	start, end int  // the chain on the right
}

// assignment recognises "$name = chain;" and "$name .= chain;" when it starts a
// statement and the chain is all it holds.
func (p *lexed) assignment(start, end int) (stmt, bool) {
	op, v := p.at(start-1), p.at(start-2)
	if op.kind != tkOp || (op.text != "=" && op.text != ".=") || v.kind != tkVar {
		return stmt{}, false
	}
	if start >= 3 {
		if b := p.at(start - 3); !(b.kind == tkBreak || p.isOp(start-3, ";", "{", "}")) {
			return stmt{}, false
		}
	}
	if n := p.at(end + 1); !(n.kind == 0 || n.kind == tkBreak || p.isOp(end+1, ";")) {
		return stmt{}, false
	}
	return stmt{name: v.text, add: op.text == ".=", start: start, end: end}, true
}

// group gathers the statements around cur that build the same variable. It
// reports false for complete when the value may also be changed elsewhere.
func (p *lexed) group(cur stmt) (stmts []stmt, complete bool) {
	stmts, complete = []stmt{cur}, true
	for first := cur; first.add; {
		semi := first.start - 3
		if !p.isOp(semi, ";") || semi < 1 {
			complete = false
			break
		}
		prev, ok := p.assignment(p.chainStart(semi-1), semi-1)
		if !ok || prev.name != cur.name {
			complete = false
			break
		}
		stmts = append([]stmt{prev}, stmts...)
		first = prev
	}
	last := cur
	for {
		semi := last.end + 1
		if !p.isOp(semi, ";") || p.at(semi+1).kind != tkVar || p.at(semi+1).text != cur.name || !p.isOp(semi+2, ".=") {
			break
		}
		_, end, _ := p.operands(semi + 3)
		next, ok := p.assignment(semi+3, end)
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

// appendsLater reports whether the rest of the block adds to the variable in
// a way the join did not cover, such as inside an if.
func (p *lexed) appendsLater(from int, name string) bool {
	depth := 0
	for k := from; k < len(p.toks); k++ {
		switch t := p.toks[k]; {
		case t.kind == tkOp && t.text == "{":
			depth++
		case t.kind == tkOp && t.text == "}":
			if depth--; depth < 0 {
				return false
			}
		case t.kind == tkVar && t.text == name:
			if p.isOp(k+1, ".=") {
				return true
			}
			if p.isOp(k+1, "=") {
				return false
			}
		}
	}
	return false
}
