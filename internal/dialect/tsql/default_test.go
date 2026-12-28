package tsql

import "testing"

func TestSameDefault(t *testing.T) {
	cases := []struct {
		a, b string
		same bool
	}{
		{"(getdate())", "GETDATE()", true},
		{"((0))", "0", true},
		{"('abc')", "'abc'", true},
		{"('abc')", "('ABC')", false},
		{"(N'It''s')", "N'it''s'", false},
		{"(N'It''s')", "n'It''s'", true},
		{"((1))", "((2))", false},
		{"('a b')", "'ab'", false},
		{"('a  b')", "( 'a  b' )", true},
		{"(getdate ( ))", "GETDATE()", true},
	}
	for _, c := range cases {
		if got := sameDefault(c.a, c.b); got != c.same {
			t.Errorf("sameDefault(%q, %q) = %v, want %v", c.a, c.b, got, c.same)
		}
	}
}
