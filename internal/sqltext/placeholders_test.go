package sqltext

import (
	"fmt"
	"strings"
	"testing"
)

// Only what T-SQL itself cannot mean is a placeholder: strings, comments,
// quoted names, @@ functions, declared variables, labels and the names of a
// procedure's parameters never are.
func TestPlaceholders(t *testing.T) {
	cases := map[string]string{
		"SELECT * FROM t WHERE Id = @Id AND Name = :name OR x = ?":                   "@Id :name ?",
		"SELECT '@a :b ?', N'?', [?], \"@c\" -- @d :e ?\n/* ? */":                    "",
		"SELECT @@ROWCOUNT, @@SPID":                                                  "",
		"DECLARE @a int = @b, @t TABLE (x int DEFAULT 1), @c int; SELECT @a, @c, @t": "@b",
		"DECLARE @a int\nGO\nSELECT @a":                                              "@a@1",
		"done: SELECT 1; GOTO done":                                                  "",
		"EXEC dbo.Find @Name = @Wanted, @Out = @x OUTPUT; EXEC @r = dbo.P":           "@Wanted @x",
		"EXEC sp_executesql N'SELECT @a', N'@a int', @a = :value":                    ":value",
		"CREATE PROCEDURE p @a int AS SELECT @a, ?":                                  "",
		"SELECT x::y, a:b FROM t WHERE c = (:id)":                                    ":id",
		"SELECT * FROM t WHERE x = :select":                                          ":select",
		"SELECT 'a' + ? + ?":                                                         "? ?",
	}
	for text, want := range cases {
		var got []string
		for _, place := range Placeholders(text) {
			if text[place.Start:place.End] != place.Name {
				t.Errorf("%s: %q stands at %d..%d", text, place.Name, place.Start, place.End)
			}
			name := place.Name
			if place.Batch > 0 {
				name += fmt.Sprintf("@%d", place.Batch)
			}
			got = append(got, name)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s\n got %q\nwant %q", text, strings.Join(got, " "), want)
		}
	}
}
