package hostsql

import "strings"

// How each language other than PHP writes its comments and strings.

var javaSyntax = &syntax{lineComment: "//", blockComments: true, chars: true, percentHoles: true, open: openJava}

var kotlinSyntax = &syntax{lineComment: "//", blockComments: true, nestedComments: true, chars: true, percentHoles: true, open: openKotlin}

var csharpSyntax = &syntax{lineComment: "//", blockComments: true, directives: true, chars: true, braceHoles: true, open: openCSharp}

var scriptSyntax = &syntax{lineComment: "//", blockComments: true, regexes: true, open: openScript}

var pythonSyntax = &syntax{lineComment: "#", percentHoles: true, braceHoles: true, open: openPython}

var goSyntax = &syntax{lineComment: "//", blockComments: true, chars: true, percentHoles: true, open: openGo}

const triple = `"""`

var (
	plainQuote    = &quote{close: `"`, escapes: true}
	javaTextBlock = &quote{close: triple, escapes: true, lines: true}
	goRaw         = &quote{close: "`", lines: true}
	scriptSingle  = &quote{close: "'", escapes: true}
	scriptText    = &quote{close: "`", escapes: true, lines: true, values: valueTemplate}
)

func openJava(src string, i int) (*quote, int, bool) {
	switch {
	case strings.HasPrefix(src[i:], triple):
		return javaTextBlock, i + 3, true
	case src[i] == '"':
		return plainQuote, i + 1, true
	}
	return nil, 0, false
}

// openKotlin reads "..." and """...""". Dollars in front say how many it
// takes to put a value in: $$"""costs $5, for $$name""".
func openKotlin(src string, i int) (*quote, int, bool) {
	k := i
	for k < len(src) && src[k] == '$' {
		k++
	}
	dollars := max(k-i, 1)
	switch {
	case strings.HasPrefix(src[k:], triple):
		return &quote{close: triple, lines: true, greedy: true, values: valueDollar, valueLen: dollars}, k + 3, true
	case strings.HasPrefix(src[k:], `"`):
		return &quote{close: `"`, escapes: true, values: valueDollar, valueLen: dollars}, k + 1, true
	}
	return nil, 0, false
}

// openCSharp reads "...", @"...", $"...", $@"..." and raw strings, which
// open with three quotes or more and close with as many.
func openCSharp(src string, i int) (*quote, int, bool) {
	k, dollars, verbatim := i, 0, false
	for ; k < len(src) && (src[k] == '$' || src[k] == '@'); k++ {
		if src[k] == '$' {
			dollars++
		} else {
			verbatim = true
		}
	}
	quotes := 0
	for k+quotes < len(src) && src[k+quotes] == '"' {
		quotes++
	}
	if quotes == 0 {
		return nil, 0, false
	}
	q := &quote{}
	if dollars > 0 {
		q.values, q.valueLen = valueBraces, dollars
	}
	if quotes >= 3 && !verbatim {
		q.close = strings.Repeat(`"`, quotes)
		// Text on the opening line means that the string ends there too.
		body := k + quotes
		q.lines = strings.TrimSpace(src[body:endOfLine(src, body)]) == ""
		q.aligned = q.lines
		return q, body, true
	}
	q.close = `"`
	q.doubled, q.lines, q.escapes = verbatim, verbatim, !verbatim
	return q, k + 1, true
}

// openScript reads '...', "..." and `...`. An apostrophe inside a word is text
// between tags, as in <p>don't</p>, not a string.
func openScript(src string, i int) (*quote, int, bool) {
	switch src[i] {
	case '"':
		return plainQuote, i + 1, true
	case '\'':
		inWord := i > 0 && namePart(src[i-1]) && i+1 < len(src) && nameStart(src[i+1])
		return scriptSingle, i + 1, !inWord
	case '`':
		return scriptText, i + 1, true
	}
	return nil, 0, false
}

func openGo(src string, i int) (*quote, int, bool) {
	switch src[i] {
	case '"':
		return plainQuote, i + 1, true
	case '`':
		return goRaw, i + 1, true
	}
	return nil, 0, false
}

// openPython reads '...', "..." and their triple forms, with the letters
// that may stand in front: r keeps backslashes, f and t take {values}.
func openPython(src string, i int) (*quote, int, bool) {
	k, raw, values := i, false, false
	for ; k < len(src) && k < i+2 && strings.IndexByte("rRbBuUfFtT", src[k]) >= 0; k++ {
		switch src[k] | 0x20 {
		case 'r':
			raw = true
		case 'f', 't':
			values = true
		}
	}
	if k >= len(src) || (src[k] != '"' && src[k] != '\'') {
		return nil, 0, false
	}
	q := &quote{close: src[k : k+1], escapes: !raw, keepOdd: true}
	if long := strings.Repeat(q.close, 3); strings.HasPrefix(src[k:], long) {
		q.close, q.lines = long, true
	}
	if values {
		q.values, q.valueLen = valueBraces, 1
	}
	return q, k + len(q.close), true
}
