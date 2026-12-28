package hostsql

// Fragments returns every fragment of a source, in source order: one for
// each string or chain of strings, as At finds it for a cursor inside. It
// is what colours a whole file, where At serves one cursor.
func (lang *Language) Fragments(source string) []Fragment {
	p := lang.lex(source)
	var fragments []Fragment
	covered := -1 // the end of the last fragment's pieces in the source
	for i, t := range p.toks {
		if t.kind != tkString || t.lit.from < covered {
			continue
		}
		f := p.fragment(i, t.lit.from)
		if len(f.Pieces) == 0 {
			continue
		}
		fragments = append(fragments, f)
		for _, piece := range f.Pieces {
			covered = max(covered, piece.SrcTo)
		}
	}
	return fragments
}

// SourceSpan is a stretch of the source.
type SourceSpan struct{ From, To int }

// SourceSpans maps a stretch of SQL to where it is written in the source.
// A stretch that runs over several pieces (a string that was put together)
// gives one span for each; what lies in a placeholder gives none.
func (f Fragment) SourceSpans(from, to int) []SourceSpan {
	var spans []SourceSpan
	for _, p := range f.Pieces {
		lo, hi := max(from, p.From), min(to, p.To)
		if lo >= hi {
			continue
		}
		start, okStart := p.toSource(lo, false)
		end, okEnd := p.toSource(hi, true)
		if okStart && okEnd && start < end {
			spans = append(spans, SourceSpan{From: start, To: end})
		}
	}
	return spans
}
