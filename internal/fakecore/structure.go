// Changes of structure made in a demo query tab. The made-up server keeps
// ALTER TABLE ... ADD of a column, as it keeps an UPDATE of one row
// (changes.go): within the session's transaction until that is committed, and
// forgotten by a rollback. When the query engine says that a change can be
// seen (StructureChanged), the demo reads the table again: the column joins
// what is held of it, so that its page and completion show it. Other
// statements of structure are answered and change nothing.

package fakecore

import (
	"fmt"
	"strings"

	"troth/internal/api"
	"troth/internal/change"
	m "troth/internal/model"
	"troth/internal/query"
	"troth/internal/sqltext"
)

// addedColumn reads ALTER TABLE [schema.]table ADD [COLUMN] name type
// [NULL | NOT NULL].
func addedColumn(statement sqltext.Statement) (schema, table string, column change.Column, ok bool) {
	tokens := statement.Tokens
	if statement.First != "ALTER" || len(tokens) < 5 || !tokens[1].Is("TABLE") {
		return "", "", change.Column{}, false
	}
	var names []string
	i := 2
	for ; i < len(tokens) && (tokens[i].IsName() || tokens[i].IsOp(".")); i++ {
		if tokens[i].IsName() {
			names = append(names, tokens[i].Name)
		}
	}
	if len(names) == 0 || i >= len(tokens) || !tokens[i].Is("ADD") {
		return "", "", change.Column{}, false
	}
	table, schema = names[len(names)-1], "dbo"
	if len(names) > 1 {
		schema = names[len(names)-2]
	}
	i++
	if i < len(tokens) && tokens[i].Is("COLUMN") {
		i++
	}
	if i+1 >= len(tokens) || !tokens[i].IsName() {
		return "", "", change.Column{}, false
	}
	column = change.Column{Name: tokens[i].Name, Nullable: true}
	var written strings.Builder
	previous := sqltext.Token{}
	for i++; i < len(tokens) && !tokens[i].Is("NULL", "NOT", "DEFAULT", "CONSTRAINT") && !tokens[i].IsOp(";") && !tokens[i].IsOp(","); i++ {
		if previous.Kind == sqltext.Word && tokens[i].Kind == sqltext.Word {
			written.WriteByte(' ')
		}
		written.WriteString(tokens[i].Text)
		previous = tokens[i]
	}
	column.Type = written.String()
	if i+1 < len(tokens) && tokens[i].Is("NOT") && tokens[i+1].Is("NULL") {
		column.Nullable = false
	}
	return schema, table, column, column.Type != ""
}

// tableKey names a table of the made-up server.
func tableKey(database, schema, table string) string {
	return strings.ToLower(database + "\x00" + schema + "\x00" + table)
}

// addColumn answers ALTER TABLE ... ADD: the server keeps it, in the
// session's transaction if one is open.
func (h queryHost) addColumn(conn *fakeConnection, database, schema, table string, column change.Column, changes *sessionChanges) *m.QueryMessage {
	h.fake.mu.Lock()
	var found *fakeObject
	for _, db := range conn.dbs {
		if strings.EqualFold(db.name, database) {
			found = findTable(db, schema, table)
		}
	}
	h.fake.mu.Unlock()
	if found == nil {
		return &m.QueryMessage{Number: 4902, Text: fmt.Sprintf("Cannot find the object \"%s.%s\" because it does not exist or you do not have permissions.", schema, table)}
	}
	changes.addColumn(tableKey(database, schema, table), column)
	return nil
}

// StructureChanged reads again, in the made-up way, the tables whose columns
// the server keeps now.
func (h queryHost) StructureChanged(target query.Target, objects []query.ChangedObject) {
	f := h.fake
	f.mu.Lock()
	defer f.mu.Unlock()
	conn, err := f.conn(target.Ref.Profile)
	if err != nil || uint64(conn.session) != target.Session {
		return
	}
	kept := keptFor(conn)
	for _, object := range objects {
		for _, db := range conn.dbs {
			if !strings.EqualFold(db.name, object.Database) || !db.loaded {
				continue
			}
			table := findTable(db, object.Schema, object.Name)
			columns := kept.takeColumns(tableKey(db.name, object.Schema, object.Name))
			if table == nil || len(columns) == 0 {
				continue
			}
			for _, column := range columns {
				f.applyChange(db, table, change.Change{Kind: change.AddColumn, AddColumn: &column})
			}
			key := table.obj.Key
			f.emit(api.Event{Profile: conn.profile.ID, Database: db.id})
			f.emit(api.Event{Profile: conn.profile.ID, Database: db.id, Key: &key})
		}
	}
}
