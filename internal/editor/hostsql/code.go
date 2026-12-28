package hostsql

import "strings"

// syntax says how a language other than PHP is cut into tokens.
type syntax struct {
	lineComment    string // "//" or "#"
	blockComments  bool   // /* ... */
	nestedComments bool   // a comment inside a comment (Kotlin)
	directives     bool   // a line starting with # is not code (C#)
	chars          bool   // 'c' is one character, not a string
	regexes        bool   // /.../ may be a pattern (JavaScript)

	// open recognises the start of a string at i: how it is quoted and
	// where its text begins.
	open func(src string, i int) (q *quote, body int, ok bool)

	percentHoles bool // %s and the like stand for a value put in later
	braceHoles   bool // {0} and {name} do
}

// scan cuts a source into tokens. Comments are left out.
func (s *syntax) scan(l *lexer) {
	src := l.src
	for i := 0; i < len(src); {
		c := src[i]
		if isSpace(c) {
			i++
			continue
		}
		if s.directives && c == '#' && l.startsLine(i) {
			i = endOfLine(src, i)
			continue
		}
		if strings.HasPrefix(src[i:], s.lineComment) {
			i = endOfLine(src, i)
			continue
		}
		if s.blockComments && strings.HasPrefix(src[i:], "/*") {
			i = s.commentEnd(src, i)
			continue
		}
		if q, body, ok := s.open(src, i); ok {
			parts, end, closed := s.body(src, body, len(src), q, 0)
			lit := &literal{quote: q, start: i, from: body, to: end, open: !closed, parts: parts}
			if closed {
				end += len(q.close)
			}
			l.add(token{kind: tkString, start: i, end: end, lit: lit})
			i = end
			continue
		}
		switch {
		case c == '\'' && s.chars:
			end := charEnd(src, i)
			l.add(token{kind: tkOther, start: i, end: end})
			i = end
		case c == '/' && s.regexes && l.patternMayStart():
			if end := patternEnd(src, i); end > 0 {
				l.add(token{kind: tkOther, start: i, end: end})
				i = end
			} else {
				i = l.op(i, codeOps)
			}
		case c == '`': // a Kotlin name in backticks
			end := i + 1
			for end < len(src) && src[end] != '`' && src[end] != '\n' {
				end++
			}
			end = min(end+1, len(src))
			l.add(token{kind: tkIdent, start: i, end: end, text: src[i:end]})
			i = end
		case nameStart(c) || c == '$':
			end := i + 1
			for end < len(src) && (namePart(src[end]) || src[end] == '$') {
				end++
			}
			l.add(token{kind: tkIdent, start: i, end: end, text: src[i:end]})
			i = end
		case isDigit(c):
			i = l.number(i)
		default:
			i = l.op(i, codeOps)
		}
	}
}

// codeOps are the operators of more than one character, longest first.
var codeOps = []string{"===", "!==", "**=", "...", "<<=", ">>=", "??=", "&&=", "||=",
	"==", "!=", "<=", ">=", "&&", "||", "++", "--", "+=", "-=", "*=", "/=", "%=", "|=", "&=", "^=",
	"->", "=>", "::", "?.", "??", "?:", ":=", "<-", "<<", "**"}

func endOfLine(src string, i int) int {
	if n := strings.IndexByte(src[i:], '\n'); n >= 0 {
		return i + n
	}
	return len(src)
}

func (s *syntax) commentEnd(src string, i int) int {
	depth := 0
	for i < len(src) {
		switch {
		case strings.HasPrefix(src[i:], "/*") && (depth == 0 || s.nestedComments):
			depth++
			i += 2
		case strings.HasPrefix(src[i:], "*/"):
			depth--
			i += 2
			if depth == 0 {
				return i
			}
		default:
			i++
		}
	}
	return i
}

// charEnd reads 'c' or '\n'. A quote that closes nothing on its line, such
// as a Kotlin label or a mistake, is one character long.
func charEnd(src string, i int) int {
	for k := i + 1; k < len(src) && src[k] != '\n'; k++ {
		switch src[k] {
		case '\\':
			k++
		case '\'':
			return k + 1
		}
	}
	return i + 1
}

// patternMayStart reports whether a "/" here starts a pattern rather than
// dividing: after a value it divides.
func (l *lexer) patternMayStart() bool {
	if len(l.toks) == 0 {
		return true
	}
	switch t := l.toks[len(l.toks)-1]; t.kind {
	case tkIdent:
		return notCallee[strings.ToLower(t.text)]
	case tkOp:
		return t.text != ")" && t.text != "]" && t.text != "}"
	}
	return false
}

// patternEnd reads /.../flags on one line, or returns -1.
func patternEnd(src string, i int) int {
	inClass := false
	for k := i + 1; k < len(src) && src[k] != '\n'; k++ {
		switch src[k] {
		case '\\':
			k++
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '/':
			if inClass {
				continue
			}
			for k++; k < len(src) && namePart(src[k]); k++ {
			}
			return k
		}
	}
	return -1
}
