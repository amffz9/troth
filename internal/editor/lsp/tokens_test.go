package lsp

import (
	"slices"
	"testing"
)

// Each token is five numbers: lines down from the token before, characters
// from it (from the line's start on a new line), length, class, and 0.
func TestEncodeTokens(t *testing.T) {
	text := "SELECT 1\r\n/* a\n  b */ 'é𝄞' + @x"
	got := encodeTokens(text, Highlight("sql", "", text, nil), UTF16)
	want := []uint32{
		0, 0, 6, uint32(classKeyword), 0, // SELECT
		0, 7, 1, uint32(classNumber), 0, // 1
		1, 0, 4, uint32(classComment), 0, // "/* a", the comment's first line
		1, 0, 6, uint32(classComment), 0, // "  b */", its second
		0, 7, 5, uint32(classString), 0, // 'é𝄞': 𝄞 is two UTF-16 units
		0, 6, 1, uint32(classOperator), 0, // +
		0, 2, 2, uint32(classVariable), 0, // @x
	}
	if !slices.Equal(got, want) {
		t.Errorf("\n got  %v\n want %v", got, want)
	}
	// In UTF-8 the same text is counted in bytes.
	inBytes := encodeTokens(text, Highlight("sql", "", text, nil), UTF8)
	if inBytes[4*5+2] != 8 || inBytes[5*5+1] != 9 {
		t.Errorf("UTF-8: the text is %d long and + comes %d after it", inBytes[4*5+2], inBytes[5*5+1])
	}
}

// An editor is told of the colouring at initialize, and gets it for a file
// in a folder that nobody has approved: colour needs no database.
func TestColouringNeedsNoBinding(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	c := boundClient(t, srv, billing, nil)
	uri := "file:///somewhere/else/q.sql"
	c.open(uri, "sql", "SELECT 1", 1)

	var tokens SemanticTokens
	c.result(TokensMethod, SemanticTokensParams{TextDocument: TextDocumentIdentifier{URI: uri}}, &tokens)
	want := []uint32{0, 0, 6, uint32(classKeyword), 0, 0, 7, 1, uint32(classNumber), 0}
	if !slices.Equal(tokens.Data, want) {
		t.Errorf("tokens: %v", tokens.Data)
	}

	// A document that is not open has none, and that is not an error.
	c.result(TokensMethod, SemanticTokensParams{TextDocument: TextDocumentIdentifier{URI: "file:///not/open.sql"}}, &tokens)
	if len(tokens.Data) != 0 {
		t.Errorf("tokens of a document that is not open: %v", tokens.Data)
	}
}
