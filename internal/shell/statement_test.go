package shell

import (
	"testing"
	"unicode/utf16"
)

func TestCursorRange(t *testing.T) {
	for _, tc := range []struct{ engine, prefix, statement string }{
		{"sqlserver", "SELECT N'🪶';\nGO\n", "SELECT [a;b] FROM [c]"},
		{"postgres", "SELECT $$;$$; ", "SELECT 'a;b'"},
		{"mysql", "SELECT 1; ", "SELECT `a;b` FROM t"},
		{"sqlite", "SELECT 1; /* ; */ ", "SELECT 'hello'"},
	} {
		t.Run(tc.engine, func(t *testing.T) {
			from := len(utf16.Encode([]rune(tc.prefix)))
			got, err := statementRange(t.Context(), nil, statementArgs{tc.engine, tc.prefix + tc.statement, from + 2})
			if err != nil {
				t.Fatal(err)
			}
			span := got.(map[string]int)
			if span["from"] != from || span["to"] != from+len(tc.statement) {
				t.Fatalf("unexpected range %v", span)
			}
		})
	}
}
