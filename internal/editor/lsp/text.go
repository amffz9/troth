package lsp

import (
	"errors"
	"unicode/utf8"
)

// Encoding is how LSP counts characters within a line: UTF-16 code units by
// default, or UTF-8 bytes or UTF-32 code points when both sides agree.
type Encoding string

const (
	UTF8  Encoding = "utf-8"
	UTF16 Encoding = "utf-16"
	UTF32 Encoding = "utf-32"
)

// ChooseEncoding picks the first encoding the client offers that Troth knows.
// A client that offers none speaks UTF-16.
func ChooseEncoding(offered []string) Encoding {
	for _, e := range offered {
		switch Encoding(e) {
		case UTF8, UTF16, UTF32:
			return Encoding(e)
		}
	}
	return UTF16
}

func (e Encoding) units(r rune, size int) int {
	switch e {
	case UTF8:
		return size
	case UTF32:
		return 1
	}
	if r >= 0x10000 && r != utf8.RuneError {
		return 2
	}
	return 1
}

// lineStart returns the byte offset where line n begins, or len(text) when
// the text has fewer lines. A line ends at \n, \r\n or a lone \r.
func lineStart(text string, n int) int {
	at := 0
	for line := 0; line < n; line++ {
		i := at
		for i < len(text) && text[i] != '\n' && text[i] != '\r' {
			i++
		}
		if i >= len(text) {
			return len(text)
		}
		if text[i] == '\r' && i+1 < len(text) && text[i+1] == '\n' {
			i++
		}
		at = i + 1
	}
	return at
}

// Offset converts an LSP position to a byte offset. A character past the end
// of its line means the end of the line; a position inside a character (half
// of a surrogate pair, a byte inside a UTF-8 sequence) means its start.
func Offset(text string, p Position, e Encoding) int {
	if p.Line < 0 {
		return 0
	}
	at := lineStart(text, p.Line)
	units := 0
	for at < len(text) {
		c := text[at]
		if c == '\n' || c == '\r' {
			break
		}
		r, size := utf8.DecodeRuneInString(text[at:])
		u := e.units(r, size)
		if units+u > p.Character {
			break
		}
		units += u
		at += size
	}
	return at
}

// PositionAt converts a byte offset to an LSP position. An offset between the
// \r and \n of a line end counts as the end of that line.
func PositionAt(text string, offset int, e Encoding) Position {
	offset = max(0, min(offset, len(text)))
	if offset > 0 && offset < len(text) && text[offset-1] == '\r' && text[offset] == '\n' {
		offset-- // inside \r\n: the end of that line
	}
	var p Position
	lineAt := 0
	for i := 0; i < offset; i++ {
		switch text[i] {
		case '\n':
			p.Line++
			lineAt = i + 1
		case '\r':
			if i+1 < len(text) && text[i+1] == '\n' {
				continue // the \n ends the line
			}
			p.Line++
			lineAt = i + 1
		}
	}
	for at := lineAt; at < offset; {
		r, size := utf8.DecodeRuneInString(text[at:])
		if at+size > offset {
			break
		}
		p.Character += e.units(r, size)
		at += size
	}
	return p
}

var errBadRange = errors.New("lsp: a change has a range that ends before it starts")

// ApplyChange applies one content change. A change without a range replaces
// the whole text.
func ApplyChange(text string, change ContentChange, e Encoding) (string, error) {
	if change.Range == nil {
		return change.Text, nil
	}
	from, to := Offset(text, change.Range.Start, e), Offset(text, change.Range.End, e)
	if to < from {
		return "", errBadRange
	}
	return text[:from] + change.Text + text[to:], nil
}
