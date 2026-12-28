package hostsql

import (
	"errors"
	"fmt"
	"strings"
)

// SourceEdit replaces source[From:To] with Text.
type SourceEdit struct {
	From, To int
	Text     string
}

// Edit replaces the SQL between sqlFrom and sqlTo with insert and returns the
// change to make in the source. It only works inside one literal piece and
// never next to a hole. The insert is escaped for the quoting form of the
// piece. Before returning, the edit is applied to a copy of the source, the
// fragment is extracted again at the same place, and the new SQL must equal
// the old SQL with only that span replaced; otherwise the edit is refused.
func (f Fragment) Edit(sqlFrom, sqlTo int, insert string) (SourceEdit, error) {
	if sqlFrom < 0 || sqlTo < sqlFrom || sqlTo > len(f.SQL) {
		return SourceEdit{}, errors.New("hostsql: the span is outside the SQL")
	}
	for _, h := range f.Holes {
		if sqlFrom <= h.To && h.From <= sqlTo {
			return SourceEdit{}, errors.New("hostsql: the span touches a dynamic value")
		}
	}
	var piece *Piece
	for i := range f.Pieces {
		if p := &f.Pieces[i]; p.From <= sqlFrom && sqlTo <= p.To {
			piece = p
			break
		}
	}
	if piece == nil {
		return SourceEdit{}, errors.New("hostsql: the span is not inside one string literal")
	}
	if piece.Open {
		return SourceEdit{}, errors.New("hostsql: the string literal is not closed")
	}
	from, ok := piece.toSource(sqlFrom, false)
	to := from
	if ok && sqlTo > sqlFrom {
		to, ok = piece.toSource(sqlTo, true)
	}
	if !ok {
		return SourceEdit{}, errors.New("hostsql: the span starts or ends inside an escape sequence")
	}
	text, err := escapeFor(*piece, insert)
	if err != nil {
		return SourceEdit{}, err
	}

	changed := f.src[:from] + text + f.src[to:]
	at := f.at
	switch {
	case at >= to:
		at += len(text) - (to - from)
	case at > from:
		at = from
	}
	again, ok := f.lang.At(changed, at)
	if !ok || len(again.Holes) != len(f.Holes) {
		return SourceEdit{}, errors.New("hostsql: the edited source no longer reads as the same string")
	}
	if again.normal() != f.replaced(sqlFrom, sqlTo, insert).normal() {
		return SourceEdit{}, errors.New("hostsql: the edited source would not read back as the intended SQL")
	}
	return SourceEdit{From: from, To: to, Text: text}, nil
}

// replaced is the fragment as it should read after the edit, as far as the
// check needs: the SQL and where the holes are.
func (f Fragment) replaced(from, to int, insert string) Fragment {
	g := Fragment{SQL: f.SQL[:from] + insert + f.SQL[to:]}
	d := len(insert) - (to - from)
	for _, h := range f.Holes {
		if h.From >= to {
			h.From += d
			h.To += d
		}
		g.Holes = append(g.Holes, h)
	}
	return g
}

// normal is the SQL with each placeholder replaced by one NUL, so that a hole
// changing its kind because of the edit is not a difference.
func (f Fragment) normal() string {
	var b strings.Builder
	at := 0
	for _, h := range f.Holes {
		b.WriteString(f.SQL[at:h.From])
		b.WriteByte(0)
		at = h.To
	}
	b.WriteString(f.SQL[at:])
	return b.String()
}

// escapeFor writes text as source for the way the piece is quoted.
func escapeFor(p Piece, text string) (string, error) {
	if p.quote != nil {
		if p.quote.aligned && strings.Contains(text, "\n") {
			return "", errors.New("hostsql: the new lines would need the string's indentation")
		}
		return p.quote.write(text), nil
	}
	var out string
	switch p.Form {
	case Single:
		out = strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(text)
	case Double:
		out = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`).Replace(text)
	case Heredoc:
		out = strings.NewReplacer(`\`, `\\`, `$`, `\$`).Replace(text)
	case Nowdoc:
		for n, line := range strings.Split(text, "\n") {
			if n == 0 {
				continue // joined to text already in the source; the re-read checks it
			}
			rest := strings.TrimLeft(line, " \t")
			if strings.HasPrefix(rest, p.label) && (len(rest) == len(p.label) || !namePart(rest[len(p.label)])) {
				return "", fmt.Errorf("hostsql: the text would end the nowdoc %s", p.label)
			}
		}
		out = text
	default:
		return "", errors.New("hostsql: unknown string form")
	}
	if p.indent != "" {
		out = strings.ReplaceAll(out, "\n", "\n"+p.indent)
	}
	return out, nil
}
