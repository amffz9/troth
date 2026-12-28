package hostsql

import "strings"

// Piece is a run of constant text from one string literal. A double-quoted
// string or heredoc with interpolations has one piece for each stretch between
// them.
type Piece struct {
	Form           Form // of a PHP string
	Literal        int  // where the string literal starts in the source, with its quote
	SrcFrom, SrcTo int  // the run in the source, as written
	From, To       int  // the same text in Fragment.SQL
	Open           bool // the literal has no closing delimiter
	segs           []seg
	indent, label  string
	quote          *quote
}

// Fragment is the SQL found at a cursor.
type Fragment struct {
	SQL      string
	Holes    []Hole
	Pieces   []Piece
	Complete bool // false when anything dynamic or uncertain was involved

	// Partial is set when other code may add to the text or read it in its
	// own way, so that a name that seems wrong may be right.
	Partial bool

	lang *Language
	src  string
	at   int // where the cursor was, to extract again after an edit
}

// At finds the fragment whose literals contain offset. It joins operands
// joined into one string, and straight-line appends to one variable.
func (lang *Language) At(source string, offset int) (Fragment, bool) {
	if offset < 0 || offset > len(source) {
		return Fragment{}, false
	}
	p := lang.lex(source)
	s := p.stringAt(offset)
	if s < 0 {
		return Fragment{}, false
	}
	return p.fragment(s, offset), true
}

// stringAt returns the string token whose content holds offset, or -1.
func (p *lexed) stringAt(offset int) int {
	for i, t := range p.toks {
		if t.kind == tkString && t.lit.from <= offset && offset <= t.lit.to {
			return i
		}
	}
	return -1
}

// item is a constant piece or a dynamic value, in source order.
type item struct {
	lit      *literal
	part     part // constant text, when !hole
	hole     bool
	from, to int // source span of a dynamic value
}

func (p *lexed) fragment(s, at int) Fragment {
	start := p.chainStart(s)
	spans, end, ok := p.operands(start)
	if !covers(spans, s) {
		start = s
		spans, end, ok = p.operands(s)
	}
	complete, partial := ok, p.partOfMore(s)

	var items []item
	if cur, isStmt := p.assignment(start, end); isStmt {
		stmts, whole := p.group(cur)
		complete = complete && whole
		partial = partial || !whole
		for _, st := range stmts {
			sp, _, ok := p.operands(st.start)
			complete = complete && ok
			items = append(items, p.items(sp)...)
		}
	} else {
		complete = complete && p.clean(start, end)
		items = p.items(spans)
	}
	f := build(p.src, at, items, complete)
	f.lang, f.Partial = p.lang, partial
	return f
}

func covers(spans []span, tok int) bool {
	for _, sp := range spans {
		if sp.lit == tok {
			return true
		}
	}
	return false
}

func (p *lexed) items(spans []span) []item {
	var items []item
	for _, sp := range spans {
		if sp.lit < 0 {
			items = append(items, item{hole: true, from: p.toks[sp.first].start, to: p.toks[sp.last].end})
			continue
		}
		t := p.toks[sp.lit]
		for _, pt := range t.lit.parts {
			if pt.dyn {
				items = append(items, item{hole: true, from: pt.from, to: pt.to})
			} else {
				items = append(items, item{lit: t.lit, part: pt})
			}
		}
	}
	return items
}

// build lays the items out as one text. A dynamic value becomes a placeholder
// whose kind is decided from the text around it.
func build(src string, at int, items []item, complete bool) Fragment {
	merged := items[:0:0]
	for _, it := range items {
		if n := len(merged); it.hole && n > 0 && merged[n-1].hole {
			merged[n-1].to = it.to // two values side by side are one gap
			continue
		}
		merged = append(merged, it)
	}

	// First with a one-byte stand-in, to read the context of each value.
	var probe strings.Builder
	var at1 []int
	for _, it := range merged {
		if it.hole {
			at1 = append(at1, probe.Len())
			probe.WriteByte('_')
		} else {
			probe.WriteString(it.part.text)
		}
	}
	kinds := holeKinds(probe.String(), at1)

	f := Fragment{src: src, at: at}
	var sql strings.Builder
	h := 0
	for _, it := range merged {
		if it.hole {
			k := kinds[h]
			h++
			ph := placeholder(k)
			f.Holes = append(f.Holes, Hole{From: sql.Len(), To: sql.Len() + len(ph), SrcFrom: it.from, SrcTo: it.to, Kind: k})
			sql.WriteString(ph)
			complete = false
			continue
		}
		pc := Piece{Form: it.lit.form, quote: it.lit.quote, Literal: it.lit.start, SrcFrom: it.part.from, SrcTo: it.part.to, From: sql.Len(),
			Open: it.lit.open, indent: it.lit.indent, label: it.lit.label}
		pc.To = pc.From + len(it.part.text)
		pc.segs = make([]seg, len(it.part.segs))
		for i, s := range it.part.segs {
			s.sql += pc.From
			pc.segs[i] = s
		}
		if it.lit.open {
			complete = false
		}
		f.Pieces = append(f.Pieces, pc)
		sql.WriteString(it.part.text)
	}
	f.SQL = sql.String()
	f.Complete = complete
	return f
}

// ToSQL maps a source offset to the matching offset in SQL. It fails for an
// offset in a dynamic value, outside the literals, or inside an escape.
// Heredoc indentation maps to the start of its line.
func (f Fragment) ToSQL(source int) (int, bool) {
	for _, p := range f.Pieces {
		if p.SrcFrom <= source && source <= p.SrcTo {
			if v, ok := p.toSQL(source); ok {
				return v, true
			}
		}
	}
	return 0, false
}

// ToSource maps an SQL offset to the source offset. It fails for an offset in
// a placeholder or inside an escape such as \u{1F600}. An offset where two
// pieces meet maps to the start of the later one.
func (f Fragment) ToSource(sql int) (int, bool) {
	for _, p := range f.Pieces {
		if sql >= p.From && sql < p.To {
			return p.toSource(sql, false)
		}
	}
	for _, p := range f.Pieces {
		if sql == p.To {
			return p.toSource(sql, false)
		}
	}
	return 0, false
}

func (p Piece) toSQL(off int) (int, bool) {
	if len(p.segs) == 0 {
		return p.From, true
	}
	for _, s := range p.segs {
		if off < s.src || off > s.src+s.srcLen {
			continue
		}
		switch {
		case s.sqlLen == s.srcLen:
			return s.sql + off - s.src, true
		case off == s.src:
			return s.sql, true
		case off == s.src+s.srcLen:
			return s.sql + s.sqlLen, true
		case s.sqlLen == 0:
			return s.sql, true // inside removed indentation
		}
		return 0, false
	}
	return 0, false
}

// toSource maps within the piece. At a line start in an indented heredoc the
// answer is after the indentation, except when end is set (the end of a
// span), where it is before it.
func (p Piece) toSource(off int, end bool) (int, bool) {
	if off < p.From || off > p.To {
		return 0, false
	}
	var hit *seg
	for i := range p.segs {
		s := &p.segs[i]
		if s.sqlLen == 0 {
			continue
		}
		lo, hi := s.sql, s.sql+s.sqlLen
		if (!end && lo <= off && off < hi) || (end && lo < off && off <= hi) {
			hit = s
			break
		}
	}
	if hit == nil {
		var edge *seg
		for i := range p.segs {
			s := &p.segs[i]
			if s.sqlLen == 0 {
				continue
			}
			if !end {
				edge = s // the last one
			} else if edge == nil {
				edge = s // the first one
			}
		}
		switch {
		case edge == nil && !end:
			return p.SrcTo, true
		case edge == nil:
			return p.SrcFrom, true
		case !end:
			return edge.src + edge.srcLen, true
		}
		return edge.src, true
	}
	if hit.sqlLen == hit.srcLen {
		return hit.src + off - hit.sql, true
	}
	if !end && off == hit.sql {
		return hit.src, true
	}
	if end && off == hit.sql+hit.sqlLen {
		return hit.src + hit.srcLen, true
	}
	return 0, false
}
