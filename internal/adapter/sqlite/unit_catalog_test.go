package sqlite

import (
	"slices"
	"strings"
	"testing"

	"troth/internal/model"
)

func TestTwoFilesWithTheSameTableStayApart(t *testing.T) {
	first := openConn(t, newFile(t, "same.db", "CREATE TABLE t(a INTEGER)"))
	second := openConn(t, newFile(t, "same.db", "CREATE TABLE t(b TEXT, c TEXT)"))

	server, databases, err := first.Server(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(databases) != 1 || databases[0].Name != "same.db" || server.ServerName != first.path || server.Version == "" || !server.CanListAll || server.Principal == "" {
		t.Fatalf("server: %+v %+v", server, databases)
	}
	stampA, err := first.Probe(testContext(t), refOf(first))
	if err != nil {
		t.Fatal(err)
	}
	stampB, err := second.Probe(testContext(t), refOf(second))
	if err != nil {
		t.Fatal(err)
	}
	if stampA.Evidence.Name != stampB.Evidence.Name {
		t.Fatalf("both files are named same.db: %q %q", stampA.Evidence.Name, stampB.Evidence.Name)
	}
	if stampA.Evidence.CreateDate == stampB.Evidence.CreateDate || stampA.Evidence.ServerName == stampB.Evidence.ServerName {
		t.Fatalf("two files have one identity: %+v %+v", stampA.Evidence, stampB.Evidence)
	}

	a, b := names(t, first), names(t, second)
	columnsOf := func(found model.NamesAndEdges) []string {
		var out []string
		for _, column := range found.Outlines[objectNamed(t, found, "t").Key].Columns {
			out = append(out, column.Name)
		}
		return out
	}
	if got := columnsOf(a); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("first file's t: %v", got)
	}
	if got := columnsOf(b); !slices.Equal(got, []string{"b", "c"}) {
		t.Fatalf("second file's t: %v", got)
	}
	if len(a.Schemas) != 0 || objectNamed(t, a, "t").Schema != "" {
		t.Fatalf("SQLite has no schema level: %+v", a.Schemas)
	}
}

func TestTheFileIsTheSameAfterAChangeInPlace(t *testing.T) {
	path := newFile(t, "change.db", "CREATE TABLE t(a)")
	c := openConn(t, path)
	before, err := c.Probe(testContext(t), refOf(c))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := openRaw(t, path, "rw").Exec("CREATE TABLE u(b)"); err != nil {
		t.Fatal(err)
	}
	after, err := c.Probe(testContext(t), refOf(c))
	if err != nil {
		t.Fatal(err)
	}
	if before.Evidence != after.Evidence {
		t.Fatalf("a change in place made another database: %+v %+v", before.Evidence, after.Evidence)
	}
	if _, _, err := c.Names(testContext(t), model.DatabaseRef{ID: "db1", Name: "other.db"}); kindOf(err) != model.ErrNotFound {
		t.Fatalf("another database name: %v", err)
	}
}

func TestTableKinds(t *testing.T) {
	c := openConn(t, newFile(t, "kinds.db",
		"CREATE TABLE plain(a INTEGER PRIMARY KEY AUTOINCREMENT, b TEXT)",
		"CREATE TABLE wr(k TEXT PRIMARY KEY, v BLOB) WITHOUT ROWID",
		"CREATE TABLE st(i INTEGER, r REAL, x ANY) STRICT",
		"INSERT INTO plain(b) VALUES ('x')",
	))
	found := names(t, c)
	for _, name := range []string{"plain", "wr", "st", "sqlite_sequence"} {
		objectNamed(t, found, name)
	}
	plain := detail(t, c, model.ClassTable, "plain")
	if property(plain, "table type") != "rowid table" {
		t.Fatalf("plain: %+v", plain.Properties)
	}
	a := columnNamed(t, plain, "a")
	if a.Identity == nil || a.Nullable || a.Type != "INTEGER" {
		t.Fatalf("AUTOINCREMENT column: %+v", a)
	}
	if index := indexNamed(t, plain, "PRIMARY KEY (rowid)"); !index.PrimaryKey || len(index.Parts) != 1 || index.Parts[0].Text != "a" {
		t.Fatalf("rowid primary key: %+v", index)
	}
	if got := detail(t, c, model.ClassTable, "wr"); property(got, "table type") != "WITHOUT ROWID" {
		t.Fatalf("WITHOUT ROWID: %+v", got.Properties)
	}
	if got := detail(t, c, model.ClassTable, "st"); !strings.HasPrefix(property(got, "STRICT"), "yes") || columnNamed(t, got, "x").Type != "ANY" {
		t.Fatalf("STRICT: %+v", got.Properties)
	}
	if got := detail(t, c, model.ClassTable, "sqlite_sequence"); property(got, "kept by SQLite") == "" {
		t.Fatalf("sqlite_sequence: %+v", got.Properties)
	}
}

func TestVirtualTable(t *testing.T) {
	path := filepathFor(t, "virtual.db")
	if _, err := openRaw(t, path, "rwc").Exec("CREATE VIRTUAL TABLE docs USING fts5(title, body)"); err != nil {
		if strings.Contains(err.Error(), "no such module") {
			t.Skip("this build of SQLite has no fts5: " + err.Error())
		}
		t.Fatal(err)
	}
	c := openConn(t, path)
	found := names(t, c)
	objectNamed(t, found, "docs")
	objectNamed(t, found, "docs_content") // a shadow table
	got := detail(t, c, model.ClassTable, "docs")
	if property(got, "table type") != "virtual table" || property(got, "module") != "fts5" || property(got, "module arguments") != "title, body" {
		t.Fatalf("virtual table: %+v", got.Properties)
	}
	var visible []string
	for _, column := range got.Columns {
		visible = append(visible, column.Name)
	}
	if !slices.Contains(visible, "title") || !slices.Contains(visible, "body") {
		t.Fatalf("columns: %v", visible)
	}
	if !hasLine(got.NotShown, "hidden") {
		t.Fatalf("fts5's hidden columns are not said: %v", got.NotShown)
	}
	if shadow := detail(t, c, model.ClassTable, "docs_content"); !strings.HasPrefix(property(shadow, "table type"), "shadow") {
		t.Fatalf("shadow: %+v", shadow.Properties)
	}
	columns, _, err := c.SecondSource(testContext(t), refOf(c))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(columns, func(n model.NamedColumn) bool { return n.Object == "docs" && n.Column == "body" }) {
		t.Fatalf("second source lacks docs.body: %+v", columns)
	}
}

func TestGeneratedColumns(t *testing.T) {
	c := openConn(t, newFile(t, "generated.db",
		"CREATE TABLE g(a INTEGER NOT NULL DEFAULT 4, b AS (a * 2), c TEXT GENERATED ALWAYS AS (upper(a)) STORED, d TEXT COLLATE NOCASE, e)",
	))
	got := detail(t, c, model.ClassTable, "g")
	a := columnNamed(t, got, "a")
	if a.Nullable || a.Default.State != model.DefPresent || a.Default.Text != "4" || a.Computed.State != model.DefAbsent {
		t.Fatalf("a: %+v", a)
	}
	b := columnNamed(t, got, "b")
	if b.Computed.State != model.DefPresent || b.Computed.Text != "(a * 2)" || b.Persisted || b.Type != "" {
		t.Fatalf("virtual generated b: %+v", b)
	}
	cc := columnNamed(t, got, "c")
	if cc.Computed.State != model.DefPresent || cc.Computed.Text != "(upper(a))" || !cc.Persisted || cc.Type != "TEXT" {
		t.Fatalf("stored generated c: %+v", cc)
	}
	if d := columnNamed(t, got, "d"); d.Collation != "NOCASE" {
		t.Fatalf("collation: %+v", d)
	}
	if e := columnNamed(t, got, "e"); e.Type != "" || !e.Nullable || e.Ordinal != 5 {
		t.Fatalf("column without a type: %+v", e)
	}
	found := names(t, c)
	outline := found.Outlines[objectNamed(t, found, "g").Key]
	if len(outline.Columns) != 5 || !outline.Columns[1].Computed || !outline.Columns[0].HasDefault {
		t.Fatalf("outline: %+v", outline)
	}
	columns, _, err := c.SecondSource(testContext(t), refOf(c))
	if err != nil {
		t.Fatal(err)
	}
	var second []string
	for _, column := range columns {
		second = append(second, column.Column+":"+column.Type)
	}
	if !slices.Equal(second, []string{"a:INTEGER", "b:", "c:TEXT", "d:TEXT", "e:"}) {
		t.Fatalf("second source: %v", second)
	}
}

func TestIndexes(t *testing.T) {
	c := openConn(t, newFile(t, "indexes.db",
		"CREATE TABLE t(id INTEGER PRIMARY KEY, name TEXT UNIQUE, a INT, b INT)",
		"CREATE INDEX t_lower ON t(lower(name), a)",
		"CREATE INDEX t_partial ON t(a) WHERE a > 0 AND b IS NOT NULL",
		"CREATE INDEX t_desc ON t(a DESC, b)",
		"CREATE INDEX t_nocase ON t(name COLLATE NOCASE)",
	))
	got := detail(t, c, model.ClassTable, "t")
	lower := indexNamed(t, got, "t_lower")
	if len(lower.Parts) != 2 || lower.Parts[0].Kind != model.PartExpression || lower.Parts[0].Text != "lower(name)" || lower.Parts[1].Kind != model.PartColumn || lower.Parts[1].Text != "a" {
		t.Fatalf("expression index: %+v", lower.Parts)
	}
	partial := indexNamed(t, got, "t_partial")
	if partial.Filter.State != model.DefPresent || partial.Filter.Text != "a > 0 AND b IS NOT NULL" {
		t.Fatalf("partial index: %+v", partial.Filter)
	}
	desc := indexNamed(t, got, "t_desc")
	if len(desc.Parts) != 2 || !desc.Parts[0].Descending || desc.Parts[1].Descending {
		t.Fatalf("descending index: %+v", desc.Parts)
	}
	if nocase := indexNamed(t, got, "t_nocase"); len(nocase.Parts) != 1 || nocase.Parts[0].Collation != "NOCASE" || nocase.Parts[0].Kind != model.PartColumn {
		t.Fatalf("collation of t_nocase: %+v", nocase.Parts)
	}
	var unique *model.Index
	for i, index := range got.Indexes {
		if strings.HasPrefix(index.Name, "sqlite_autoindex_") {
			unique = &got.Indexes[i]
		}
	}
	if unique == nil || !unique.Unique || !unique.UniqueConstraint {
		t.Fatalf("UNIQUE constraint's index: %+v", got.Indexes)
	}
	sources, _, err := c.Sources(testContext(t), refOf(c), []model.ObjectKey{
		{Class: model.ClassIndex, ID: unique.Name},
		{Class: model.ClassIndex, ID: "t_partial"},
		{Class: model.ClassTable, ID: "T"}, // as SQLite compares names
		{Class: model.ClassView, ID: "nothere"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if sources[0].Err != nil || sources[0].Source.Definition.State != model.DefAbsent {
		t.Fatalf("automatic index source: %+v", sources[0])
	}
	if sources[1].Source.Definition.Text != "CREATE INDEX t_partial ON t(a) WHERE a > 0 AND b IS NOT NULL" {
		t.Fatalf("index source: %+v", sources[1])
	}
	if sources[2].Source.Object.Name != "t" || !strings.HasPrefix(sources[2].Source.Definition.Text, "CREATE TABLE t(") {
		t.Fatalf("table source: %+v", sources[2])
	}
	wantKind(t, sources[3].Err, model.ErrNotFound)

	found := names(t, c)
	keys := found.Outlines[objectNamed(t, found, "t").Key].Keys
	var keyNames []string
	for _, key := range keys {
		keyNames = append(keyNames, key.Name)
	}
	if slices.Contains(keyNames, "t_lower") || slices.Contains(keyNames, "t_partial") || !slices.Contains(keyNames, "t_desc") {
		t.Fatalf("outline keys: %v", keyNames)
	}
}

func TestForeignKeys(t *testing.T) {
	c := openConn(t, newFile(t, "keys.db",
		"CREATE TABLE parent(id INTEGER PRIMARY KEY, code TEXT UNIQUE)",
		"CREATE TABLE child(id INTEGER PRIMARY KEY, p INTEGER REFERENCES parent(id) ON DELETE CASCADE, q REFERENCES parent, r REFERENCES nothere(x), s REFERENCES parent(missing))",
	))
	found := names(t, c)
	edges := map[string]model.Edge{}
	for _, edge := range found.Edges {
		edges[strings.Join(edge.From.Columns, ",")] = edge
		if edge.From.State != model.EndResolved || edge.From.Key != objectNamed(t, found, "child").Key || edge.Key.Parent != "child" || edge.Trusted {
			t.Fatalf("from end: %+v", edge)
		}
	}
	if len(edges) != 4 {
		t.Fatalf("edges: %+v", found.Edges)
	}
	if p := edges["p"]; p.To.State != model.EndResolved || p.To.Key != objectNamed(t, found, "parent").Key || p.OnDelete != "CASCADE" || !slices.Equal(p.To.Columns, []string{"id"}) {
		t.Fatalf("p: %+v", p)
	}
	if q := edges["q"]; q.To.State != model.EndResolved || !slices.Equal(q.To.Columns, []string{"id"}) || !strings.Contains(q.To.Reason, "primary key") {
		t.Fatalf("a key that names no columns: %+v", q)
	}
	if r := edges["r"]; r.To.State != model.EndMissing || r.To.Name != "nothere" || r.To.Key != (model.ObjectKey{}) {
		t.Fatalf("a key to a missing table: %+v", r)
	}
	if s := edges["s"]; s.To.State != model.EndMissing || !strings.Contains(s.To.Reason, "missing") {
		t.Fatalf("a key to a missing column: %+v", s)
	}
	got := detail(t, c, model.ClassTable, "child")
	if len(got.ForeignKeys) != 4 {
		t.Fatalf("detail foreign keys: %+v", got.ForeignKeys)
	}
	for _, key := range got.ForeignKeys {
		if _, ok := edges[strings.Trim(strings.SplitN(key.ID, ")", 2)[0], `("`)]; !ok {
			t.Fatalf("detail key %q is not an edge", key.ID)
		}
	}
}

func TestOddNames(t *testing.T) {
	odd := "q\"uote\nline"
	c := openConn(t, newFile(t, "odd names.db",
		"CREATE TABLE [x y](a)",
		"CREATE TABLE `b``q`(a)",
		`CREATE TABLE "q""uote`+"\n"+`line"("col ""1""" INT, [select] TEXT)`,
		`CREATE VIEW "v;w" AS SELECT "col ""1""" + 1 AS "n;1" FROM "q""uote`+"\n"+`line"`,
		`CREATE TRIGGER "tr""1" AFTER INSERT ON "q""uote`+"\n"+`line" BEGIN SELECT ';'; END`,
	))
	found := names(t, c)
	for _, name := range []string{"x y", "b`q", odd, "v;w", `tr"1`} {
		objectNamed(t, found, name)
	}
	got := detail(t, c, model.ClassTable, odd)
	if got.Object.Name != odd || columnNamed(t, got, `col "1"`).Type != "INT" || columnNamed(t, got, "select").Type != "TEXT" {
		t.Fatalf("odd table: %+v", got)
	}
	if len(got.Triggers) != 1 || got.Triggers[0].Name != `tr"1` || got.Triggers[0].Timing != "AFTER" || !slices.Equal(got.Triggers[0].Events, []string{"INSERT"}) {
		t.Fatalf("trigger: %+v", got.Triggers)
	}
	view := detail(t, c, model.ClassView, "v;w")
	if len(view.Columns) != 1 || view.Columns[0].Name != "n;1" {
		t.Fatalf("view: %+v", view.Columns)
	}
	trigger := detail(t, c, model.ClassTrigger, `tr"1`)
	if property(trigger, "table") != odd || property(trigger, "timing") != "AFTER" {
		t.Fatalf("trigger detail: %+v", trigger.Properties)
	}
	key, resolution, err := c.Resolve(testContext(t), refOf(c), model.QualifiedName{Name: "X Y"})
	if err != nil || resolution != model.ResolvedFound || key.ID != "x y" {
		t.Fatalf("resolve: %+v %s %v", key, resolution, err)
	}
	if _, resolution, _ := c.Resolve(testContext(t), refOf(c), model.QualifiedName{Schema: "other", Name: "x y"}); resolution != model.ResolvedNotVisible {
		t.Fatalf("another schema: %s", resolution)
	}
	columns, _, err := c.SecondSource(testContext(t), refOf(c))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(columns, func(n model.NamedColumn) bool {
		return n.Object == odd && n.Column == `col "1"` && n.Type == "INT" && n.Ordinal == 1
	}) {
		t.Fatalf("second source: %+v", columns)
	}
}

func TestBrokenViewIsNamedNotFailed(t *testing.T) {
	path := newFile(t, "broken.db", "CREATE TABLE t(a)", "CREATE VIEW v AS SELECT a FROM t")
	if _, err := openRaw(t, path, "rw").Exec("DROP TABLE t"); err != nil {
		t.Fatal(err)
	}
	c := openConn(t, path)
	found := names(t, c)
	objectNamed(t, found, "v")
	if len(found.NotRead) != 1 || !strings.Contains(found.NotRead[0].Note, "v") {
		t.Fatalf("not read: %+v", found.NotRead)
	}
	_, _, err := c.Detail(testContext(t), refOf(c), model.ObjectKey{Class: model.ClassView, ID: "v"})
	wantKind(t, err, model.ErrOther)
}

func TestDetailsLimits(t *testing.T) {
	c := openConn(t, newFile(t, "limits.db", "CREATE TABLE t(a)"))
	keys := make([]model.ObjectKey, model.MaxObjectsPerRead+1)
	for i := range keys {
		keys[i] = model.ObjectKey{Class: model.ClassTable, ID: "t"}
	}
	if _, _, err := c.Details(testContext(t), refOf(c), keys); err == nil {
		t.Fatal("more objects than one read takes")
	}
	if _, _, err := c.Details(testContext(t), refOf(c), []model.ObjectKey{{Class: model.ClassColumn, ID: "a"}}); err == nil {
		t.Fatal("a column key")
	}
	results, evidence, err := c.Details(testContext(t), refOf(c), keys[:3])
	if err != nil || len(results) != 3 || results[2].Evidence != evidence || !evidence.PassesMatched {
		t.Fatalf("details: %v %+v", err, results)
	}
}

func TestChecksAndOddKeys(t *testing.T) {
	path := newFile(t, "checks.db",
		"CREATE TABLE c(a INT CHECK (a > 0), b INT, CONSTRAINT \"both\" CHECK (a < b), PRIMARY KEY (a, b))",
		"CREATE TABLE r(x INTEGER PRIMARY KEY DESC, y)",
		"CREATE TABLE nokey(v)",
	)
	raw := openRaw(t, path, "rw")
	var odd []string
	for _, statement := range []string{"CREATE INDEX twice ON c(a, a)", "CREATE INDEX onrowid ON r(rowid)", "CREATE INDEX withrowid ON r(y, _rowid_)"} {
		if _, err := raw.Exec(statement); err == nil {
			odd = append(odd, statement)
		}
	}
	raw.Close()
	t.Logf("SQLite took: %v", odd)
	c := openConn(t, path)
	got := detail(t, c, model.ClassTable, "c")
	if len(got.Checks) != 2 || got.Checks[0].Definition.Text != "(a > 0)" || got.Checks[1].Name != "both" || got.Checks[1].Definition.Text != "(a < b)" {
		t.Fatalf("checks: %+v", got.Checks)
	}
	primary := 0
	for _, index := range got.Indexes {
		if index.PrimaryKey {
			primary++
			if len(index.Parts) != 2 {
				t.Fatalf("primary key: %+v", index)
			}
		}
	}
	if primary != 1 {
		t.Fatalf("indexes: %+v", got.Indexes)
	}
	r := detail(t, c, model.ClassTable, "r")
	// INTEGER PRIMARY KEY DESC is not the rowid, and a primary key of a
	// rowid table that is not the rowid takes NULL (a quirk SQLite keeps).
	if x := columnNamed(t, r, "x"); !x.Nullable || x.Identity != nil {
		t.Fatalf("x: %+v", x)
	}
	if len(r.Indexes) != 1 || !r.Indexes[0].PrimaryKey || !strings.HasPrefix(r.Indexes[0].Name, "sqlite_autoindex_") {
		t.Fatalf("r's key: %+v", r.Indexes)
	}
	nokey := detail(t, c, model.ClassTable, "nokey")
	for _, index := range nokey.Indexes {
		if index.PrimaryKey {
			t.Fatalf("a rowid table without a declared key: %+v", nokey.Indexes)
		}
	}
	names(t, c)
}
