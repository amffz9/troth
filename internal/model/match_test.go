package model

import "testing"

func TestMatchName(t *testing.T) {
	for _, c := range []struct {
		name, needle string
		want         Match
	}{
		{"Orders", "orders", MatchExact},
		{"OrderLines", "order", MatchStart},
		{"OrderLines", "lines", MatchInside},
		{"OrderLines", "customers", NoMatch},
		// Several words, in any order, parted by spaces, % or *.
		{"tblGradePosition", "grade position", MatchInside},
		{"tblGradePosition", "position grade", MatchInside},
		{"tblGradePosition", "tbl%pos", MatchInside},
		{"tblGradePosition", "tbl*grade*", MatchInside},
		{"tblGradePosition", "grade salary", NoMatch},
		// One word with a wildcard is that word.
		{"tblGradePosition", "tbl%", MatchStart},
		{"tblGradePosition", "*position", MatchInside},
		{"tblGradePosition", "%", NoMatch},
		// A name that has a space is still found as it is written.
		{"Order Details", "order details", MatchExact},
	} {
		if got := MatchName(c.name, c.needle); got != c.want {
			t.Errorf("%q for %q: %d, want %d", c.name, c.needle, got, c.want)
		}
	}
	orders := Object{Schema: "dbo", Name: "Orders"}
	if orders.Match("dbo orders") != MatchInside || orders.Match("dbo.orders") != MatchExact || orders.Match("sales orders") != NoMatch {
		t.Error("an object is found by its schema and name as two words")
	}
}
