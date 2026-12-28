package query

import (
	"strings"
	"testing"

	m "troth/internal/model"
)

// A PostgreSQL table written without its schema is found along the session's
// search_path, which Troth does not read. Its rows are shown with their
// source, but not changed: the change could reach another schema's table.
func TestBarePostgresNameIsNotChanged(t *testing.T) {
	w, _, id := salesWorld(t)
	w.set(func() { w.kind = m.EnginePostgres })

	bare := w.run(id, "SELECT * FROM Orders").Run.Results[0]
	if bare.Source == nil {
		t.Fatalf("no source: %s", bare.NoSource)
	}
	if !strings.Contains(bare.Source.Fixed, "search_path") || !strings.Contains(bare.Source.Fixed, "dbo.Orders") {
		t.Errorf("a bare name can be changed, or the reason does not say what to write: %q", bare.Source.Fixed)
	}

	full := w.run(id, "SELECT * FROM dbo.Orders").Run.Results[0]
	if full.Source == nil || full.Source.Fixed != "" {
		t.Errorf("a name with its schema cannot be changed: %+v %s", full.Source, full.NoSource)
	}
}

// Two columns that differ only in capitals are never told apart by guessing.
func TestCapitalsTwin(t *testing.T) {
	twin := m.Outline{Columns: []m.OutlineColumn{{Name: "id"}, {Name: "Code"}, {Name: "code"}}}
	if got := capitalsTwin(twin); got != "Code and code" {
		t.Errorf("capitalsTwin = %q", got)
	}
	plain := m.Outline{Columns: []m.OutlineColumn{{Name: "id"}, {Name: "Code"}}}
	if got := capitalsTwin(plain); got != "" {
		t.Errorf("capitalsTwin of distinct names = %q", got)
	}
}
