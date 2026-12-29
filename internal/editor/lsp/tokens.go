package lsp

import (
	"context"
	"encoding/json"
	"unicode/utf8"

	"troth/internal/sqltext"
)

// The semantic tokens of LSP carry Troth's colouring to an editor: five
// numbers for each coloured stretch, each place counted from the one before.

type SemanticTokensLegend struct {
	TokenTypes     []string `json:"tokenTypes"`
	TokenModifiers []string `json:"tokenModifiers"`
}

type SemanticTokensOptions struct {
	Legend SemanticTokensLegend `json:"legend"`
	Full   bool                 `json:"full"`
	// DocumentSelector keeps an editor that shows one server's colours per
	// file (VS Code) from taking Troth's for all the colours of a program.
	DocumentSelector []DocumentFilter `json:"documentSelector"`
}

type DocumentFilter struct {
	Language string `json:"language"`
	Scheme   string `json:"scheme"`
}

type SemanticTokensParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

type SemanticTokens struct {
	Data []uint32 `json:"data"`
}

// TokensMethod is the request an editor colours a document with.
const TokensMethod = "textDocument/semanticTokens/full"

// TokensOptions is what initialize says about colouring. The proxy says
// the same while Troth is not running. Tokens of the other languages are
// answered too, for a plugin that asks by itself and shows them on top.
func TokensOptions() *SemanticTokensOptions {
	return &SemanticTokensOptions{Legend: SemanticTokensLegend{TokenTypes: tokenTypes, TokenModifiers: []string{}}, Full: true,
		DocumentSelector: []DocumentFilter{{Language: "sql", Scheme: "file"}, {Language: "php", Scheme: "file"}}}
}

// TokensOf colours a document and writes the result as LSP wants it.
func TokensOf(languageID, uri, text string, enc Encoding, chosen *sqltext.Dialect) SemanticTokens {
	return SemanticTokens{Data: encodeTokens(text, Highlight(languageID, uri, text, chosen), enc)}
}

func (sess *session) semanticTokens(_ context.Context, snap snapshot, params json.RawMessage) (any, *ResponseError) {
	var p SemanticTokensParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "the parameters of the colouring could not be read"}
	}
	if snap.doc == nil {
		return SemanticTokens{Data: []uint32{}}, nil
	}
	names, dialect := sess.names(snap)
	colors := withNames(Highlight(snap.doc.lang, snap.doc.uri, snap.doc.text, dialect), names)
	return SemanticTokens{Data: encodeTokens(snap.doc.text, colors, snap.enc)}, nil
}

// encodeTokens writes coloured stretches, which are in order and do not
// overlap, as line, start and length in the editor's units. A stretch over
// several lines (a block comment, a long text) becomes one token for each
// line, since not every editor takes a token that crosses a line end.
func encodeTokens(text string, colors []colored, enc Encoding) []uint32 {
	data := []uint32{}
	walk := lineWalker{text: text, enc: enc}
	lastLine, lastStart := 0, 0
	for _, c := range colors {
		walk.to(c.from)
		for walk.at < c.to {
			line, start := walk.line, walk.char
			walk.toLineEndOr(c.to)
			if length := walk.char - start; length > 0 {
				deltaStart := start
				if line == lastLine {
					deltaStart = start - lastStart
				}
				data = append(data, uint32(line-lastLine), uint32(deltaStart), uint32(length), uint32(c.class), 0)
				lastLine, lastStart = line, start
			}
			walk.overLineEnd(c.to)
		}
	}
	return data
}

// lineWalker goes forward through a text and knows the line and the
// character, in the editor's units, of where it is.
type lineWalker struct {
	text       string
	enc        Encoding
	at         int // bytes
	line, char int
}

// to goes to a byte offset further on.
func (w *lineWalker) to(offset int) {
	for w.at < offset {
		w.toLineEndOr(offset)
		w.overLineEnd(offset)
	}
}

// toLineEndOr goes to the end of the line, or to limit if that comes first.
func (w *lineWalker) toLineEndOr(limit int) {
	for w.at < limit && w.at < len(w.text) && w.text[w.at] != '\n' && w.text[w.at] != '\r' {
		r, size := utf8.DecodeRuneInString(w.text[w.at:])
		w.char += w.enc.units(r, size)
		w.at += size
	}
}

// overLineEnd steps over a line end (\n, \r\n or a lone \r) if it stands at
// one before limit.
func (w *lineWalker) overLineEnd(limit int) {
	if w.at >= limit || w.at >= len(w.text) {
		return
	}
	if w.text[w.at] == '\r' && w.at+1 < len(w.text) && w.text[w.at+1] == '\n' {
		w.at++
	}
	w.at++
	w.line, w.char = w.line+1, 0
}
