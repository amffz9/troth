package complete

import (
	"fmt"
	"strings"

	"troth/internal/api"
	"troth/internal/sqltext"
)

// How names are qualified in each dialect. T-SQL writes database.schema.name;
// PostgreSQL schema.name, as a session reads only its own database; MySQL
// database.name, as a database is what other engines call a schema; SQLite
// the name alone, for the tables of the file itself (main).

// fullParts is how many parts a name with its database has, or 0.
func (a *answer) fullParts() int {
	switch a.d {
	case sqltext.TSQL:
		return 3
	case sqltext.MySQL:
		return 2
	}
	return 0
}

// otherTables offers tables after FROM in PostgreSQL, MySQL and SQLite.
func (a *answer) otherTables() {
	path := a.place.path
	if len(path) == 0 {
		a.tablesOf(a.own, "")
		if a.d.Schemas {
			a.schemasOf(a.own)
		}
		if a.d.CrossDatabase {
			a.databases(rankAside, ".")
		}
		for _, with := range a.place.reading.With {
			a.offer(rankExact, with.Name, api.Suggestion{Kind: api.SuggestWith, Label: with.Name, Insert: a.quote(with.Name), Source: "defined in WITH"})
		}
		return
	}
	switch {
	case len(path) > 1:
		a.note("A table's name here has no more than two parts.")
	case a.d == sqltext.PostgreSQL && a.own.hasSchema(path[0]):
		a.tablesOf(a.own, path[0])
	case a.d == sqltext.PostgreSQL:
		a.note(fmt.Sprintf("No schema is called %s, among what was read.", path[0]))
	case a.d == sqltext.MySQL:
		a.tablesOfNamed(path[0], "")
	case strings.EqualFold(path[0], "main"):
		a.tablesOf(a.own, "")
	default:
		a.note("Troth offers the tables of the file itself (main) only.")
	}
}

// placeOf finds the database and schema that a name of a table points to.
func (r resolver) placeOf(parts []string) (*Database, string, string) {
	written := strings.Join(parts, ".")
	d := r.catalog.Dialect
	switch d {
	case sqltext.MySQL:
		switch {
		case len(parts) > 2:
			return nil, "", written + " has more parts than a table's name has in MySQL."
		case len(parts) == 2:
			return r.named(parts[0]), "", ""
		case r.movedTo != "":
			return nil, "", r.unclear(written)
		}
		return r.own, "", ""
	case sqltext.SQLite:
		switch {
		case len(parts) > 2:
			return nil, "", written + " has more parts than a table's name has in SQLite."
		case len(parts) == 2 && !strings.EqualFold(parts[0], "main"):
			return nil, "", fmt.Sprintf("%s is not the file itself (main). Troth knows only main's tables.", parts[0])
		}
		return r.own, "", ""
	case sqltext.PostgreSQL:
		schema := ""
		if len(parts) > 1 {
			schema = parts[len(parts)-2]
		}
		if len(parts) == 3 && r.own != nil && !same(parts[0], r.own.Name) {
			return nil, "", "A PostgreSQL session reads only its own database."
		}
		return r.own, schema, ""
	}
	if len(parts) < 3 && r.movedTo != "" {
		return nil, "", r.unclear(written)
	}
	database, schema := r.own, ""
	if len(parts) > 1 {
		schema = parts[len(parts)-2]
	}
	if len(parts) == 3 {
		database = r.named(parts[0])
	}
	return database, schema, ""
}

func (r resolver) named(name string) *Database { return r.catalog.database(name) }
