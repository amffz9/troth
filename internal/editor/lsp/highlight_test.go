package lsp

import (
	"strings"
	"testing"
)

// shown writes the coloured stretches as "text:class", to compare.
func shown(text string, colors []colored) string {
	var parts []string
	for _, c := range colors {
		parts = append(parts, text[c.from:c.to]+":"+tokenTypes[c.class])
	}
	return strings.Join(parts, " ")
}

func TestHighlightSQL(t *testing.T) {
	cases := []struct{ name, text, want string }{
		{"a query",
			"SELECT o.Id, COUNT(*) AS n FROM dbo.Orders o WHERE o.Total >= 10.5 -- big",
			"SELECT:keyword COUNT:function *:operator AS:keyword FROM:keyword WHERE:keyword >=:operator 10.5:number -- big:comment"},
		{"text, variables and a block comment",
			"/* x */ SET @n = N'it''s'",
			"/* x */:comment SET:keyword @n:variable =:operator N'it''s':string"},
		{"types where a type stands",
			"CREATE TABLE t (Id int NOT NULL, Name varchar(50), date date)",
			"CREATE:keyword TABLE:keyword int:type NOT:keyword NULL:keyword varchar:type 50:number date:type"},
		{"a column named like a type is a name",
			"SELECT date, o.time FROM t ORDER BY date",
			"SELECT:keyword FROM:keyword ORDER:keyword BY:keyword"},
		{"a cast",
			"SELECT CAST(x AS decimal(18, 2)), LEFT(Name, 3) FROM t LEFT JOIN u ON 1 = 1",
			"SELECT:keyword CAST:function AS:keyword decimal:type 18:number 2:number LEFT:function 3:number FROM:keyword LEFT:keyword JOIN:keyword ON:keyword 1:number =:operator 1:number"},
		{"a table before a bracket is not a function",
			"INSERT INTO Orders (Id) VALUES (1)",
			"INSERT:keyword INTO:keyword VALUES:keyword 1:number"},
		{"a function of a schema",
			"SELECT dbo.Total(1)",
			"SELECT:keyword Total:function 1:number"},
		{"a name that is still being typed",
			"SELECT o. FROM dbo.Orders o",
			"SELECT:keyword FROM:keyword"},
		{"MySQL, known by its backticks",
			"SELECT `a` FROM t WHERE b = \"x\" # note\nLIMIT 5",
			"SELECT:keyword FROM:keyword WHERE:keyword =:operator \"x\":string # note:comment LIMIT:keyword 5:number"},
		{"PostgreSQL, known by its cast",
			"SELECT x::int, $$ a 'b' $$ RETURNING id",
			"SELECT:keyword :::operator int:type $$ a 'b' $$:string RETURNING:keyword"},
	}
	for _, c := range cases {
		if got := shown(c.text, Highlight("sql", "file:///a.sql", c.text, nil)); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", c.name, got, c.want)
		}
	}
}

// In PHP only strings that are SQL are coloured, each word where it is
// written, also after an interpolation and in a second string.
func TestHighlightPHP(t *testing.T) {
	src := `<?php
$title = 'Select an option from the list';
$rows = $db->query("SELECT Id FROM Orders WHERE Id = $id AND Name = 'a'");
$more = 'SELECT 1 ' . 'FROM Lines';
$part = /** @lang SQL */ 'WHERE x = 1';
`
	want := "SELECT:keyword FROM:keyword WHERE:keyword =:operator AND:keyword =:operator 'a':string " +
		"SELECT:keyword 1:number FROM:keyword WHERE:keyword =:operator 1:number"
	if got := shown(src, Highlight("php", "file:///a.php", src, nil)); got != want {
		t.Errorf("\n got  %s\n want %s", got, want)
	}
}

func TestHighlightOtherFiles(t *testing.T) {
	if got := Highlight("ruby", "file:///a.rb", "'SELECT 1 FROM t'", nil); got != nil {
		t.Errorf("a file Troth does not read was coloured: %v", got)
	}
}
