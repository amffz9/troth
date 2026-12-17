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
func (t Token) IsKeyword() bool { return t.Kind == Word && keywords[strings.ToUpper(t.Text)] }

// IsName reports a token that can name something.
func (t Token) IsName() bool { return t.Kind == Quoted || (t.Kind == Word && !t.IsKeyword()) }

// Tokens splits a text. Every character that is not plain white space belongs
// to exactly one token.
func Tokens(text string) []Token {
	var tokens []Token
	for at := 0; at < len(text); {
		if isSpace(text[at]) {
			at++
			continue
		}
		token := tokenAt(text, at)
		tokens = append(tokens, token)
		at = token.End
	}
	return tokens
}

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

func tokenAt(text string, start int) Token {
	rest := text[start:]
	token := func(kind Kind, length int) Token {
		written := rest[:length]
		return Token{Kind: kind, Text: written, Name: written, Start: start, End: start + length}
	}
	char, size := utf8.DecodeRuneInString(rest)
	switch {
	case strings.HasPrefix(rest, "--"):
		if end := strings.IndexByte(rest, '\n'); end >= 0 {
			return token(Comment, end)
		}
		return token(Comment, len(rest))
	case strings.HasPrefix(rest, "/*"):
		length, closed := blockComment(rest)
		comment := token(Comment, length)
		comment.Open = !closed
		return comment
	case char == '\'':
		return enclosed(rest, start, String, 0, '\'')
	case (char == 'N' || char == 'n') && len(rest) > 1 && rest[1] == '\'':
		return enclosed(rest, start, String, 1, '\'')
	case char == '"':
		return enclosed(rest, start, Quoted, 0, '"')
	case char == '[':
		return enclosed(rest, start, Quoted, 0, ']')
	case char == '@':
		return token(Variable, 1+wordLength(rest[1:]))
	case char >= '0' && char <= '9', char == '.' && len(rest) > 1 && isDigit(rest[1]):
		return token(Number, numberLength(rest))
	case isWordStart(char):
		return token(Word, wordLength(rest))
	}
	for _, sign := range []string{"<>", ">=", "<=", "!=", "!<", "!>", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "::"} {
		if strings.HasPrefix(rest, sign) {
			return token(Operator, 2)
		}
	}
	if strings.ContainsRune("+-*/%=<>!,.;:()&|^~$\\{}?", char) {
		return token(Operator, 1)
	}
	return token(Unknown, size)
}

// enclosed reads a string or a quoted name. The closing sign written twice
// stands for itself. skip is the length of a prefix such as N.
func enclosed(rest string, start int, kind Kind, skip int, closing byte) Token {
	var name strings.Builder
	at := skip + 1
	for at < len(rest) {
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

// blockComment returns the length of a comment. SQL Server lets them nest.
func blockComment(rest string) (length int, closed bool) {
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
