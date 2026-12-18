package engines

import (
	"context"
	"errors"
	"testing"

	m "troth/internal/model"
)

type named struct{ name string }

func (n named) Open(context.Context, m.Profile, string) (m.Conn, error) {
	return nil, errors.New(n.name)
}

func TestEachEngineGetsItsOwnAdapter(t *testing.T) {
	adapter := New(map[string]m.Adapter{m.EngineSQLServer: named{"sqlserver"}, m.EngineSQLite: named{"sqlite"}})
	for engine, want := range map[string]string{"": "sqlserver", m.EngineSQLServer: "sqlserver", m.EngineSQLite: "sqlite"} {
		if _, err := adapter.Open(context.Background(), m.Profile{Engine: engine}, ""); err == nil || err.Error() != want {
			t.Errorf("engine %q was opened by %v, want %s", engine, err, want)
		}
	}
	// An engine without an adapter is refused. It is never tried with another one.
	for _, engine := range []string{m.EnginePostgres, "oracle"} {
		var refused *m.Error
		if _, err := adapter.Open(context.Background(), m.Profile{Engine: engine}, ""); !errors.As(err, &refused) {
			t.Errorf("engine %q: %v", engine, err)
		}
	}
}
