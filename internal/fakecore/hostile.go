package fakecore

import (
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// Hostile values: names and definitions holding HTML, markdown, control and
// direction-changing characters (row X2). The window must show them as text,
// with the controls visible.
var Hostile = struct {
	DBName, SchemaMD, SchemaLink           string
	Script, RLO, Controls, ZeroWidth, Head string
	Img, ArabicMark, C1, Nul, ColumnName   string
	Words                                  string // where the engine's own words belong
	Definition, ErrorText                  string
}{
	DBName:     "Ops<img src=x onerror=alert(1)>",
	SchemaMD:   "**bold**",
	SchemaLink: "[x](javascript:alert(1))",
	Script:     "<script>alert('x')</script>",
	RLO:        "Invoice\u202Egpj.exe",
	Controls:   "bell\u0007tab\tnew\nline\u001b[31m",
	ZeroWidth:  "zero\u200Bwidth\u2066isolate\u2069\uFEFF",
	Head:       "# Heading `code` _em_ <b>b</b>",
	Img:        "<img src=x onerror=alert(2)>",
	ArabicMark: "mark\u061Cand\u200Fend\u200E",
	C1:         "next\u0085line\u2028sep",
	Nul:        "nul\u0000byte",
	ColumnName: "Amount\u202E)'--",
	Words:      "SET\u202ELLUN\u0007",
	Definition: "CREATE VIEW [**bold**].[<script>alert('x')</script>]\r\nAS\r\n" +
		"SELECT '<img src=x onerror=alert(3)>' AS html, -- \u202Eevil comment\r\n" +
		"       '[link](javascript:alert(4))' AS md,\r\n" +
		"       N'bell\u0007 escape\u001b[2J' AS ctl\t-- tab before this\r\n" +
		"FROM dbo.[zero\u200Bwidth];\r\n",
	ErrorText: "Server said: <b>Invalid object</b> \u202Eworks\u202C [click](javascript:x)",
}

// hostileDB adds a database whose names and definitions are hostile (row
// X2), to show that the window renders them as text.
func hostileDB(fake *Fake, conn *fakeConnection, readTime, approvedOn time.Time) {
	hostile := Hostile
	db := conn.addDB("hostile", hostile.DBName, m.EnvDev, m.CoverageFull, approvedOn)
	for _, name := range []string{hostile.Script, hostile.RLO, hostile.Controls, hostile.ZeroWidth, hostile.Head, hostile.Img, hostile.ArabicMark, hostile.C1, hostile.Nul} {
		db.add("dbo", name, m.ClassTable)
	}
	markdownView := db.add(hostile.SchemaMD, hostile.Script, m.ClassView)
	markdownView.def = m.Definition{State: m.DefPresent, Text: hostile.Definition}
	link := db.add(hostile.SchemaLink, hostile.RLO, m.ClassTable)
	link.setDetail(columnsOf(link,
		columnSpec{name: "Id", typ: "int", ident: true},
		columnSpec{name: hostile.ColumnName, typ: "decimal(12,2)", def: present("(N'" + hostile.Img + "')"), defName: "DF_" + hostile.Script},
		columnSpec{name: hostile.Controls, typ: "nvarchar(10)", null: true, collation: hostile.ZeroWidth},
		// Two names that read as three or more when joined without brackets.
		columnSpec{name: "first, second", typ: "int"},
		columnSpec{name: "odd]name", typ: "int"},
	), []m.Index{newIndex(link, 1, hostile.Head, "CLUSTERED", true, true, false, columnPart("Id")),
		newIndex(link, 3, "IX_Joined", hostile.Words, false, false, true, columnPart("first, second"), descendingColumn("odd]name")),
		newIndex(link, 2, hostile.ArabicMark, "NONCLUSTERED", false, false, false, m.IndexPart{Kind: m.PartExpression, Text: "(" + hostile.Img + ")"})},
		[]m.Check{newCheck(link, hostile.C1, m.Definition{State: m.DefPresent, Text: "([" + hostile.ColumnName + "]>(0)) -- " + hostile.Script})},
		[]m.Trigger{newTrigger(link, hostile.Img, hostile.Words, hostile.Words, "DELETE")})
	link.detail.Columns[0].Identity = &m.Identity{Seed: hostile.Words, Increment: hostile.Words}
	link.read(db, readTime)
	var script *fakeObject
	for _, object := range db.objects {
		if object.obj.Name == hostile.Script && object.obj.Schema == "dbo" {
			script = object
		}
	}
	db.addForeignKey(hostile.Head, resolvedEnd(link, hostile.ColumnName), resolvedEnd(script, hostile.Controls))
	key := &db.edges[len(db.edges)-1]
	key.OnDelete, key.OnUpdate = hostile.Words, hostile.Words
	bad := db.add("dbo", hostile.Img+"_failed", m.ClassTable)
	bad.state, bad.outcome, bad.err = api.UnitFailed, "failed", hostile.ErrorText
	bad.mark = api.Mark{Kind: api.MarkPartial, Reasons: []string{hostile.ErrorText}}
	db.notRead = []m.UnreadKind{{Kind: hostile.Img, Count: 3, Note: hostile.RLO}}
	db.loadedAt(readTime)
}
