package hostsql

import "strings"

// HoleKind says what a dynamic value stands for in the SQL.
type HoleKind int

const (
	HoleUnknown    HoleKind = iota // could be a name or a clause; treat as an identifier
	HoleValue                      // a value is expected: a comparison, IN (, VALUES (, inside quotes
	HoleIdentifier                 // a name: after FROM or JOIN, or attached to a name or a dot
)

func (k HoleKind) String() string {
	switch k {
	case HoleValue:
		return "value"
	case HoleIdentifier:
		return "identifier"
	}
	return "unknown"
}

// Hole is a dynamic value inside the chain: a variable, an interpolation, a
// call. Its value is never known; the SQL holds a placeholder instead.
type Hole struct {
	From, To       int // the placeholder in Fragment.SQL
	SrcFrom, SrcTo int // the expression in the source
	Kind           HoleKind
}

// Placeholders keep the tokens around a hole apart. A value is shown as the
// parameter marker; anything else as a name nobody would own.
const identPlaceholder = "__hole__"

func placeholder(k HoleKind) string {
	if k == HoleValue {
		return "?"
	}
	return identPlaceholder
}

// holeKinds decides the kind of each hole from the SQL around it. pos holds
// the offsets of one-byte stand-ins in text.
func holeKinds(text string, pos []int) []HoleKind {
	toks := sqlScan(text)
	kinds := make([]HoleKind, len(pos))
	for n, at := range pos {
		kinds[n] = holeKind(text, toks, at)
	}
	return kinds
}

func holeKind(text string, toks []sqlTok, at int) HoleKind {
	ti := -1
	for i, t := range toks {
		if t.start <= at && at < t.end {
			ti = i
			break
		}
	}
	if ti < 0 {
		return HoleUnknown
	}
	switch toks[ti].kind {
	case sqString:
		return HoleValue
	case sqComment:
		return HoleUnknown
	}
	if (at > 0 && (isWordByte(text[at-1]) || text[at-1] == '.')) ||
		(at+1 < len(text) && (isWordByte(text[at+1]) || text[at+1] == '.')) {
		return HoleIdentifier // part of a name, or next to a dot
	}
	prev := prevTok(toks, ti)
	if prev < 0 {
		return HoleUnknown
	}
	t := toks[prev]
	switch {
	case t.is("FROM", "JOIN", "INTO", "UPDATE", "TABLE"):
		return HoleIdentifier
	case t.is("LIKE", "BETWEEN"):
		return HoleValue
	case t.kind == sqOp:
		switch t.text {
		case "=", "<>", "!=", "<", ">", "<=", ">=":
			return HoleValue
		case "(":
			if p := prevTok(toks, prev); p >= 0 && toks[p].is("IN", "VALUES") {
				return HoleValue
			}
		case ",":
			if listOfValues(toks, prev) {
				return HoleValue
			}
		}
	}
	return HoleUnknown
}

// prevTok is the token before i that is not a comment, or -1.
func prevTok(toks []sqlTok, i int) int {
	for i--; i >= 0; i-- {
		if toks[i].kind != sqComment {
			return i
		}
	}
	return -1
}

// listOfValues reports whether the comma at i is inside IN ( ... ) or a
// VALUES list.
func listOfValues(toks []sqlTok, i int) bool {
	depth := 0
	for k := i - 1; k >= 0; k-- {
		t := toks[k]
		switch {
		case t.kind == sqOp && t.text == ")":
			depth++
		case t.kind == sqOp && t.text == "(":
			if depth > 0 {
				depth--
				continue
			}
			p := prevTok(toks, k)
			if p < 0 {
				return false
			}
			if toks[p].is("IN", "VALUES") {
				return true
			}
			if toks[p].kind == sqOp && toks[p].text == "," {
				for q := p; q >= 0; q-- {
					if toks[q].is("VALUES") {
						return true
					}
				}
			}
			return false
		}
	}
	return false
}

func (t sqlTok) is(words ...string) bool {
	if t.kind != sqWord {
		return false
	}
	for _, w := range words {
		if strings.EqualFold(t.text, w) {
			return true
		}
	}
	return false
}
