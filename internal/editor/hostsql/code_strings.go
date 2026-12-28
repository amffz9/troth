package hostsql

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// quote is one way of writing a string in a language other than PHP.
type quote struct {
	close    string
	lines    bool // the text may run over several lines
	escapes  bool // a backslash starts an escape
	doubled  bool // the closing quote written twice stands for itself
	greedy   bool // of a run of quotes the last ones close (Kotlin """)
	aligned  bool // each line must keep its indentation (C# """)
	keepOdd  bool // an unknown escape keeps its backslash (Python)
	values   valueStyle
	valueLen int // valueBraces: how many braces start a value; valueDollar: how many "$"
}

// valueStyle is how a value is put into the text of a string.
type valueStyle int

const (
	valueNone     valueStyle = iota
	valueDollar              // $name and ${expression} (Kotlin)
	valueTemplate            // ${expression} (JavaScript)
	valueBraces              // {expression}, with {{ for a brace (C#, Python)
)

// maxNesting limits strings inside values inside strings.
const maxNesting = 40

// body decodes the text of a string from i. It ends at the closing quote,
// at the end of the line for a string that may not run over it, or at limit.
func (s *syntax) body(src string, i, limit int, q *quote, nesting int) (parts []part, end int, closed bool) {
	if !q.lines {
		limit = min(limit, endOfLine(src, i))
	}
	d := &decoder{}
	partFrom, run := i, i
	value := func(to int) {
		d.raw(src, run, i)
		parts = append(parts, d.part(partFrom, i), part{dyn: true, from: i, to: to})
		i, partFrom, run = to, to, to
		d = &decoder{}
	}
	escape := func(n int, text []byte) {
		d.raw(src, run, i)
		d.esc(i, i+n, text)
		i += n
		run = i
	}
	for i < limit {
		rest := src[i:limit]
		if strings.HasPrefix(rest, q.close) {
			after := rest[len(q.close):]
			if q.doubled && strings.HasPrefix(after, q.close) {
				escape(2*len(q.close), []byte(q.close))
				continue
			}
			if q.greedy && strings.HasPrefix(after, q.close[:1]) {
				i++
				continue
			}
			closed = true
			break
		}
		if q.escapes && src[i] == '\\' {
			if n, text, ok := decodeCodeEscape(rest, q); ok {
				escape(n, text)
			} else {
				i = min(i+2, limit)
			}
			continue
		}
		if q.values == valueBraces && q.valueLen == 1 && (strings.HasPrefix(rest, "{{") || strings.HasPrefix(rest, "}}")) {
			escape(2, []byte(rest[:1]))
			continue
		}
		if to := s.valueEnd(src, i, limit, q, nesting); to > 0 {
			value(to)
			continue
		}
		if to := s.laterValueEnd(rest, q); to > 0 {
			value(i + to)
			continue
		}
		i++
	}
	d.raw(src, run, i)
	return withoutEmpty(append(parts, d.part(partFrom, i))), i, closed
}

// valueEnd returns the end of a value put into the text at i, or 0. A value
// that is not closed takes the rest of the string: nothing after it is sure.
func (s *syntax) valueEnd(src string, i, limit int, q *quote, nesting int) int {
	rest := src[i:limit]
	switch q.values {
	case valueDollar:
		mark := strings.Repeat("$", q.valueLen)
		if !strings.HasPrefix(rest, mark) {
			return 0
		}
		k := i + len(mark)
		switch {
		case k < limit && src[k] == '{':
			return s.expressionEnd(src, k, limit, 1, nesting)
		case k < limit && nameStart(src[k]):
			return name(src, k, limit)
		}
	case valueTemplate:
		if strings.HasPrefix(rest, "${") {
			return s.expressionEnd(src, i+1, limit, 1, nesting)
		}
	case valueBraces:
		if strings.HasPrefix(rest, strings.Repeat("{", q.valueLen)) {
			return s.expressionEnd(src, i, limit, q.valueLen, nesting)
		}
	}
	return 0
}

// expressionEnd returns the position after the braces that close those at
// open. Strings inside the expression may hold braces of their own.
func (s *syntax) expressionEnd(src string, open, limit, braces, nesting int) int {
	if nesting >= maxNesting {
		return limit
	}
	depth := 1
	for k := open + braces; k < limit; {
		if q, body, ok := s.open(src, k); ok && body <= limit {
			_, end, closed := s.body(src, body, limit, q, nesting+1)
			if closed {
				end += len(q.close)
			}
			k = max(end, k+1)
			continue
		}
		switch c := src[k]; {
		case c == '\'' && s.chars:
			k = min(charEnd(src, k), limit)
			continue
		case c == '{':
			depth++
		case c == '}':
			if depth--; depth == 0 {
				return min(k+braces, limit)
			}
		case nameStart(c): // so that the r of "for" is not taken for r"..."
			k = name(src, k, limit)
			continue
		}
		k++
	}
	return limit
}

// laterValueEnd returns the length of a place that a formatting call fills
// in later, such as %s, %1$s, %(name)s, {0} or {name}, or 0.
func (s *syntax) laterValueEnd(rest string, q *quote) int {
	k := 1
	switch {
	case rest[0] == '%' && s.percentHoles:
		if closer := strings.IndexByte("([", at(rest, k)); closer >= 0 && k < len(rest) {
			for k++; k < len(rest) && namePart(rest[k]); k++ {
			}
			if at(rest, k) != ")]"[closer] {
				return 0
			}
			k++
		} else {
			for k < len(rest) && isDigit(rest[k]) {
				k++
			}
			if at(rest, k) == '$' {
				k++
			}
		}
		if strings.IndexByte("sdvqf", at(rest, k)) < 0 || namePart(at(rest, k+1)) {
			return 0
		}
		return k + 1
	case rest[0] == '{' && s.braceHoles && q.values == valueNone:
		for k < len(rest) && namePart(rest[k]) {
			k++
		}
		if at(rest, k) == '}' {
			return k + 1
		}
	}
	return 0
}

// at is the byte at i, or 0 past the end.
func at(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return 0
}

// withoutEmpty drops empty texts between two values, and keeps one at either
// end as a place to put the cursor.
func withoutEmpty(parts []part) []part {
	kept := parts[:0]
	for n, p := range parts {
		if !p.dyn && p.from == p.to && n != 0 && n != len(parts)-1 {
			continue
		}
		kept = append(kept, p)
	}
	return kept
}

var simpleEscapes = map[byte]byte{'n': '\n', 't': '\t', 'r': '\r', 'b': '\b', 'f': '\f', 'v': '\v', 'a': 7, 'e': 0x1b,
	'\\': '\\', '\'': '\'', '"': '"', '`': '`', '$': '$', 's': ' '}

// decodeCodeEscape reads the escape at the start of rest. ok is false for one
// that is not known or not whole; both bytes then stay in the text.
func decodeCodeEscape(rest string, q *quote) (n int, text []byte, ok bool) {
	c := at(rest, 1)
	switch {
	case len(rest) < 2:
		return 0, nil, false
	case c == '\n':
		return 2, nil, true // the line goes on
	case c == '\r' && at(rest, 2) == '\n':
		return 3, nil, true
	case q.keepOdd && (c == '`' || c == '$' || c == 's' || c == 'e'):
		return 0, nil, false
	case c == 'x':
		return hexEscape(rest, 2, 2)
	case c == 'U':
		return hexEscape(rest, 2, 8)
	case c == 'u' && at(rest, 2) == '{':
		end := strings.IndexByte(rest, '}')
		if end < 0 || end > 9 {
			return 0, nil, false
		}
		n, text, ok = hexEscape(rest, 3, end-3)
		return n + 1, text, ok
	case c == 'u':
		return hexEscape(rest, 2, 4)
	case c >= '0' && c <= '7':
		v, k := 0, 1
		for k < 4 && at(rest, k) >= '0' && at(rest, k) <= '7' {
			v = v*8 + int(rest[k]-'0')
			k++
		}
		return k, []byte(string(rune(v))), true
	}
	if b, known := simpleEscapes[c]; known {
		return 2, []byte{b}, true
	}
	return 0, nil, false
}

// hexEscape reads digits hexadecimal digits at from. Two \u escapes that
// make one character are read together.
func hexEscape(rest string, from, digits int) (int, []byte, bool) {
	v, end := 0, from+digits
	if digits < 1 || end > len(rest) {
		return 0, nil, false
	}
	for k := from; k < end; k++ {
		if !isHex(rest[k]) {
			return 0, nil, false
		}
		v = v*16 + hexVal(rest[k])
	}
	if utf16.IsSurrogate(rune(v)) {
		if digits == 4 && strings.HasPrefix(rest[end:], `\u`) && len(rest) >= end+6 {
			low := 0
			for k := end + 2; k < end+6; k++ {
				if !isHex(rest[k]) {
					return 0, nil, false
				}
				low = low*16 + hexVal(rest[k])
			}
			if r := utf16.DecodeRune(rune(v), rune(low)); r != utf8.RuneError {
				return end + 6, []byte(string(r)), true
			}
		}
		return 0, nil, false
	}
	if v > utf8.MaxRune {
		return 0, nil, false
	}
	return end, []byte(string(rune(v))), true
}

// write puts text into the source of a string quoted this way. What it
// cannot write is found when the edit is read back (Fragment.Edit).
func (q *quote) write(text string) string {
	var pairs []string
	if q.escapes {
		pairs = append(pairs, `\`, `\\`, q.close[:1], `\`+q.close[:1])
		if !q.lines {
			pairs = append(pairs, "\n", `\n`, "\r", `\r`)
		}
		if q.values == valueDollar || q.values == valueTemplate {
			pairs = append(pairs, "$", `\$`)
		}
	}
	if q.doubled {
		pairs = append(pairs, q.close, q.close+q.close)
	}
	if q.values == valueBraces && q.valueLen == 1 {
		pairs = append(pairs, "{", "{{", "}", "}}")
	}
	return strings.NewReplacer(pairs...).Replace(text)
}
