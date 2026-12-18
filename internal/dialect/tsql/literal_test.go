package tsql

import "testing"

// A value is written back so that the server reads the same value, whatever
// language the session has and whatever the text holds.
func TestLiteral(t *testing.T) {
	cases := []struct{ value, columnType, want string }{
		{"42", "int", "42"},
		{"-0.10", "decimal(5,2)", "-0.10"},
		{"1e+20", "float", "1e+20"},
		{"0x00FF", "varbinary(2)", "0x00FF"},
		{"0x", "varbinary(max)", "0x"},
		{"2026-01-31 08:00:00.000", "datetime", "'2026-01-31T08:00:00.000'"},
		{"2026-01-31", "date", "N'2026-01-31'"},
		{"it's", "varchar(20)", "'it''s'"},
		{"Öl", "varchar(20)", "N'Öl'"},
		{"x'; DROP TABLE t; --", "nvarchar(20)", "N'x''; DROP TABLE t; --'"},
		{"1; DROP TABLE t", "int", "N'1; DROP TABLE t'"},
		{"0x12; DROP", "binary(2)", "N'0x12; DROP'"},
		{"01234567-89AB-CDEF-0123-456789ABCDEF", "uniqueidentifier", "N'01234567-89AB-CDEF-0123-456789ABCDEF'"},
	}
	for _, c := range cases {
		if got := Literal(c.value, c.columnType); got != c.want {
			t.Errorf("%s as %s: %s, want %s", c.value, c.columnType, got, c.want)
		}
	}
	if got := FullName("Bill]ing", "dbo", "Orders"); got != "[Bill]]ing].[dbo].[Orders]" {
		t.Errorf("full name: %s", got)
	}
}
