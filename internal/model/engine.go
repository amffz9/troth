package model

// EngineInfo says how an engine differs from the others where the rest of the
// program has to know. What an engine's SQL looks like is not here; that
// belongs to its dialect.
type EngineInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// DefaultPort is offered in a new connection; 0 for an engine without a server.
	DefaultPort int `json:"defaultPort"`
	// FileBased engines open a file. They have no address, login or TLS.
	FileBased bool `json:"fileBased"`
	// Schemas is set when a database holds schemas, and those hold the tables.
	Schemas bool `json:"schemas"`
	// CrossDatabase is set when one statement can name another database of the
	// same server.
	CrossDatabase bool `json:"crossDatabase"`
	// EmptyTables is set when a table or view may have no columns at all, as
	// CREATE TABLE t () makes in PostgreSQL. Elsewhere a read that returns a
	// table without columns is treated as failed.
	EmptyTables bool `json:"emptyTables"`
	// SystemDatabases belong to the engine itself. They are used only when the
	// user names them in the connection.
	SystemDatabases []string `json:"systemDatabases"`
}

var engines = []EngineInfo{
	{ID: EngineSQLServer, Name: "SQL Server", DefaultPort: 1433, Schemas: true, CrossDatabase: true,
		SystemDatabases: []string{"master", "model", "msdb", "tempdb"}},
	// PostgreSQL's "postgres" database is an ordinary one that people use, and
	// its templates accept no connections, so it has none to leave out.
	{ID: EnginePostgres, Name: "PostgreSQL", DefaultPort: 5432, Schemas: true, EmptyTables: true},
	{ID: EngineMySQL, Name: "MySQL or MariaDB", DefaultPort: 3306, CrossDatabase: true,
		SystemDatabases: []string{"mysql", "information_schema", "performance_schema", "sys"}},
	{ID: EngineSQLite, Name: "SQLite", FileBased: true},
}

// Engines lists the engines this program knows, in the order they are offered.
func Engines() []EngineInfo { return append([]EngineInfo(nil), engines...) }

// EngineOf finds an engine by its id. An empty id is SQL Server: profiles
// written before there was a choice have none.
func EngineOf(id string) (EngineInfo, bool) {
	if id == "" {
		id = EngineSQLServer
	}
	for _, engine := range engines {
		if engine.ID == id {
			return engine, true
		}
	}
	return EngineInfo{}, false
}

// IsSystemDatabase reports whether a database of this engine is one of its own.
// Names are compared exactly, as the engines list them.
func (e EngineInfo) IsSystemDatabase(name string) bool {
	for _, system := range e.SystemDatabases {
		if system == name {
			return true
		}
	}
	return false
}
