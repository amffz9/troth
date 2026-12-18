package pgsql

import (
	"strings"
	"testing"

	m "troth/internal/model"
)

// The first step checks, under the lock, the table's catalog row version and
// its columns as they were read.
func TestGuardChecksRowVersionAndColumns(t *testing.T) {
	object := m.Object{Key: m.ObjectKey{ID: "r16384"}, Schema: "public", Name: "Orders", ModifiedHint: "771"}
	columns := []m.Column{{Name: "id", Type: "integer"}, {Name: "it's", Type: "character varying(20)", Nullable: true}}
	text := strings.Join(guard(object, columns, `"public"."Orders"`, "public.Orders"), "\n")
	for _, want := range []string{
		"SET LOCAL lock_timeout = '15s';",
		`LOCK TABLE "public"."Orders" IN ACCESS EXCLUSIVE MODE;`,
		"c.oid = 16384 AND c.xmin::text = '771'",
		"a.attrelid = 16384",
		"IS DISTINCT FROM 'id integer NOT NULL, it''s character varying(20)'",
		"ERRCODE = 'TR001'",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing from\n%s", want, text)
		}
	}
	if lines := guard(m.Object{Key: m.ObjectKey{ID: "x"}}, nil, "t", "t"); len(lines) != 3 {
		t.Errorf("without an id the lock alone: %q", lines)
	}
}
