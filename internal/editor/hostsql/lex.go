package hostsql

import "strings"

type tokKind int

const (
	tkString tokKind = iota + 1 // any of the four string forms
	tkVar                       // $name
	tkIdent                     // a name, keyword or constant
	tkNumber                    // 12, 1.5, 0xFF
	tkOp                        // punctuation and operators
	tkBreak                     // a PHP open or close tag; ends a statement like ";"
	tkOther                     // something opaque, such as a backtick command
)

type token struct {
	kind       tokKind
	first      bool // nothing but blanks and comments before it on its line
	inside     int  // the bracket it stands in, or -1
	start, end int
	text       string   // identifiers, variables and operators
	lit        *literal // strings
}

// lexed is the token list of a source, with the matching brackets worked out.
// Comments and the text outside PHP tags are not tokens.
type lexed struct {
	lang  *Language
	src   string
	toks  []token
	match []int // index of the matching bracket, or -1
}

type lexer struct {
	src   string
	toks  []token
	match []int
	stack []int
}

func (lang *Language) lex(src string) *lexed {
	l := &lexer{src: src}
	lang.scan(l)
	return &lexed{lang: lang, src: src, toks: l.toks, match: l.match}
}

func scanPHP(l *lexer) {
	src := l.src
	for i := 0; i < len(src); {
		at, n := nextOpenTag(src, i)
		if at < 0 {
			break
		}
		l.add(token{kind: tkBreak, start: at, end: at + n})
		i = l.code(at + n)
	}
}

// nextOpenTag finds "<?php" or "<?=" and returns its position and length.
func nextOpenTag(src string, from int) (int, int) {
	for {
		k := strings.Index(src[from:], "<?")
		if k < 0 {
			return -1, 0
		}
		k += from
		rest := src[k+2:]
		if len(rest) >= 3 && strings.EqualFold(rest[:3], "php") && (len(rest) == 3 || isSpace(rest[3])) {
			return k, 5
		}
		if strings.HasPrefix(rest, "=") {
			return k, 3
		}
		from = k + 2
	}
}

// code lexes PHP from i until the close tag and returns where HTML resumes.
func (l *lexer) code(i int) int {
	src := l.src
	for i < len(src) {
		c := src[i]
		switch {
		case isSpace(c):
			i++
		case strings.HasPrefix(src[i:], "#["): // an attribute, not a comment
			l.add(token{kind: tkOp, start: i, end: i + 2, text: "["})
			i += 2
		case c == '#' || strings.HasPrefix(src[i:], "//"):
			i = lineEnd(src, i)
		case strings.HasPrefix(src[i:], "/*"):
			if k := strings.Index(src[i+2:], "*/"); k < 0 {
				i = len(src)
			} else {
				i += k + 4
			}
		case strings.HasPrefix(src[i:], "?>"):
			l.add(token{kind: tkBreak, start: i, end: i + 2})
			i += 2
			if strings.HasPrefix(src[i:], "\r\n") {
				i += 2
			} else if i < len(src) && src[i] == '\n' {
				i++
			}
			return i
		case c == '\'':
			i = l.single(i)
		case c == '"':
			i = l.double(i)
		case c == '`':
			i = l.backtick(i)
		case strings.HasPrefix(src[i:], "<<<"):
			if j, ok := l.heredoc(i); ok {
				i = j
			} else {
				i = l.op(i, phpOps)
			}
		case c == '$' && i+1 < len(src) && nameStart(src[i+1]):
			j := i + 1
			for j < len(src) && namePart(src[j]) {
				j++
			}
			l.add(token{kind: tkVar, start: i, end: j, text: src[i:j]})
			i = j
		case identStart(c):
			j := i
			for j < len(src) && identPart(src[j]) {
				j++
			}
			l.add(token{kind: tkIdent, start: i, end: j, text: src[i:j]})
			i = j
		case isDigit(c):
			i = l.number(i)
		default:
			i = l.op(i, phpOps)
		}
	}
	return i
}

// phpOps are the operators of more than one character, longest first.
var phpOps = []string{"===", "!==", "<=>", "**=", "...", "<<=", ">>=", "??=", "?->",
	"==", "!=", "<>", "<=", ">=", "&&", "||", "++", "--", "+=", "-=", "*=", "/=", ".=",
	"%=", "->", "=>", "::", "??", "<<", ">>", "|=", "&=", "^=", "**"}

// op reads one operator: the first of long that fits, else one character.
func (l *lexer) op(i int, long []string) int {
	rest := l.src[i:]
	n := 1
	for _, o := range long {
		if strings.HasPrefix(rest, o) {
			n = len(o)
			break
		}
	}
	l.add(token{kind: tkOp, start: i, end: i + n, text: rest[:n]})
	return i + n
}

func (l *lexer) number(i int) int {
	src, j := l.src, i
	for j < len(src) && (namePart(src[j]) || (src[j] == '.' && j+1 < len(src) && isDigit(src[j+1]))) {
		j++
	}
	l.add(token{kind: tkNumber, start: i, end: j, text: src[i:j]})
	return j
}

// startsLine reports whether a token at i would be the first of its line.
func (l *lexer) startsLine(i int) bool {
	if len(l.toks) == 0 {
		return true
	}
	return strings.Contains(l.src[l.toks[len(l.toks)-1].end:i], "\n")
}

var closerOf = map[string]string{"(": ")", "[": "]", "{": "}"}

func (l *lexer) add(t token) {
	idx := len(l.toks)
	t.first, t.inside = l.startsLine(t.start), -1
	if n := len(l.stack); n > 0 {
		t.inside = l.stack[n-1]
	}
	l.toks = append(l.toks, t)
	l.match = append(l.match, -1)
	if t.kind != tkOp {
		return
	}
	switch t.text {
	case "(", "[", "{":
		l.stack = append(l.stack, idx)
	case ")", "]", "}":
		if n := len(l.stack); n > 0 && closerOf[l.toks[l.stack[n-1]].text] == t.text {
			o := l.stack[n-1]
			l.stack = l.stack[:n-1]
			l.match[o], l.match[idx] = idx, o
		}
	}
}

// lineEnd returns the end of a one-line comment, which a close tag also ends.
func lineEnd(src string, i int) int {
	for i < len(src) && src[i] != '\n' && !strings.HasPrefix(src[i:], "?>") {
		i++
	}
	return i
}

func (l *lexer) backtick(i int) int {
	j := i + 1
	for j < len(l.src) && l.src[j] != '`' {
		if l.src[j] == '\\' {
			j++
		}
		j++
	}
	if j < len(l.src) {
		j++
	} else {
		j = len(l.src)
	}
	l.add(token{kind: tkOther, start: i, end: j})
	return j
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}
func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isHex(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}
func hexVal(c byte) int {
	switch {
	case isDigit(c):
		return int(c - '0')
	case c >= 'a':
		return int(c-'a') + 10
	}
	return int(c-'A') + 10
}
func nameStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}
func namePart(c byte) bool   { return nameStart(c) || isDigit(c) }
func identStart(c byte) bool { return nameStart(c) || c == '\\' }
func identPart(c byte) bool  { return namePart(c) || c == '\\' }

// at returns the token at i, or a zero token (kind 0) outside the list.
func (p *lexed) at(i int) token {
	if i < 0 || i >= len(p.toks) {
		return token{}
	}
	return p.toks[i]
}

// isMember reports the operator between a value and its member, such as "->".
func (p *lexed) isMember(i int) bool { return p.isOp(i, p.lang.member...) }

func (p *lexed) isOp(i int, ops ...string) bool {
	t := p.at(i)
	if t.kind != tkOp {
		return false
	}
	for _, o := range ops {
		if t.text == o {
			return true
		}
	}
	return false
}
