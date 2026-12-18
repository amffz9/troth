package sqltext

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Kind says what a token is.
type Kind int

const (
	Word     Kind = iota + 1 // a keyword or a name without quotes
	Quoted                   // [a name] or "a name"
	Variable                 // @x, @@ROWCOUNT
	Number                   // 12, 1.5, 0xFF, $3
	String                   // 'text', N'text'
	Comment                  // -- to the end of the line, or /* nested */
	Operator                 // one or two signs, such as , . ( <>
	Unknown                  // a character SQL Server may read in its own way, such as an odd space
)

// Token is a piece of a text. Start and End are byte positions in it.
type Token struct {
	Kind       Kind
	Text       string // as written
	Name       string // Quoted: the name without its quotes; else the same as Text
	Start, End int
	Open       bool // a string, quoted name or comment that does not end

	dialect *Dialect // the one it was read in; nil is T-SQL
}

// Is reports whether the token is one of these keywords, in any case.
func (t Token) Is(words ...string) bool {
	if t.Kind != Word {
		return false
	}
	for _, word := range words {
		if strings.EqualFold(t.Text, word) {
			return true
		}
	}
	return false
}

// IsOp reports whether the token is this operator.
func (t Token) IsOp(sign string) bool { return t.Kind == Operator && t.Text == sign }

// IsKeyword reports a word that cannot be a name without quotes here.
func (t Token) IsKeyword() bool {
	return t.Kind == Word && t.dialect.or().words[strings.ToUpper(t.Text)]
}

// IsName reports a token that can name something.
func (t Token) IsName() bool { return t.Kind == Quoted || (t.Kind == Word && !t.IsKeyword()) }

// Tokens splits a T-SQL text. Every character that is not plain white
// space belongs to exactly one token.
func Tokens(text string) []Token { return TSQL.Tokens(text) }

// Code returns the tokens without comments.
func Code(tokens []Token) []Token {
	code := make([]Token, 0, len(tokens))
	for _, token := range tokens {
		if token.Kind != Comment {
			code = append(code, token)
		}
	}
	return code
}

func isSpace(char byte) bool { return char == ' ' || (char >= '\t' && char <= '\r') }

func (d *Dialect) tokenAt(text string, start int) Token {
	rest := text[start:]
	token := func(kind Kind, length int) Token {
		written := rest[:length]
		return Token{Kind: kind, Text: written, Name: written, Start: start, End: start + length}
	}
	lex := d.lex
	char, size := utf8.DecodeRuneInString(rest)
	switch {
	case strings.HasPrefix(rest, "--") && (!lex.dashNeedsSpace || len(rest) == 2 || rest[2] <= ' '),
		char == '#' && lex.hashComments:
		if end := strings.IndexByte(rest, '\n'); end >= 0 {
			return token(Comment, end)
		}
		return token(Comment, len(rest))
	case lex.runComments && (strings.HasPrefix(rest, "/*!") || strings.HasPrefix(rest, "/*M!")):
		// The server runs what stands in it. Troth does not read inside.
		length, closed := blockComment(rest, false)
		comment := token(Unknown, length)
		comment.Open = !closed
		return comment
	case strings.HasPrefix(rest, "/*"):
		length, closed := blockComment(rest, lex.nestedComments)
		comment := token(Comment, length)
		comment.Open = !closed
		return comment
	case char == '\'':
		return enclosed(rest, start, String, 0, '\'', lex.backslashEscapes)
	case (char == 'N' || char == 'n') && len(rest) > 1 && rest[1] == '\'':
		return enclosed(rest, start, String, 1, '\'', lex.backslashEscapes)
	case lex.escapeStrings && (char == 'E' || char == 'e') && len(rest) > 1 && rest[1] == '\'':
		return enclosed(rest, start, String, 1, '\'', true)
	case char == '"' && lex.doubleQuoteStrings:
		return enclosed(rest, start, String, 0, '"', lex.backslashEscapes)
	case char == '"':
		return enclosed(rest, start, Quoted, 0, '"', false)
	case char == '[' && lex.brackets:
		return enclosed(rest, start, Quoted, 0, ']', false)
	case char == '`' && lex.backticks:
		return enclosed(rest, start, Quoted, 0, '`', false)
	case char == '$' && lex.dollarQuotes && dollarTag(rest) != "":
		return dollarQuoted(rest, start, dollarTag(rest))
	case char == '$' && lex.dollarParameters && len(rest) > 1 && isDigit(rest[1]):
		return token(Variable, 1+digitsLength(rest[1:]))
	case char == '@' && lex.atVariables:
		return token(Variable, 1+wordLength(rest[1:]))
	case char >= '0' && char <= '9', char == '.' && len(rest) > 1 && isDigit(rest[1]):
		return token(Number, numberLength(rest))
	case isWordStart(char) && (char != '#' || lex.hashNames):
		return token(Word, wordLength(rest))
	}
	if lex.operatorRuns && strings.ContainsRune(operatorSigns, char) {
		return token(Operator, operatorRun(rest))
	}
	for _, sign := range []string{"<=>", "->>", "<>", ">=", "<=", "!=", "!<", "!>", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "::", ":=", "->", "||", "&&", "=>"} {
		if strings.HasPrefix(rest, sign) {
			return token(Operator, len(sign))
		}
	}
	if strings.ContainsRune("+-*/%=<>!,.;:()&|^~$\\{}?[]@#", char) {
		return token(Operator, 1)
	}
	return token(Unknown, size)
}

// operatorSigns are the characters of which PostgreSQL makes operators.
const operatorSigns = "+-*/<>=~!@#%^&|`?"

// operatorRun returns the length of a PostgreSQL operator: the signs that
// follow each other, without the start of a comment. A question mark stands
// alone, except in ?| ?& and @?, so that a value given apart from the text,
// as in id=?, is told from the operators on JSON.
func operatorRun(rest string) int {
	if rest[0] == '?' {
		if len(rest) > 1 && (rest[1] == '|' || rest[1] == '&') {
			return 2
		}
		return 1
	}
	at := 0
	for at < len(rest) && strings.IndexByte(operatorSigns, rest[at]) >= 0 {
		if strings.HasPrefix(rest[at:], "--") || strings.HasPrefix(rest[at:], "/*") {
			break
		}
		if rest[at] == '?' && !(at > 0 && rest[at-1] == '@') {
			break
		}
		at++
	}
	return max(at, 1)
}

// dollarTag returns $tag$ at the start of rest, or "".
func dollarTag(rest string) string {
	for at := 1; at < len(rest); at++ {
		char := rest[at]
		switch {
		case char == '$':
			return rest[:at+1]
		case char == '_' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= 0x80,
			at > 1 && isDigit(char):
		default:
			return ""
		}
	}
	return ""
}

// dollarQuoted reads text in PostgreSQL's dollar quotes, which end at the
// same tag.
func dollarQuoted(rest string, start int, tag string) Token {
	end := strings.Index(rest[len(tag):], tag)
	if end < 0 {
		return Token{Kind: String, Text: rest, Name: rest[len(tag):], Start: start, End: start + len(rest), Open: true}
	}
	length := len(tag) + end + len(tag)
	return Token{Kind: String, Text: rest[:length], Name: rest[len(tag) : len(tag)+end], Start: start, End: start + length}
}

func digitsLength(rest string) int {
	at := 0
	for at < len(rest) && isDigit(rest[at]) {
		at++
	}
	return at
}

// enclosed reads a string or a quoted name. The closing sign written twice
// stands for itself. skip is the length of a prefix such as N.
func enclosed(rest string, start int, kind Kind, skip int, closing byte, backslashes bool) Token {
	var name strings.Builder
	at := skip + 1
	for at < len(rest) {
		if backslashes && rest[at] == '\\' && at+1 < len(rest) {
			name.WriteByte(rest[at+1])
			at += 2
			continue
		}
		if rest[at] != closing {
			name.WriteByte(rest[at])
			at++
			continue
		}
		if at+1 < len(rest) && rest[at+1] == closing {
			name.WriteByte(closing)
			at += 2
			continue
		}
		return Token{Kind: kind, Text: rest[:at+1], Name: name.String(), Start: start, End: start + at + 1}
	}
	return Token{Kind: kind, Text: rest, Name: name.String(), Start: start, End: start + len(rest), Open: true}
}

// blockComment returns the length of a comment. SQL Server and PostgreSQL
// let them nest.
func blockComment(rest string, nested bool) (length int, closed bool) {
	if !nested {
		if end := strings.Index(rest[2:], "*/"); end >= 0 {
			return end + 4, true
		}
		return len(rest), false
	}
	depth := 0
	for at := 0; at < len(rest); {
		switch {
		case strings.HasPrefix(rest[at:], "/*"):
			depth++
			at += 2
		case strings.HasPrefix(rest[at:], "*/"):
			depth--
			at += 2
			if depth == 0 {
				return at, true
			}
		default:
			at++
		}
	}
	return len(rest), false
}

// numberLength follows SQL Server, which lets a word begin right after a
// number: 1FROM is the number 1 and the word FROM.
func numberLength(rest string) int {
	if len(rest) > 1 && rest[0] == '0' && (rest[1] == 'x' || rest[1] == 'X') {
		at := 2
		for at < len(rest) && isHexDigit(rest[at]) {
			at++
		}
		return at
	}
	at := 0
	digits := func() {
		for at < len(rest) && isDigit(rest[at]) {
			at++
		}
	}
	digits()
	if at < len(rest) && rest[at] == '.' {
		at++
		digits()
	}
	if at < len(rest) && (rest[at] == 'e' || rest[at] == 'E') {
		at++
		if at < len(rest) && (rest[at] == '+' || rest[at] == '-') {
			at++
		}
		digits()
	}
	return at
}

func isDigit(char byte) bool { return char >= '0' && char <= '9' }
func isHexDigit(char byte) bool {
	return isDigit(char) || (char >= 'a' && char <= 'f') || (char >= 'A' && char <= 'F')
}

func isWordStart(char rune) bool { return char == '_' || char == '#' || unicode.IsLetter(char) }

func wordLength(rest string) int {
	for at, char := range rest {
		if !isWordStart(char) && char != '@' && char != '$' && !unicode.IsDigit(char) && !unicode.IsMark(char) {
			return at
		}
	}
	return len(rest)
}
