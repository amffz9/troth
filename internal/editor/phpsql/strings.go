package phpsql

import "strings"

// Form is how a string is written in PHP.
type Form int

const (
	Single  Form = iota + 1 // 'text'
	Double                  // "text"
	Heredoc                 // <<<ID or <<<"ID"
	Nowdoc                  // <<<'ID'
)

func (f Form) String() string {
	switch f {
	case Single:
		return "single"
	case Double:
		return "double"
	case Heredoc:
		return "heredoc"
	case Nowdoc:
		return "nowdoc"
	}
	return "unknown"
}

// literal is one string as written. Its parts alternate between decoded text
// and interpolations.
type literal struct {
	form          Form
	from, to      int // the content in the source, without delimiters
	open          bool
	indent, label string // heredoc and nowdoc
	parts         []part
}

type part struct {
	dyn      bool // an interpolation: no text, only a place in the source
	from, to int
	text     string
	segs     []seg // sql offsets count from the start of the part
}

// seg ties a run of decoded text to the source it came from. Raw runs have
// equal lengths; an escape has more source than text; removed heredoc
// indentation has source and no text.
type seg struct{ sql, src, sqlLen, srcLen int }

type decoder struct {
	text []byte
	segs []seg
}

func (d *decoder) raw(src string, from, to int) {
	if to <= from {
		return
	}
	if n := len(d.segs); n > 0 {
		s := &d.segs[n-1]
		if s.sqlLen == s.srcLen && s.src+s.srcLen == from {
			s.sqlLen += to - from
			s.srcLen += to - from
			d.text = append(d.text, src[from:to]...)
			return
		}
	}
	d.segs = append(d.segs, seg{sql: len(d.text), src: from, sqlLen: to - from, srcLen: to - from})
	d.text = append(d.text, src[from:to]...)
}

func (d *decoder) esc(from, to int, b []byte) {
	d.segs = append(d.segs, seg{sql: len(d.text), src: from, sqlLen: len(b), srcLen: to - from})
	d.text = append(d.text, b...)
}

func (d *decoder) skip(from, to int) {
	d.segs = append(d.segs, seg{sql: len(d.text), src: from, srcLen: to - from})
}

func (d *decoder) part(from, to int) part {
	return part{from: from, to: to, text: string(d.text), segs: d.segs}
}

// single reads 'text': only \\ and \' are escapes.
func (l *lexer) single(i int) int {
	src := l.src
	d := &decoder{}
	j, run, closed := i+1, i+1, false
	for j < len(src) {
		c := src[j]
		if c == '\\' && j+1 < len(src) && (src[j+1] == '\\' || src[j+1] == '\'') {
			d.raw(src, run, j)
			d.esc(j, j+2, []byte{src[j+1]})
			j += 2
			run = j
			continue
		}
		if c == '\'' {
			closed = true
			break
		}
		j++
	}
	d.raw(src, run, j)
	lit := &literal{form: Single, from: i + 1, to: j, open: !closed, parts: []part{d.part(i+1, j)}}
	return l.addString(i, j, closed, lit)
}

func (l *lexer) addString(start, contentEnd int, closed bool, lit *literal) int {
	end := contentEnd
	if closed {
		end++
	}
	l.add(token{kind: tkString, start: start, end: end, lit: lit})
	return end
}

func (l *lexer) double(i int) int {
	parts, end, closed := parseBody(l.src, i+1, len(l.src), Double, "")
	lit := &literal{form: Double, from: i + 1, to: end, open: !closed, parts: parts}
	return l.addString(i, end, closed, lit)
}

// heredoc reads <<<ID, <<<"ID" and <<<'ID' with their bodies. The closing
// identifier may be indented (PHP 7.3); that indent is removed from every line.
func (l *lexer) heredoc(i int) (int, bool) {
	src := l.src
	j := i + 3
	for j < len(src) && (src[j] == ' ' || src[j] == '\t') {
		j++
	}
	var quote byte
	if j < len(src) && (src[j] == '"' || src[j] == '\'') {
		quote = src[j]
		j++
	}
	k := j
	if k >= len(src) || !nameStart(src[k]) {
		return 0, false
	}
	for k < len(src) && namePart(src[k]) {
		k++
	}
	label := src[j:k]
	if quote != 0 {
		if k >= len(src) || src[k] != quote {
			return 0, false
		}
		k++
	}
	switch {
	case strings.HasPrefix(src[k:], "\r\n"):
		k += 2
	case k < len(src) && (src[k] == '\n' || src[k] == '\r'):
		k++
	default:
		return 0, false
	}
	body := k
	form := Heredoc
	if quote == '\'' {
		form = Nowdoc
	}

	// The closing identifier is the first line that starts with it after
	// optional blanks and is not followed by a name character.
	for ls := body; ; {
		q := ls
		for q < len(src) && (src[q] == ' ' || src[q] == '\t') {
			q++
		}
		if strings.HasPrefix(src[q:], label) && (q+len(label) == len(src) || !namePart(src[q+len(label)])) {
			indent := src[ls:q]
			to := ls
			if to > body {
				if src[to-1] == '\n' {
					to--
					if to > body && src[to-1] == '\r' {
						to--
					}
				} else if src[to-1] == '\r' {
					to--
				}
			}
			parts, _, _ := parseBody(src, body, to, form, indent)
			lit := &literal{form: form, from: body, to: to, indent: indent, label: label, parts: parts}
			end := q + len(label)
			l.add(token{kind: tkString, start: i, end: end, lit: lit})
			return end, true
		}
		nl := strings.IndexByte(src[ls:], '\n')
		if nl < 0 {
			break
		}
		ls += nl + 1
	}
	parts, _, _ := parseBody(src, body, len(src), form, "")
	lit := &literal{form: form, from: body, to: len(src), open: true, label: label, parts: parts}
	l.add(token{kind: tkString, start: i, end: len(src), lit: lit})
	return len(src), true
}

// parseBody decodes the text of a double-quoted string, heredoc or nowdoc from
// i. A double-quoted string ends at its closing quote; the others end at limit.
func parseBody(src string, i, limit int, form Form, indent string) (parts []part, end int, closed bool) {
	d := &decoder{}
	partFrom, run := i, i
	atLine := indent != ""
loop:
	for i < limit {
		if atLine {
			atLine = false
			k := 0
			for k < len(indent) && i+k < limit && (src[i+k] == ' ' || src[i+k] == '\t') {
				k++
			}
			if k > 0 {
				d.raw(src, run, i)
				d.skip(i, i+k)
				i += k
				run = i
				continue
			}
		}
		c := src[i]
		switch {
		case c == '"' && form == Double:
			closed = true
			break loop
		case c == '\\' && form != Nowdoc:
			n, out, isEsc := decodeEscape(src, i, limit, form)
			if isEsc {
				d.raw(src, run, i)
				d.esc(i, i+n, out)
				i += n
				run = i
				continue
			}
			i += n
			if indent != "" && src[i-1] == '\n' {
				atLine = true
			}
		case (c == '$' || c == '{') && form != Nowdoc:
			if e := interpolation(src, i, limit); e > 0 {
				d.raw(src, run, i)
				parts = append(parts, d.part(partFrom, i), part{dyn: true, from: i, to: e})
				i, partFrom, run = e, e, e
				d = &decoder{}
				continue
			}
			i++
		default:
			i++
			if c == '\n' && indent != "" {
				atLine = true
			}
		}
	}
	d.raw(src, run, i)
	parts = append(parts, d.part(partFrom, i))

	// Keep an empty text at either end, as a place to put the cursor, but not
	// between two interpolations.
	kept := parts[:0]
	for n, p := range parts {
		if !p.dyn && p.from == p.to && n != 0 && n != len(parts)-1 {
			continue
		}
		kept = append(kept, p)
	}
	return kept, i, closed
}

// decodeEscape reads the backslash sequence at i. When it is not an escape the
// backslash stays in the text, together with the n bytes it took.
func decodeEscape(src string, i, limit int, form Form) (n int, out []byte, isEsc bool) {
	if i+1 >= limit {
		return 1, nil, false
	}
	switch c := src[i+1]; c {
	case 'n':
		return 2, []byte{'\n'}, true
	case 't':
		return 2, []byte{'\t'}, true
	case 'r':
		return 2, []byte{'\r'}, true
	case 'v':
		return 2, []byte{'\v'}, true
	case 'e':
		return 2, []byte{0x1b}, true
	case 'f':
		return 2, []byte{'\f'}, true
	case '\\':
		return 2, []byte{'\\'}, true
	case '$':
		return 2, []byte{'$'}, true
	case '"':
		if form == Double {
			return 2, []byte{'"'}, true
		}
		return 2, nil, false // a heredoc keeps the backslash
	case 'x', 'X':
		v, k := 0, 0
		for k < 2 && i+2+k < limit && isHex(src[i+2+k]) {
			v = v*16 + hexVal(src[i+2+k])
			k++
		}
		if k == 0 {
			return 2, nil, false
		}
		return 2 + k, []byte{byte(v)}, true
	case 'u':
		if i+2 < limit && src[i+2] == '{' {
			v, k := 0, i+3
			for k < limit && isHex(src[k]) {
				v = v*16 + hexVal(src[k])
				if v > 0x10FFFF {
					return 2, nil, false
				}
				k++
			}
			if k > i+3 && k < limit && src[k] == '}' && (v < 0xD800 || v > 0xDFFF) {
				return k + 1 - i, []byte(string(rune(v))), true
			}
		}
		return 2, nil, false
	default:
		if c >= '0' && c <= '7' {
			v, k := 0, 0
			for k < 3 && i+1+k < limit && src[i+1+k] >= '0' && src[i+1+k] <= '7' {
				v = v*8 + int(src[i+1+k]-'0')
				k++
			}
			return 1 + k, []byte{byte(v)}, true
		}
		return 2, nil, false
	}
}

// interpolation returns the end of a variable or expression that starts at i
// ($name, $name[..], $name->prop, {$expr}, ${expr}), or -1 if none does.
func interpolation(src string, i, limit int) int {
	switch {
	case src[i] == '$' && i+1 < limit && src[i+1] == '{':
		return skipBraces(src, i+1, limit)
	case src[i] == '{' && i+1 < limit && src[i+1] == '$':
		return skipBraces(src, i, limit)
	case src[i] == '$' && i+1 < limit && nameStart(src[i+1]):
		j := name(src, i+1, limit)
		switch {
		case j < limit && src[j] == '[':
			k := j + 1
			switch {
			case k < limit && (isDigit(src[k]) || src[k] == '-'):
				k++
				for k < limit && isDigit(src[k]) {
					k++
				}
			case k < limit && nameStart(src[k]):
				k = name(src, k, limit)
			case k+1 < limit && src[k] == '$' && nameStart(src[k+1]):
				k = name(src, k+1, limit)
			default:
				return j
			}
			if k < limit && src[k] == ']' {
				return k + 1
			}
		case strings.HasPrefix(src[j:min(limit, len(src))], "->") && j+2 < limit && nameStart(src[j+2]):
			return name(src, j+2, limit)
		case strings.HasPrefix(src[j:min(limit, len(src))], "?->") && j+3 < limit && nameStart(src[j+3]):
			return name(src, j+3, limit)
		}
		return j
	}
	return -1
}

func name(src string, i, limit int) int {
	for i < limit && namePart(src[i]) {
		i++
	}
	return i
}

// skipBraces returns the position after the } that closes the { at open, or -1.
// Strings inside the expression may contain braces.
func skipBraces(src string, open, limit int) int {
	depth := 0
	for k := open; k < limit; k++ {
		switch src[k] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return k + 1
			}
		case '\'', '"':
			q := src[k]
			for k++; k < limit && src[k] != q; k++ {
				if src[k] == '\\' {
					k++
				}
			}
		}
	}
	return -1
}
