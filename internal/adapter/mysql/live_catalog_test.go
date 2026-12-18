package mysql

import (
	"slices"
	"strings"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

// Server lists the databases with their evidence, the system ones last, and
// says who the login is.
func TestLiveServer(t *testing.T) {
	forEngines(t, func(t *testing.T, container *testkit.Container, mariaDB bool) {
		database := newDB(t, container)
		conn := openRoot(t, container)
		info, databases, err := conn.Server(withTimeout(t, 30*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if !info.IsSysadmin || !info.CanListAll || info.Principal != "root@%" || info.TLSState == "" || info.CertSHA256 == "" {
			t.Errorf("server info %+v", info)
		}
		if strings.Contains(info.Edition, "MariaDB") != mariaDB {
			t.Errorf("edition %q", info.Edition)
		}
		var names []string
		for _, d := range databases {
			names = append(names, d.Name)
			if d.GUID == nil || !strings.HasSuffix(*d.GUID, "/"+d.Name) || d.CreateDate != notRecorded || d.State != "ONLINE" {
				t.Errorf("evidence of %s: %+v", d.Name, d)
			}
		}
		at := slices.Index(names, database)
		if at < 0 {
			t.Fatalf("%s not listed in %v", database, names)
		}
		for _, system := range []string{"mysql", "information_schema", "performance_schema"} {
			if i := slices.Index(names, system); i < at {
				t.Errorf("system database %s at %d, before %s at %d: %v", system, i, database, at, names)
			}
		}
		stamp, err := conn.Probe(withTimeout(t, 30*time.Second), dbRef(database))
		if err != nil || stamp.Evidence.Name != database || stamp.Coverage != model.CoverageFull || stamp.Principal != "root@%" {
			t.Errorf("probe: %+v %v", stamp, err)
		}
		if _, err := conn.Probe(withTimeout(t, 30*time.Second), dbRef("no_such_db")); kindOf(err) != model.ErrNotFound {
			t.Errorf("probe of a missing database: %v", err)
		}
	})
}

// The same table name in two databases stays apart: each read lists and
// describes its own, and nothing of one is filed under the other.
func TestLiveSameNameTwoDatabases(t *testing.T) {
	forEngines(t, func(t *testing.T, container *testkit.Container, mariaDB bool) {
		first, second := newDB(t, container), newDB(t, container)
		pool := admin(t, container, "")
		adminExec(t, pool,
			"CREATE TABLE `"+first+"`.orders (id int PRIMARY KEY, a_only varchar(10))",
			"CREATE TABLE `"+second+"`.orders (id bigint PRIMARY KEY, b_only date, b_two int)",
			"CREATE TABLE `"+second+"`.only_second (x int)",
		)
		conn := openRoot(t, container)
		for _, c := range []struct {
			database string
			columns  []string
			absent   string
		}{
			{first, []string{"id", "a_only"}, "only_second"},
			{second, []string{"id", "b_only", "b_two"}, ""},
		} {
			listing, evidence := readNames(t, conn, c.database)
			if evidence.Stamp.Coverage != model.CoverageFull {
				t.Errorf("root's coverage is %s", evidence.Stamp.Coverage)
			}
			orders := mustFind(t, listing, "orders", model.ClassTable)
			if orders.Key.Namespace != c.database || orders.Schema != "" || len(listing.Schemas) != 0 {
				t.Errorf("orders of %s: %+v, schemas %v", c.database, orders, listing.Schemas)
			}
			var outline []string
			for _, column := range listing.Outlines[orders.Key].Columns {
				outline = append(outline, column.Name)
			}
			if !slices.Equal(outline, c.columns) {
				t.Errorf("outline of %s.orders: %v, want %v", c.database, outline, c.columns)
			}
			if c.absent != "" {
				if _, listed := find(listing, c.absent, model.ClassTable); listed {
					t.Errorf("%s lists %s of the other database", c.database, c.absent)
				}
			}
			detail := readDetail(t, conn, c.database, orders.Key)
			var columns []string
			for _, column := range detail.Columns {
				columns = append(columns, column.Name)
			}
			if !slices.Equal(columns, c.columns) || detail.Object.Key != orders.Key {
				t.Errorf("detail of %s.orders: %v %+v", c.database, columns, detail.Object.Key)
			}
		}
		// A key of the second database asked of the first is not found there.
		listing, _ := readNames(t, conn, second)
		only := mustFind(t, listing, "only_second", model.ClassTable)
		if _, _, err := conn.Detail(withTimeout(t, 30*time.Second), dbRef(first), only.Key); kindOf(err) != model.ErrNotFound {
			t.Errorf("only_second asked of %s: %v", first, err)
		}
	})
}

// Columns: types, defaults on both engines' notations, generated columns,
// identity, on-update and comments.
func TestLiveColumns(t *testing.T) {
	forEngines(t, func(t *testing.T, container *testkit.Container, mariaDB bool) {
		database := newDB(t, container)
		adminExec(t, admin(t, container, database), `CREATE TABLE t (
  id int unsigned NOT NULL AUTO_INCREMENT PRIMARY KEY,
  z int NOT NULL DEFAULT 0,
  s varchar(20) COLLATE utf8mb4_bin DEFAULT 'it''s \\ here' COMMENT 'a comment',
  e varchar(20) DEFAULT (concat('a', 'b')),
  ts timestamp(3) NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  d decimal(12,2) DEFAULT 1.50,
  b varbinary(4) DEFAULT 'ab',
  n int NULL,
  g_virtual int AS (z * 2) VIRTUAL,
  g_stored varchar(30) AS (concat(s, 'x')) STORED
)`)
		conn := openRoot(t, container)
		listing, _ := readNames(t, conn, database)
		table := mustFind(t, listing, "t", model.ClassTable)
		detail := readDetail(t, conn, database, table.Key)
		byName := map[string]model.Column{}
		for _, column := range detail.Columns {
			byName[column.Name] = column
			if column.Key.Parent != "t" || column.Key.ID != column.Name || column.Key.Class != model.ClassColumn {
				t.Errorf("column key %+v", column.Key)
			}
		}
		expressionDefault := "(concat(_utf8mb4'a',_utf8mb4'b'))"
		timestamp := "CURRENT_TIMESTAMP(3)"
		decimalDefault, bytesDefault, textDefault := "1.50", "0x6162", `'it\'s \\ here'`
		virtual, stored := "(`z` * 2)", "concat(`s`,_utf8mb4'x')"
		if mariaDB {
			expressionDefault, timestamp, bytesDefault = "concat('a','b')", "current_timestamp(3)", "x'6162'"
			textDefault = `'it''s \\ here'` // MariaDB keeps the default as SQL text, quotes doubled
			virtual, stored = "`z` * 2", "concat(`s`,'x')"
		}
		for name, want := range map[string]model.Definition{
			"id": absent, "z": present("0"), "s": present(textDefault), "e": present(expressionDefault),
			"ts": present(timestamp), "d": present(decimalDefault), "b": present(bytesDefault), "n": absent,
			"g_virtual": absent,
		} {
			if got := byName[name].Default; got != want {
				t.Errorf("default of %s: %+v, want %+v", name, got, want)
			}
		}
		if c := byName["id"]; c.Identity == nil || c.Type != "int unsigned" && c.Type != "int(10) unsigned" || c.Nullable {
			t.Errorf("id: %+v", c)
		}
		if c := byName["s"]; c.Collation != "utf8mb4_bin" {
			t.Errorf("s: %+v", c)
		}
		if c := byName["g_virtual"]; c.Computed != present(virtual) || c.Persisted {
			t.Errorf("g_virtual: %+v", c)
		}
		if c := byName["g_stored"]; c.Computed != present(stored) || !c.Persisted {
			t.Errorf("g_stored: %+v", c)
		}
		properties := map[string]string{}
		for _, p := range detail.Properties {
			properties[p.Name] = p.Value
		}
		if !strings.EqualFold(properties["Column ts: on update"], "CURRENT_TIMESTAMP(3)") || properties["Column s: comment"] != "a comment" {
			t.Errorf("properties %v", properties)
		}
		if id := byName["id"]; id.Identity == nil || id.Identity.Seed != "" || id.Identity.Numbering != autoIncrementNumbering {
			t.Errorf("AUTO_INCREMENT is not said to number from the table's counter: %+v", id.Identity)
		}
		outline := listing.Outlines[table.Key]
		if len(outline.Columns) != 10 || !outline.Columns[0].Identity || !outline.Columns[8].Computed || !outline.Columns[1].HasDefault || outline.Columns[7].HasDefault {
			t.Errorf("outline %+v", outline.Columns)
		}
	})
}

// Indexes: the primary key, prefix and descending parts, a functional part
// (MySQL), an invisible or ignored index; checks and triggers.
func TestLiveIndexesChecksTriggers(t *testing.T) {
	forEngines(t, func(t *testing.T, container *testkit.Container, mariaDB bool) {
		database := newDB(t, container)
		statements := []string{
			"CREATE TABLE t (id int PRIMARY KEY, a varchar(50), b int, CONSTRAINT positive CHECK (b > 0), UNIQUE KEY ua (a(10), b DESC))",
			"CREATE INDEX hidden ON t (b)",
			"CREATE TABLE log (x int)",
			"CREATE TRIGGER t_ai AFTER INSERT ON t FOR EACH ROW INSERT INTO log VALUES (NEW.id)",
			"CREATE TRIGGER t_ai2 AFTER INSERT ON t FOR EACH ROW FOLLOWS t_ai INSERT INTO log VALUES (NEW.id + 1)",
		}
		if mariaDB {
			statements = append(statements, "ALTER TABLE t ALTER INDEX hidden IGNORED")
		} else {
			statements = append(statements, "ALTER TABLE t ALTER INDEX hidden INVISIBLE", "CREATE INDEX fx ON t ((b * 2), a)")
		}
		adminExec(t, admin(t, container, database), statements...)
		conn := openRoot(t, container)
		listing, _ := readNames(t, conn, database)
		table := mustFind(t, listing, "t", model.ClassTable)
		trigger := mustFind(t, listing, "t_ai", model.ClassTrigger)
		if trigger.Key.Parent != "t" || trigger.Key.Created == "" {
			t.Errorf("trigger key %+v", trigger.Key)
		}
		check := mustFind(t, listing, "positive", model.ClassConstraint)
		if check.Key.Parent != "t" || check.Key.Signature != "CHECK" {
			t.Errorf("check key %+v", check.Key)
		}
		detail := readDetail(t, conn, database, table.Key)
		indexes := map[string]model.Index{}
		for _, index := range detail.Indexes {
			indexes[index.Name] = index
		}
		if pk := indexes["PRIMARY"]; !pk.PrimaryKey || !pk.Unique || len(pk.Parts) != 1 || pk.Parts[0] != (model.IndexPart{Kind: model.PartColumn, Text: "id"}) {
			t.Errorf("primary key %+v", pk)
		}
		ua := indexes["ua"]
		if !ua.UniqueConstraint || len(ua.Parts) != 2 || ua.Parts[0] != (model.IndexPart{Kind: model.PartColumn, Text: "a", PrefixLength: 10}) ||
			ua.Parts[1] != (model.IndexPart{Kind: model.PartColumn, Text: "b", Descending: true}) {
			t.Errorf("ua %+v", ua)
		}
		if !mariaDB {
			fx := indexes["fx"]
			if len(fx.Parts) != 2 || fx.Parts[0] != (model.IndexPart{Kind: model.PartExpression, Text: "((`b` * 2))"}) || fx.Parts[1].Text != "a" {
				t.Errorf("fx %+v", fx)
			}
		}
		properties := map[string]string{}
		for _, p := range detail.Properties {
			properties[p.Name] = p.Value
		}
		if properties["Index hidden"] == "" {
			t.Errorf("the invisible index is not said to be: %v", properties)
		}
		if len(detail.Checks) != 1 || detail.Checks[0].Name != "positive" || detail.Checks[0].Definition.State != model.DefPresent ||
			!strings.Contains(detail.Checks[0].Definition.Text, "`b` > 0") || detail.Checks[0].Key != check.Key {
			t.Errorf("checks %+v", detail.Checks)
		}
		if len(detail.Triggers) != 2 || detail.Triggers[0].Timing != "AFTER" || !slices.Equal(detail.Triggers[0].Events, []string{"INSERT"}) || detail.Triggers[0].Key != trigger.Key {
			t.Errorf("triggers %+v", detail.Triggers)
		}
		if properties["Trigger t_ai2: order"] == "" {
			t.Errorf("trigger order not given: %v", properties)
		}
		triggerDetail := readDetail(t, conn, database, trigger.Key)
		if triggerDetail.Object.Key != trigger.Key {
			t.Errorf("trigger detail %+v", triggerDetail.Object)
		}
		checkDetail := readDetail(t, conn, database, check.Key)
		if checkDetail.Object.Key != check.Key {
			t.Errorf("check detail %+v", checkDetail.Object)
		}
		outline := listing.Outlines[table.Key]
		if len(outline.Keys) != 2 || !outline.Keys[0].Primary || outline.Keys[1].Name != "ua" || !slices.Equal(outline.Keys[1].Columns, []string{"a", "b"}) {
			t.Errorf("outline keys %+v", outline.Keys)
		}
	})
}

// Foreign keys: within the database, into another database (outside the
// scope, named), and to a table that does not exist (missing).
func TestLiveForeignKeys(t *testing.T) {
	forEngines(t, func(t *testing.T, container *testkit.Container, mariaDB bool) {
		database, other := newDB(t, container), newDB(t, container)
		pool := admin(t, container, database)
		adminExec(t, pool,
			"CREATE TABLE `"+other+"`.parent (id int PRIMARY KEY)",
			"CREATE TABLE p2 (id int PRIMARY KEY)",
			"CREATE TABLE child (id int PRIMARY KEY, o int, s int, g int, "+
				"CONSTRAINT fk_other FOREIGN KEY (o) REFERENCES `"+other+"`.parent (id), "+
				"CONSTRAINT fk_same FOREIGN KEY (s) REFERENCES p2 (id) ON DELETE CASCADE)",
		)
		conn := openRoot(t, container)
		// The missing target needs foreign_key_checks off on the session that
		// adds the key, so it goes on one connection.
		session, err := pool.Conn(withTimeout(t, time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		defer session.Close()
		for _, statement := range []string{"SET foreign_key_checks = 0", "ALTER TABLE child ADD CONSTRAINT fk_gone FOREIGN KEY (g) REFERENCES gone (id)", "SET foreign_key_checks = 1"} {
			if _, err := session.ExecContext(withTimeout(t, time.Minute), statement); err != nil {
				t.Fatal(err)
			}
		}
		listing, _ := readNames(t, conn, database)
		edges := map[string]model.Edge{}
		for _, edge := range listing.Edges {
			edges[edge.Name] = edge
		}
		child := mustFind(t, listing, "child", model.ClassTable)
		p2 := mustFind(t, listing, "p2", model.ClassTable)
		if e := edges["fk_same"]; e.From.Key != child.Key || e.To.State != model.EndResolved || e.To.Key != p2.Key || e.OnDelete != "CASCADE" ||
			!slices.Equal(e.From.Columns, []string{"s"}) || !slices.Equal(e.To.Columns, []string{"id"}) || e.Key.Parent != "child" || e.From.ObjectID != "child" {
			t.Errorf("fk_same %+v", e)
		}
		if e := edges["fk_other"]; e.To.State != model.EndOutsideScope || e.To.Database != other || e.To.Schema != "" || e.To.Name != "parent" || e.To.Key != (model.ObjectKey{}) {
			t.Errorf("fk_other %+v", e)
		}
		if e := edges["fk_gone"]; e.To.State != model.EndMissing || e.To.Name != "gone" {
			t.Errorf("fk_gone %+v", e)
		}
		if _, listed := find(listing, "fk_same", model.ClassConstraint); !listed {
			t.Errorf("fk_same is not a listed constraint")
		}
		detail := readDetail(t, conn, database, child.Key)
		var keys []string
		for _, fk := range detail.ForeignKeys {
			keys = append(keys, fk.Name)
		}
		slices.Sort(keys)
		if !slices.Equal(keys, []string{"fk_gone", "fk_other", "fk_same"}) {
			t.Errorf("foreign keys of child %v", keys)
		}
	})
}

// Views, routines and triggers have their SHOW CREATE text; a table's text is
// the server's CREATE TABLE.
func TestLiveSources(t *testing.T) {
	forEngines(t, func(t *testing.T, container *testkit.Container, mariaDB bool) {
		database := newDB(t, container)
		adminExec(t, admin(t, container, database),
			"CREATE TABLE t (id int PRIMARY KEY, CONSTRAINT c1 CHECK (id < 100))",
			"CREATE VIEW v AS SELECT id FROM t",
			"CREATE PROCEDURE p(IN a int, OUT b int) BEGIN SET b = a * 2; END",
			"CREATE FUNCTION f(a int) RETURNS int DETERMINISTIC RETURN a + 1",
			"CREATE PROCEDURE f() BEGIN END", // a procedure with the function's name
			"CREATE TRIGGER tr BEFORE INSERT ON t FOR EACH ROW SET NEW.id = NEW.id",
		)
		conn := openRoot(t, container)
		listing, _ := readNames(t, conn, database)
		var keys []model.ObjectKey
		for _, want := range []struct {
			name  string
			class model.Class
			text  string
		}{
			{"t", model.ClassTable, "CREATE TABLE `t`"},
			{"v", model.ClassView, "VIEW `" + database + "`.`v` AS select"},
			{"p", model.ClassProcedure, "PROCEDURE `p`(IN a int, OUT b int)"},
			{"f", model.ClassFunction, "FUNCTION `f`(a int) RETURNS int"},
			{"f", model.ClassProcedure, "PROCEDURE `f`()"},
			{"tr", model.ClassTrigger, "BEFORE INSERT ON "}, // MariaDB keeps the trigger's text as written, MySQL quotes names
			{"c1", model.ClassConstraint, "CHECK ("},
		} {
			object := mustFind(t, listing, want.name, want.class)
			keys = append(keys, object.Key)
			source := readSource(t, conn, database, object.Key)
			if source.Definition.State != model.DefPresent || !strings.Contains(source.Definition.Text, want.text) || source.Object.Key != object.Key {
				t.Errorf("source of %s %s: %+v", want.class, want.name, source)
			}
		}
		results, evidence, err := conn.Sources(withTimeout(t, time.Minute), dbRef(database), keys)
		if err != nil || !evidence.PassesMatched || len(results) != len(keys) {
			t.Fatalf("sources: %v %+v", err, evidence)
		}
		for i, result := range results {
			if result.Err != nil || result.Source.Object.Key != keys[i] || !result.Evidence.PassesMatched {
				t.Errorf("sources[%d]: %+v", i, result)
			}
		}
		pk := mustFind(t, listing, "PRIMARY", model.ClassConstraint)
		if source := readSource(t, conn, database, pk.Key); source.Definition.State != model.DefAbsent {
			t.Errorf("primary key source %+v", source)
		}
		function := mustFind(t, listing, "f", model.ClassFunction)
		detail := readDetail(t, conn, database, function.Key)
		if len(detail.Parameters) != 2 || detail.Parameters[0].Ordinal != 0 || !detail.Parameters[0].Output || detail.Parameters[1].Name != "a" {
			t.Errorf("parameters of f: %+v", detail.Parameters)
		}
		key, resolution, err := conn.Resolve(withTimeout(t, 30*time.Second), dbRef(database), model.QualifiedName{Name: "v"})
		if err != nil || resolution != model.ResolvedFound || key != mustFind(t, listing, "v", model.ClassView).Key {
			t.Errorf("resolve v: %v %v %+v", err, resolution, key)
		}
		if _, resolution, err := conn.Resolve(withTimeout(t, 30*time.Second), dbRef(database), model.QualifiedName{Name: "f"}); err != nil || resolution != model.ResolvedCannotTell {
			t.Errorf("resolve f, a procedure and a function: %v %v", err, resolution)
		}
		if _, resolution, err := conn.Resolve(withTimeout(t, 30*time.Second), dbRef(database), model.QualifiedName{Name: "nothing"}); err != nil || resolution != model.ResolvedNotVisible {
			t.Errorf("resolve nothing: %v %v", err, resolution)
		}
		columns, evidence, err := conn.SecondSource(withTimeout(t, 30*time.Second), dbRef(database))
		if err != nil || !evidence.PassesMatched || len(columns) != 2 {
			t.Errorf("second source: %v %+v %+v", err, evidence, columns)
		}
	})
}
