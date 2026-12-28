package hostsql

import "strings"

// A small scanner, enough to read the words around a hole, to classify a
// string and to read a table name. It is not the SQL parser of Troth; it never
// needs to be exact.

type sqlKind int

const (
	sqWord sqlKind = iota + 1
	sqNumber
	sqString
	sqQuoted // [name], "name" or `name`
	sqComment
	sqOp
)

type sqlTok struct {
	kind       sqlKind
	text       string
	start, end int
}

func isWordByte(c byte) bool {
	return c == '_' || c == '@' || c == '#' || c == '$' || isDigit(c) ||
		(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

func sqlScan(s string) []sqlTok {
	var toks []sqlTok
	for i := 0; i < len(s); {
		c := s[i]
		j := i + 1
		kind := sqOp
		switch {
		case isSpace(c):
			i++
			continue
		case strings.HasPrefix(s[i:], "--"):
			for j < len(s) && s[j] != '\n' {
				j++
			}
			kind = sqComment
		case strings.HasPrefix(s[i:], "/*"):
			j = len(s)
			if k := strings.Index(s[i+2:], "*/"); k >= 0 {
				j = i + k + 4
			}
			kind = sqComment
		case c == '\'' || c == '"' || c == '`':
			j = closeQuote(s, i, c)
			kind = sqString
			if c != '\'' {
				kind = sqQuoted
			}
		case c == '[':
			j = closeQuote(s, i, ']')
			kind = sqQuoted
		case isDigit(c):
			for j < len(s) && (isWordByte(s[j]) || (s[j] == '.' && j+1 < len(s) && isDigit(s[j+1]))) {
				j++
			}
			kind = sqNumber
		case isWordByte(c) && c != '$':
			for j < len(s) && isWordByte(s[j]) {
				j++
			}
			kind = sqWord
		default:
			if two := s[i:min(i+2, len(s))]; two == "<>" || two == "<=" || two == ">=" || two == "!=" {
				j = i + 2
			}
		}
		toks = append(toks, sqlTok{kind: kind, text: s[i:j], start: i, end: j})
		i = j
	}
	return toks
}

// closeQuote returns the end of a quoted piece; a doubled closer stays inside.
func closeQuote(s string, i int, closer byte) int {
	opener := s[i]
	for j := i + 1; j < len(s); j++ {
		if s[j] != closer {
			continue
		}
		if opener != '[' && j+1 < len(s) && s[j+1] == closer {
			j++
			continue
		}
		return j + 1
	}
	return len(s)
}

// significant returns the tokens that are not comments.
func significant(toks []sqlTok) []sqlTok {
	var out []sqlTok
	for _, t := range toks {
		if t.kind != sqComment {
			out = append(out, t)
		}
	}
	return out
}
