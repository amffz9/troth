package sqlite

import (
	"errors"
	"strings"
)

// A small tokenizer for SQLite's SQL. It reads only as much as the adapter
// needs from CREATE texts (createtext.go) and from the start of a user's
// statement (query_run.go): where strings, quoted names, comments and
// brackets begin and end. It never decides what a statement means.

type tokenKind int

const (
	tokenWord   tokenKind = iota // a keyword or a bare name
	tokenQuoted                  // "name", `name` or [name]
	tokenString                  // 'text'
	tokenNumber
	tokenPunct // one character: ( ) , ; . and the rest
)

type token struct {
	kind       tokenKind
	text       string // as written
	start, end int    // byte offsets in the text
}

// is reports whether the token is the bare word, in any case. A quoted name
// is never a keyword.
func (t token) is(word string) bool { return t.kind == tokenWord && strings.EqualFold(t.text, word) }

// name is the token as a name: unquoted, with doubled quotes made single.
func (t token) name() string {
	switch {
	case t.kind == tokenQuoted && t.text[0] == '[':
		return t.text[1 : len(t.text)-1]
	case t.kind == tokenQuoted:
		quote := t.text[:1]
		return strings.ReplaceAll(t.text[1:len(t.text)-1], quote+quote, quote)
	case t.kind == tokenString:
		// SQLite takes a string where a name stands, as in CREATE TABLE 'x'.
		return strings.ReplaceAll(t.text[1:len(t.text)-1], "''", "'")
	}
	return t.text
}

var errUnfinished = errors.New("the text ends inside a string, a quoted name or a comment")

// tokenize splits text into tokens, leaving out spaces and comments. An
// unterminated string or quoted name is an error: what follows it cannot be
// read with certainty. An unterminated block comment runs to the end, as in
// SQLite.
func tokenize(text string) ([]token, error) {
	var tokens []token
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			i++
		case c == '-' && i+1 < len(text) && text[i+1] == '-':
			end := strings.IndexByte(text[i:], '\n')
			if end < 0 {
				return tokens, nil
			}
			i += end + 1
		case c == '/' && i+1 < len(text) && text[i+1] == '*':
			end := strings.Index(text[i+2:], "*/")
			if end < 0 {
				return tokens, nil
			}
			i += 2 + end + 2
		case c == '\'' || c == '"' || c == '`':
			end, ok := closingQuote(text, i, c)
			if !ok {
				return nil, errUnfinished
			}
			kind := tokenQuoted
			if c == '\'' {
				kind = tokenString
			}
			tokens = append(tokens, token{kind: kind, text: text[i:end], start: i, end: end})
			i = end
		case c == '[':
			end := strings.IndexByte(text[i:], ']')
			if end < 0 {
				return nil, errUnfinished
			}
			tokens = append(tokens, token{kind: tokenQuoted, text: text[i : i+end+1], start: i, end: i + end + 1})
			i += end + 1
		case isWordByte(c):
			end := i + 1
			for end < len(text) && (isWordByte(text[end]) || isDigit(text[end])) {
				end++
			}
			tokens = append(tokens, token{kind: tokenWord, text: text[i:end], start: i, end: end})
			i = end
		case isDigit(c) || c == '.' && i+1 < len(text) && isDigit(text[i+1]):
			end := i + 1
			for end < len(text) && (isDigit(text[end]) || isWordByte(text[end]) || text[end] == '.' ||
				(text[end] == '+' || text[end] == '-') && (text[end-1] == 'e' || text[end-1] == 'E')) {
				end++
			}
			tokens = append(tokens, token{kind: tokenNumber, text: text[i:end], start: i, end: end})
			i = end
		default:
			tokens = append(tokens, token{kind: tokenPunct, text: text[i : i+1], start: i, end: i + 1})
			i++
		}
	}
	return tokens, nil
}

// closingQuote returns the offset after the quote that closes the one at
// start. A doubled quote stands for itself.
func closingQuote(text string, start int, quote byte) (int, bool) {
	for i := start + 1; i < len(text); i++ {
		if text[i] != quote {
			continue
		}
		if i+1 < len(text) && text[i+1] == quote {
			i++
			continue
		}
		return i + 1, true
	}
	return 0, false
}

// isWordByte: SQLite takes letters, digits, _, $ and every byte of a UTF-8
// sequence into a name.
func isWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '$' || c >= 0x80
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// group returns the index of the token that closes the bracket at open, which
// must be "(".
func group(tokens []token, open int) (int, bool) {
	depth := 0
	for i := open; i < len(tokens); i++ {
		switch tokens[i].text {
		case "(":
			if tokens[i].kind == tokenPunct {
				depth++
			}
		case ")":
			if tokens[i].kind == tokenPunct {
				depth--
				if depth == 0 {
					return i, true
				}
			}
		}
	}
	return 0, false
}

// splitAtCommas splits tokens at the commas outside brackets.
func splitAtCommas(tokens []token) ([][]token, bool) {
	var parts [][]token
	depth, from := 0, 0
	for i, t := range tokens {
		if t.kind != tokenPunct {
			continue
		}
		switch t.text {
		case "(":
			depth++
		case ")":
			depth--
			if depth < 0 {
				return nil, false
			}
		case ",":
			if depth == 0 {
				parts = append(parts, tokens[from:i])
				from = i + 1
			}
		}
	}
	if depth != 0 {
		return nil, false
	}
	return append(parts, tokens[from:]), true
}

// span is the text from the first to the last token, exactly as written.
func span(text string, tokens []token) string {
	if len(tokens) == 0 {
		return ""
	}
	return text[tokens[0].start:tokens[len(tokens)-1].end]
}
