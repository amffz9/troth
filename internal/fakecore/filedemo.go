// Made-up data for an engine without schemas or other databases: one SQLite
// file, connected and read, so that the window can be seen and tested with
// names that have no schema. It is part of NewDemo, not of New.

package fakecore

import (
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// AddFileDemo adds the connection "notebook": the SQLite file notes.db with the
// tables notes and tags, a foreign key between them, and a view.
func AddFileDemo(f *Fake) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	readTime := now.Add(-2 * time.Minute).Truncate(time.Second)
	path := "/home/demo/notes.db"
	conn := f.addConn(m.Profile{ID: "p-notes", AllowChanges: true, Label: "notebook", Colour: "green", Glyph: "nT",
		Engine: m.EngineSQLite, File: path},
		api.Connected, now.Add(-5*time.Minute), "", &m.ServerInfo{ServerName: path, Version: "3.50.4", TLSState: "A file: no network.", CanListAll: true})

	db := conn.addDB("notes", "notes.db", m.CoverageFull, time.Date(2026, 12, 1, 8, 0, 0, 0, time.Local))
	db.known.GUID, db.observed.GUID = nil, nil
	db.strength = "limited: the file's identity in the file system"
	tags := db.add("", "tags", m.ClassTable)
	tags.setDetail(columnsOf(tags, columnSpec{name: "id", typ: "INTEGER"}, columnSpec{name: "label", typ: "TEXT"}),
		[]m.Index{newIndex(tags, 1, "sqlite_autoindex_tags_1", "", true, true, false, columnPart("id"))}, nil, nil)
	tags.read(db, readTime)
	notes := db.add("", "notes", m.ClassTable)
	notes.setDetail(columnsOf(notes,
		columnSpec{name: "id", typ: "INTEGER"},
		columnSpec{name: "body", typ: "TEXT"},
		columnSpec{name: "tag_id", typ: "INTEGER"},
	), []m.Index{newIndex(notes, 1, "sqlite_autoindex_notes_1", "", true, true, false, columnPart("id"))}, nil, nil)
	notes.read(db, readTime)
	db.add("", "tagged_notes", m.ClassView)
	db.addForeignKey(`("tag_id") REFERENCES "tags" ("id")`, resolvedEnd(notes, "tag_id"), resolvedEnd(tags, "id"))
	db.loadedAt(readTime)
}
