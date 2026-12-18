// Package dialects finds the dialect that writes structure changes for an
// engine.
package dialects

import (
	"troth/internal/change"
	"troth/internal/dialect/mysql"
	"troth/internal/dialect/pgsql"
	"troth/internal/dialect/sqlite"
	"troth/internal/dialect/tsql"
	m "troth/internal/model"
)

// For returns the dialect of an engine. An empty engine is SQL Server, as in
// model.EngineOf.
func For(engine string) (change.Dialect, bool) {
	switch engine {
	case "", m.EngineSQLServer:
		return tsql.Changes{}, true
	case m.EnginePostgres:
		return pgsql.Changes{}, true
	case m.EngineMySQL:
		return mysql.Changes{}, true
	case m.EngineSQLite:
		return sqlite.Changes{}, true
	}
	return nil, false
}

// Runs reports whether Troth runs the plans of an engine: those marked
// direct, on each engine it writes for. A rebuild script stays a script.
func Runs(engine string) bool {
	_, ok := For(engine)
	return ok
}
