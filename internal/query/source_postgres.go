package query

import (
	"fmt"
	"strings"

	m "troth/internal/model"
	"troth/internal/sqltext"
)

// A PostgreSQL session looks up a table written without its schema along its
// search_path. A change to a row is written with the schema, so the table
// that Troth finds for the name must be the one the server read, or the
// change would reach the table of that name in another schema.
//
// Troth knows the session's search path as it was when the batch began
// (m.QueryPlace.SearchPath) and follows it. That proves the table only for
// the first statement of the batch: a statement before it can set another
// path. And it proves nothing while the session has temporary tables, which
// come before every other table of the same name and which Troth does not
// read.

// schemasOfSearchPath returns the schemas to look a bare PostgreSQL name up
// in, or nil for another engine or an unknown path. pg_catalog and the
// schema of temporary tables hold no table that Troth lists.
func (in where) schemasOfSearchPath() []string {
	if in.target.dialect().Text() != sqltext.PostgreSQL || in.searchPath == nil {
		return nil
	}
	schemas := []string{}
	for _, schema := range in.searchPath {
		if schema != "pg_catalog" && !isTemporarySchema(schema) {
			schemas = append(schemas, schema)
		}
	}
	return schemas
}

func isTemporarySchema(schema string) bool { return strings.HasPrefix(schema, "pg_temp") }

// unprovenWhy says why a table that was found for a bare PostgreSQL name is
// not proven to be the one the server read, or "". Its rows are then shown
// but not changed.
func (in where) unprovenWhy(source *sqltext.Source, object m.Object) string {
	if in.target.dialect().Text() != sqltext.PostgreSQL || len(source.Parts) > 1 {
		return ""
	}
	why := ""
	switch {
	case in.searchPath == nil:
		why = "Troth does not know this session's search_path at this point of the text"
	case !in.isFirstInBatch:
		why = "a statement before it in the same text can change where such a name is looked up"
	case containsTemporarySchema(in.searchPath):
		why = "this session has temporary tables, which come before any other table of the same name"
	default:
		return ""
	}
	return fmt.Sprintf("The SELECT names %s without its schema, and %s. Write %s to change its rows.",
		object.Name, why, objectShown(object.Schema, object.Name))
}

func containsTemporarySchema(searchPath []string) bool {
	for _, schema := range searchPath {
		if isTemporarySchema(schema) {
			return true
		}
	}
	return false
}
