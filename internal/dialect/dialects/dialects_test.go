package dialects

import (
	"testing"

	"troth/internal/change"
	m "troth/internal/model"
)

// Every engine Troth connects to has a dialect that lists every operation,
// with words for each that is not direct.
func TestEveryEngineHasADialect(t *testing.T) {
	for _, engine := range []string{"", m.EngineSQLServer, m.EnginePostgres, m.EngineMySQL, m.EngineSQLite} {
		d, ok := For(engine)
		if !ok {
			t.Fatalf("no dialect for %q", engine)
		}
		if len(d.Types()) == 0 {
			t.Errorf("%s: no types", engine)
		}
		for _, kind := range change.Kinds {
			support := change.SupportOf(d, kind)
			if support.Mark != change.Direct && support.Note == "" {
				t.Errorf("%s %s: %s without a reason", engine, kind, support.Mark)
			}
		}
	}
	if _, ok := For("oracle"); ok {
		t.Errorf("a dialect for an unknown engine")
	}
	if !Runs("") || !Runs(m.EngineSQLServer) || !Runs(m.EnginePostgres) || !Runs(m.EngineMySQL) || !Runs(m.EngineSQLite) || Runs("oracle") {
		t.Errorf("Runs")
	}
}
