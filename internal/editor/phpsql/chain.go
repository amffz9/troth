package phpsql

import "strings"

// A chain is operands joined by the "." operator. An operand is a string, or
// anything else: a variable, a call, a constant, a parenthesised expression.
// The walks below only follow brackets and member access; they decide nothing
// about what an operand is worth.

var notCallee = map[string]bool{"return": true, "echo": true, "print": true, "if": true, "elseif": true,
	"while": true, "for": true, "foreach": true, "switch": true, "and": true, "or": true, "xor": true,
	"case": true, "else": true, "throw": true, "yield": true, "as": true, "use": true, "catch": true}

var castTypes = map[string]bool{"string": true, "int": true, "integer": true, "float": true,
	"double": true, "bool": true, "boolean": true, "array": true, "object": true}

// callee reports whether the token at k is something an opening bracket after
// it would call or index.
func (p *lexed) callee(k int) bool {
	t := p.at(k)
	switch t.kind {
	case tkVar:
		return true
	case tkIdent:
		return !notCallee[strings.ToLower(t.text)]
	case tkOp:
		return t.text == ")" || t.text == "]"
	}
	return false
}

// operandStart walks back from the last token of an operand to its first.
func (p *lexed) operandStart(j int) int {
	for {
		t := p.at(j)
		switch {
		case t.kind == tkOp && (t.text == ")" || t.text == "]"):
			o := p.match[j]
			if o < 0 {
				return j
			}
			if p.callee(o - 1) {
				j = o - 1
				continue
			}
			return o
		case t.kind == tkString || t.kind == tkVar || t.kind == tkIdent || t.kind == tkNumber || t.kind == tkOther:
			if j >= 2 && p.isOp(j-1, "->", "?->", "::") {
				j -= 2
				continue
			}
			if t.kind == tkIdent && p.at(j-1).kind == tkIdent && strings.EqualFold(p.at(j-1).text, "new") {
				return j - 1
			}
			return j
		}
		return j
	}
}

// chainStart walks back from the last token of an operand over "." to the
// first token of the chain.
func (p *lexed) chainStart(last int) int {
	st := p.operandStart(last)
	for st >= 2 && p.isOp(st-1, ".") {
		st = p.operandStart(st - 2)
	}
	return st
}

// operandEnd walks forward from the first token of an operand to its last, or
// returns -1 when the tokens are not an operand.
func (p *lexed) operandEnd(i int) int {
	for p.isOp(i, "!", "-", "+", "@", "&", "~") {
		i++
	}
	if p.isOp(i, "(") && p.at(i+1).kind == tkIdent && castTypes[strings.ToLower(p.at(i+1).text)] && p.isOp(i+2, ")") {
		i += 3
	}
	t := p.at(i)
	e := i
	switch {
	case t.kind == tkString || t.kind == tkVar || t.kind == tkNumber || t.kind == tkOther:
	case t.kind == tkIdent:
		switch strings.ToLower(t.text) {
		case "new":
			if p.at(i+1).kind == tkIdent {
				e = i + 1
			}
		case "function":
			if e = p.closureEnd(i); e < 0 {
				return -1
			}
		case "match":
			if p.isOp(i+1, "(") && p.match[i+1] > 0 {
				e = p.match[i+1]
				if p.isOp(e+1, "{") && p.match[e+1] > 0 {
					e = p.match[e+1]
				}
			}
		}
	case t.kind == tkOp && (t.text == "(" || t.text == "["):
		if p.match[i] < 0 {
			return -1
		}
		e = p.match[i]
	default:
		return -1
	}
	for {
		switch {
		case p.isOp(e+1, "(", "[") && p.match[e+1] > 0:
			e = p.match[e+1]
		case p.isOp(e+1, "->", "?->", "::") && (p.at(e+2).kind == tkIdent || p.at(e+2).kind == tkVar):
			e += 2
		default:
			return e
		}
	}
}

// closureEnd finds the closing brace of "function (...) use (...) { ... }".
func (p *lexed) closureEnd(i int) int {
	j := i + 1
	if p.isOp(j, "&") {
		j++
	}
	if !p.isOp(j, "(") || p.match[j] < 0 {
		return -1
	}
	j = p.match[j] + 1
	if p.at(j).kind == tkIdent && strings.EqualFold(p.at(j).text, "use") && p.isOp(j+1, "(") && p.match[j+1] > 0 {
		j = p.match[j+1] + 1
	}
	for k := 0; k < 6 && j < len(p.toks); k, j = k+1, j+1 {
		if p.isOp(j, "{") {
			return p.match[j]
		}
	}
	return -1
}

type span struct{ first, last int }

// operands reads the chain that starts at the token start. ok is false when
// an operand after a "." could not be read; the chain then ends before it.
func (p *lexed) operands(start int) (spans []span, end int, ok bool) {
	for i := start; ; {
		e := p.operandEnd(i)
		if e < 0 {
			if len(spans) == 0 {
				return nil, start - 1, false
			}
			return spans, spans[len(spans)-1].last, false
		}
		spans = append(spans, span{i, e})
		if !p.isOp(e+1, ".") {
			return spans, e, true
		}
		i = e + 2
	}
}

// clean reports whether the chain stands alone as a value: not one arm of a
// ternary, not part of a larger expression.
func (p *lexed) clean(start, end int) bool {
	if p.isOp(start-1, "?", ":", "??", ".", ".=") {
		return false
	}
	n := p.at(end + 1)
	switch {
	case n.kind == 0 || n.kind == tkBreak:
		return true
	case n.kind == tkOp:
		switch n.text {
		case ";", ",", ")", "]", "}", "=>":
			return true
		}
	}
	return false
}
