package model

import "testing"

// Overloads share a name: the arguments follow it only where it is shown.
func TestLabelShowsRoutineArguments(t *testing.T) {
	cases := []struct {
		object Object
		want   string
	}{
		{Object{Key: ObjectKey{Class: ClassFunction, Signature: "x integer"}, Name: "f"}, "f(x integer)"},
		{Object{Key: ObjectKey{Class: ClassProcedure, Signature: ""}, Name: "p"}, "p"},
		{Object{Key: ObjectKey{Class: ClassTable}, Name: "orders"}, "orders"},
		// MySQL keeps a constraint's type in Signature; it is no argument list.
		{Object{Key: ObjectKey{Class: ClassConstraint, Signature: "UNIQUE"}, Name: "uq"}, "uq"},
	}
	for _, c := range cases {
		if got := c.object.Label(); got != c.want {
			t.Errorf("%+v: %q, want %q", c.object, got, c.want)
		}
	}
}
