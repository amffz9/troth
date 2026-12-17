package mssql

import (
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

// C1: dbo.Orders with different columns in two databases on one server.
func TestC1SameNameTwoDatabases(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbA, dbB := newDB(t, container, ""), newDB(t, container, "")
		adminExec(t, admin(t, container, dbA), "CREATE TABLE dbo.Orders (A int NOT NULL, B nvarchar(10) NULL)")
		adminExec(t, admin(t, container, dbB), "CREATE TABLE dbo.Orders (X bigint NOT NULL, Y date NULL, Z bit NOT NULL)")
		conn := openSA(t, container)
		expected{"dbo.Orders": {"A int notnull", "B nvarchar(10) null"}}.check(t, conn, dbA)
		expected{"dbo.Orders": {"X bigint notnull", "Y date null", "Z bit notnull"}}.check(t, conn, dbB)
		// Keys carry the database entry, so the two can never collide.
		listingA, _ := readNames(t, conn, dbA)
		listingB, _ := readNames(t, conn, dbB)
		keyA := mustFind(t, listingA, "dbo", "Orders", model.ClassTable).Key
		keyB := mustFind(t, listingB, "dbo", "Orders", model.ClassTable).Key
		if keyA == keyB {
			t.Fatalf("keys collide: %+v", keyA)
		}
	})
}

// C2: dbo.Orders and sales.Orders in one database.
func TestC2SameNameTwoSchemas(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminExec(t, admin(t, container, dbName), "CREATE SCHEMA sales",
			"CREATE TABLE dbo.Orders (A int NOT NULL)",
			"CREATE TABLE sales.Orders (S1 int NOT NULL, S2 money NULL)")
		conn := openSA(t, container)
		expected{
			"dbo.Orders":   {"A int notnull"},
			"sales.Orders": {"S1 int notnull", "S2 money null"},
		}.check(t, conn, dbName)
	})
}

// C3: case-sensitive database with Orders and orders. V3 (adapter half):
// each name resolved by the server returns the listed key.
func TestC3CaseSensitive(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "Latin1_General_CS_AS")
		adminExec(t, admin(t, container, dbName), "CREATE TABLE dbo.Orders (Upper1 int NOT NULL)", "CREATE TABLE dbo.orders (lower1 int NULL, lower2 int NULL)")
		conn := openSA(t, container)
		expected{
			"dbo.Orders": {"Upper1 int notnull"},
			"dbo.orders": {"lower1 int null", "lower2 int null"},
		}.check(t, conn, dbName)
		listing, _ := readNames(t, conn, dbName)
		for _, tableName := range []string{"Orders", "orders"} {
			resolvedKey, res, err := conn.Resolve(withTimeout(t, 30*time.Second), dbRef(dbName), model.QualifiedName{Schema: "dbo", Name: tableName})
			if err != nil || res != model.ResolvedFound {
				t.Fatalf("resolve %s: %v %v", tableName, res, err)
			}
			if resolvedKey != mustFind(t, listing, "dbo", tableName, model.ClassTable).Key {
				t.Errorf("resolve %s returned another key", tableName)
			}
		}
		_, res, err := conn.Resolve(withTimeout(t, 30*time.Second), dbRef(dbName), model.QualifiedName{Schema: "dbo", Name: "ORDERS"})
		if err != nil || res != model.ResolvedNotVisible {
			t.Errorf("ORDERS resolved in a case-sensitive database: %v %v", res, err)
		}
	})
}

// C4: drop and recreate a table with the same name: new key; the old key's
// detail is gone.
func TestC4DropRecreate(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminDB := admin(t, container, dbName)
		adminExec(t, adminDB, "CREATE TABLE dbo.Orders (A int NOT NULL)")
		conn := openSA(t, container)
		listingBefore, _ := readNames(t, conn, dbName)
		old := mustFind(t, listingBefore, "dbo", "Orders", model.ClassTable).Key
		adminExec(t, adminDB, "DROP TABLE dbo.Orders", "CREATE TABLE dbo.Orders (B int NOT NULL)")
		listingAfter, _ := readNames(t, conn, dbName)
		newKey := mustFind(t, listingAfter, "dbo", "Orders", model.ClassTable).Key
		if newKey == old {
			t.Fatalf("recreated table has the old key %+v", old)
		}
		objectDetail, evidence, err := conn.Detail(withTimeout(t, 30*time.Second), dbRef(dbName), old)
		switch {
		case err != nil:
			var modelErr *model.Error
			if !asModelError(err, &modelErr) || modelErr.Kind != model.ErrNotFound {
				t.Fatalf("old key: %v", err)
			}
		case objectDetail.Object.Key == old:
			t.Fatalf("old key still returns detail: %+v (passes %v)", objectDetail.Object, evidence.PassesMatched)
		default:
			t.Logf("old id was reused by %+v; the returned key differs, so the core refuses to attach it", objectDetail.Object.Key)
		}
		expected{"dbo.Orders": {"B int notnull"}}.check(t, conn, dbName)
	})
}

// C5: move dbo.Orders to sales, then refresh: one node, under sales.
func TestC5MoveSchema(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminDB := admin(t, container, dbName)
		adminExec(t, adminDB, "CREATE SCHEMA sales", "CREATE TABLE dbo.Orders (A int NOT NULL)")
		conn := openSA(t, container)
		listingBefore, _ := readNames(t, conn, dbName)
		key := mustFind(t, listingBefore, "dbo", "Orders", model.ClassTable).Key
		adminExec(t, adminDB, "ALTER SCHEMA sales TRANSFER dbo.Orders")
		expected{"sales.Orders": {"A int notnull"}}.check(t, conn, dbName)
		listingAfter, _ := readNames(t, conn, dbName)
		if object := mustFind(t, listingAfter, "sales", "Orders", model.ClassTable); object.Key != key {
			t.Errorf("moved table changed key: %+v -> %+v", key, object.Key)
		}
		objectDetail := readDetail(t, conn, dbName, key)
		if objectDetail.Object.Schema != "sales" {
			t.Errorf("detail reports schema %q", objectDetail.Object.Schema)
		}
	})
}

// C6: rename a table: one node, same key, new name.
func TestC6Rename(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminDB := admin(t, container, dbName)
		adminExec(t, adminDB, "CREATE TABLE dbo.Orders (A int NOT NULL)")
		conn := openSA(t, container)
		listingBefore, _ := readNames(t, conn, dbName)
		key := mustFind(t, listingBefore, "dbo", "Orders", model.ClassTable).Key
		adminExec(t, adminDB, "EXEC sp_rename 'dbo.Orders', 'Orders2'")
		expected{"dbo.Orders2": {"A int notnull"}}.check(t, conn, dbName)
		listingAfter, _ := readNames(t, conn, dbName)
		if object := mustFind(t, listingAfter, "dbo", "Orders2", model.ClassTable); object.Key != key {
			t.Errorf("renamed table changed key: %+v -> %+v", key, object.Key)
		}
		if objectDetail := readDetail(t, conn, dbName, key); objectDetail.Object.Name != "Orders2" {
			t.Errorf("detail by the old key reports name %q", objectDetail.Object.Name)
		}
	})
}

const c9DDL = `CREATE TABLE dbo.Customers (Id int NOT NULL CONSTRAINT PK_Customers PRIMARY KEY, Code nchar(8) NOT NULL CONSTRAINT UQ_Customers_Code UNIQUE, Region int NOT NULL);
CREATE TABLE dbo.Regions (Id int NOT NULL, Sub int NOT NULL, CONSTRAINT PK_Regions PRIMARY KEY (Id, Sub));
CREATE TABLE dbo.Orders (
  Id bigint IDENTITY(1,1) NOT NULL CONSTRAINT PK_Orders PRIMARY KEY,
  Number nvarchar(20) NOT NULL CONSTRAINT UQ_Orders_Number UNIQUE,
  CustomerId int NOT NULL CONSTRAINT FK_Orders_Customer REFERENCES dbo.Customers(Id),
  RegionId int NULL, RegionSub int NULL,
  CreatedAt datetime2(3) NOT NULL CONSTRAINT DF_Orders_Created DEFAULT (sysutcdatetime()),
  ClosedAt datetime2(3) NULL,
  Total decimal(12,2) NOT NULL CONSTRAINT DF_Orders_Total DEFAULT (0),
  Twice AS (Total * 2),
  CONSTRAINT CK_Orders_Total CHECK (Total >= 0),
  CONSTRAINT CK_Orders_Dates CHECK (ClosedAt IS NULL OR ClosedAt >= CreatedAt),
  CONSTRAINT FK_Orders_Region FOREIGN KEY (RegionId, RegionSub) REFERENCES dbo.Regions (Id, Sub) ON DELETE SET NULL);
CREATE INDEX IX_Orders_Customer ON dbo.Orders (CustomerId, CreatedAt DESC) INCLUDE (Total, Number);
CREATE INDEX IX_Orders_Open ON dbo.Orders (CreatedAt) WHERE ClosedAt IS NULL;
CREATE INDEX IX_Orders_Region ON dbo.Orders (RegionId, RegionSub);
CREATE UNIQUE INDEX UX_Orders_CustNum ON dbo.Orders (CustomerId, Number);
CREATE TABLE dbo.OrderLines (OrderId bigint NOT NULL CONSTRAINT FK_Lines_Order REFERENCES dbo.Orders(Id) ON DELETE CASCADE, Line int NOT NULL, CONSTRAINT PK_OrderLines PRIMARY KEY (OrderId, Line));`

// C9: a table with many indexes, keys, checks and foreign keys: no repeated
// column or part, compared with the test's own model.
func TestC9ManyParts(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminExec(t, admin(t, container, dbName), c9DDL)
		conn := openSA(t, container)
		listing, _ := readNames(t, conn, dbName)
		object := mustFind(t, listing, "dbo", "Orders", model.ClassTable)
		objectDetail := readDetail(t, conn, dbName, object.Key)

		wantCols := "Id bigint, Number nvarchar(20), CustomerId int, RegionId int, RegionSub int, CreatedAt datetime2(3), ClosedAt datetime2(3), Total decimal(12,2), Twice decimal(14,2)"
		var cols []string
		for _, col := range objectDetail.Columns {
			cols = append(cols, col.Name+" "+col.Type)
		}
		if strings.Join(cols, ", ") != wantCols {
			t.Errorf("columns\n got  %s\n want %s", strings.Join(cols, ", "), wantCols)
		}
		byName := map[string]model.Column{}
		for _, col := range objectDetail.Columns {
			byName[col.Name] = col
		}
		if byName["Id"].Identity == nil || byName["Id"].Identity.Seed != "1" {
			t.Errorf("identity: %+v", byName["Id"].Identity)
		}
		if byName["Twice"].Computed.State != model.DefPresent || byName["CreatedAt"].Default.Text != "(sysutcdatetime())" || byName["ClosedAt"].Default.State != model.DefAbsent {
			t.Errorf("computed/default: %+v %+v %+v", byName["Twice"].Computed, byName["CreatedAt"].Default, byName["ClosedAt"].Default)
		}

		wantIdx := map[string]string{
			"PK_Orders":          "Id",
			"UQ_Orders_Number":   "Number",
			"IX_Orders_Customer": "CustomerId,CreatedAt DESC,+Total,+Number",
			"IX_Orders_Open":     "CreatedAt",
			"IX_Orders_Region":   "RegionId,RegionSub",
			"UX_Orders_CustNum":  "CustomerId,Number",
		}
		seenIdx := map[string]bool{}
		for _, index := range objectDetail.Indexes {
			if seenIdx[index.Key.ID] {
				t.Errorf("index key %s repeats", index.Key.ID)
			}
			seenIdx[index.Key.ID] = true
			var parts []string
			for _, part := range index.Parts {
				partText := part.Text
				if part.Kind != model.PartColumn {
					t.Errorf("part kind %s in %s", part.Kind, index.Name)
				}
				if part.Descending {
					partText += " DESC"
				}
				if part.Included {
					partText = "+" + partText
				}
				parts = append(parts, partText)
			}
			got := strings.Join(parts, ",")
			if want, ok := wantIdx[index.Name]; !ok || got != want {
				t.Errorf("index %s parts %q, want %q", index.Name, got, want)
			}
			delete(wantIdx, index.Name)
			if index.Name == "IX_Orders_Open" && (index.Filter.State != model.DefPresent || index.Filter.Text != "([ClosedAt] IS NULL)") {
				t.Errorf("filter %+v", index.Filter)
			}
			if index.Name == "PK_Orders" && !index.PrimaryKey || index.Name == "UQ_Orders_Number" && !index.UniqueConstraint {
				t.Errorf("key flags on %s", index.Name)
			}
		}
		if len(wantIdx) > 0 {
			t.Errorf("indexes missing: %v", wantIdx)
		}
		var checks []string
		for _, check := range objectDetail.Checks {
			checks = append(checks, check.Name+"="+check.Definition.Text)
		}
		if strings.Join(checks, ";") != "CK_Orders_Total=([Total]>=(0));CK_Orders_Dates=([ClosedAt] IS NULL OR [ClosedAt]>=[CreatedAt])" {
			t.Errorf("checks %v", checks)
		}

		// Foreign keys in both directions from the names unit.
		var out, incoming []string
		for _, edge := range listing.Edges {
			edgeText := fmt.Sprintf("%s:%s(%s)->%s(%s)", edge.Name, edge.From.Name, strings.Join(edge.From.Columns, ","), edge.To.Name, strings.Join(edge.To.Columns, ","))
			if edge.From.State != model.EndResolved || edge.To.State != model.EndResolved {
				t.Errorf("unresolved end with sa: %s", edgeText)
			}
			if edge.From.Key == object.Key {
				out = append(out, edgeText)
			}
			if edge.To.Key == object.Key {
				incoming = append(incoming, edgeText)
			}
		}
		wantOut := "FK_Orders_Customer:Orders(CustomerId)->Customers(Id) FK_Orders_Region:Orders(RegionId,RegionSub)->Regions(Id,Sub)"
		if strings.Join(out, " ") != wantOut {
			t.Errorf("outgoing %v", out)
		}
		if strings.Join(incoming, " ") != "FK_Lines_Order:OrderLines(OrderId)->Orders(Id)" {
			t.Errorf("incoming %v", incoming)
		}
	})
}

// C11 (adapter half of Verify): the second source agrees with the detail for
// every table and view, every listed name resolves to its listed key, the
// probe agrees with the read stamp, and a planted error is caught by the same
// comparison.
func TestC11VerifyAdapterHalf(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminExec(t, admin(t, container, dbName), c9DDL, "CREATE SCHEMA sales", "CREATE VIEW sales.vOrders AS SELECT Id, Total FROM dbo.Orders",
			"CREATE TYPE dbo.Money2 FROM decimal(18,4) NOT NULL", "CREATE TABLE sales.T2 (M dbo.Money2, N sysname NULL, X xml NULL, G geography NULL, V varchar(max) NULL)")
		conn := openSA(t, container)
		listing, evidence := readNames(t, conn, dbName)
		second, _, err := conn.SecondSource(withTimeout(t, 30*time.Second), dbRef(dbName))
		if err != nil {
			t.Fatal(err)
		}
		secondSourceColumns := map[string][]string{}
		for _, secondColumn := range second {
			objectName := secondColumn.Schema + "." + secondColumn.Object
			secondSourceColumns[objectName] = append(secondSourceColumns[objectName], fmt.Sprintf("%d %s %s", secondColumn.Ordinal, secondColumn.Column, secondColumn.Type))
		}
		details := map[string][]string{}
		for _, object := range listing.Objects {
			if object.Key.Class != model.ClassTable && object.Key.Class != model.ClassView {
				continue
			}
			objectDetail := readDetail(t, conn, dbName, object.Key)
			objectName := object.Schema + "." + object.Name
			for _, col := range objectDetail.Columns {
				details[objectName] = append(details[objectName], fmt.Sprintf("%d %s %s", col.Ordinal, col.Name, col.Type))
			}
			key, res, err := conn.Resolve(withTimeout(t, 30*time.Second), dbRef(dbName), model.QualifiedName{Schema: object.Schema, Name: object.Name})
			if err != nil || res != model.ResolvedFound || key != object.Key {
				t.Errorf("V3 %s: %v %v %+v", objectName, res, err, key)
			}
		}
		compare := func(left, right map[string][]string) []string {
			var diffs []string
			for objectName, columns := range left {
				if strings.Join(columns, "|") != strings.Join(right[objectName], "|") {
					diffs = append(diffs, fmt.Sprintf("%s: %v vs %v", objectName, columns, right[objectName]))
				}
			}
			for objectName := range right {
				if _, ok := left[objectName]; !ok {
					diffs = append(diffs, objectName+" only in the second source")
				}
			}
			return diffs
		}
		if differences := compare(details, secondSourceColumns); len(differences) > 0 {
			t.Errorf("V4 disagreements:\n%s", strings.Join(differences, "\n"))
		}
		// A planted adapter error must be caught by the same comparison.
		planted := map[string][]string{}
		for objectName, columns := range details {
			planted[objectName] = append([]string(nil), columns...)
		}
		planted["dbo.Orders"][1] = "2 Number nvarchar(21)"
		if differences := compare(planted, secondSourceColumns); len(differences) != 1 {
			t.Errorf("planted error not caught exactly once: %v", differences)
		}
		stamp, err := conn.Probe(withTimeout(t, 30*time.Second), dbRef(dbName))
		if err != nil || stamp.Evidence.Name != evidence.Header.Evidence.Name || *stamp.Evidence.GUID != *evidence.Header.Evidence.GUID || stamp.Evidence.CreateDate != evidence.Header.Evidence.CreateDate {
			t.Errorf("V6 probe %+v vs read %+v (%v)", stamp.Evidence, evidence.Header.Evidence, err)
		}
	})
}

// C12: random create, rename, move and drop against the test's model.
func TestC12RandomOperations(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminDB := admin(t, container, dbName)
		adminExec(t, adminDB, "CREATE SCHEMA sales")
		conn := openSA(t, container)
		type tbl struct {
			schema, name string
			cols         []string
			key          model.ObjectKey
		}
		live := map[string]*tbl{} // "schema.name"
		rng := rand.New(rand.NewSource(12))
		next := 0
		keyOf := func(schema, name string) model.ObjectKey {
			listing, _ := readNames(t, conn, dbName)
			return mustFind(t, listing, schema, name, model.ClassTable).Key
		}
		pick := func() *tbl {
			for _, table := range live {
				return table
			}
			return nil
		}
		for step := 0; step < 40; step++ {
			operation := rng.Intn(4)
			if len(live) == 0 {
				operation = 0
			}
			switch operation {
			case 0:
				next++
				schema := []string{"dbo", "sales"}[rng.Intn(2)]
				name := fmt.Sprintf("T%d", next)
				ncol := 1 + rng.Intn(4)
				var defs, cols []string
				for i := 0; i < ncol; i++ {
					defs = append(defs, fmt.Sprintf("C%d int NOT NULL", i))
					cols = append(cols, fmt.Sprintf("C%d int notnull", i))
				}
				adminExec(t, adminDB, fmt.Sprintf("CREATE TABLE %s.%s (%s)", schema, name, strings.Join(defs, ", ")))
				table := &tbl{schema: schema, name: name, cols: cols}
				table.key = keyOf(schema, name)
				for _, object := range live {
					if object.key == table.key {
						t.Fatalf("new table got an existing key")
					}
				}
				live[schema+"."+name] = table
			case 1:
				table := pick()
				next++
				newName := fmt.Sprintf("R%d", next)
				adminExec(t, adminDB, fmt.Sprintf("EXEC sp_rename '%s.%s', '%s'", table.schema, table.name, newName))
				delete(live, table.schema+"."+table.name)
				table.name = newName
				live[table.schema+"."+table.name] = table
				if currentKey := keyOf(table.schema, table.name); currentKey != table.key {
					t.Fatalf("rename changed the key")
				}
			case 2:
				table := pick()
				targetSchema := map[string]string{"dbo": "sales", "sales": "dbo"}[table.schema]
				adminExec(t, adminDB, fmt.Sprintf("ALTER SCHEMA %s TRANSFER %s.%s", targetSchema, table.schema, table.name))
				delete(live, table.schema+"."+table.name)
				table.schema = targetSchema
				live[table.schema+"."+table.name] = table
				if currentKey := keyOf(table.schema, table.name); currentKey != table.key {
					t.Fatalf("move changed the key")
				}
			case 3:
				table := pick()
				adminExec(t, adminDB, fmt.Sprintf("DROP TABLE %s.%s", table.schema, table.name))
				delete(live, table.schema+"."+table.name)
			}
			exp := expected{}
			for name, table := range live {
				exp[name] = table.cols
			}
			exp.check(t, conn, dbName)
			if t.Failed() {
				t.Fatalf("model differs after step %d (op %d)", step, operation)
			}
		}
	})
}

// C13: trigger-only, default-only, index-only and foreign-key-only edits,
// then refresh: each appears.
func TestC13SmallEdits(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminDB := admin(t, container, dbName)
		adminExec(t, adminDB, "CREATE TABLE dbo.P (Id int NOT NULL PRIMARY KEY)", "CREATE TABLE dbo.T (Id int NOT NULL, PId int NULL, V int NULL)")
		conn := openSA(t, container)
		listing, _ := readNames(t, conn, dbName)
		key := mustFind(t, listing, "dbo", "T", model.ClassTable).Key

		adminExec(t, adminDB, "CREATE TRIGGER dbo.trg_T ON dbo.T AFTER INSERT, UPDATE AS SET NOCOUNT ON;")
		objectDetail := readDetail(t, conn, dbName, key)
		if len(objectDetail.Triggers) != 1 || objectDetail.Triggers[0].Name != "trg_T" || strings.Join(objectDetail.Triggers[0].Events, ",") != "INSERT,UPDATE" || objectDetail.Triggers[0].Timing != "AFTER" {
			t.Errorf("trigger: %+v", objectDetail.Triggers)
		}
		listing, _ = readNames(t, conn, dbName)
		if object := mustFind(t, listing, "dbo", "trg_T", model.ClassTrigger); object.Key.Parent != key.ID {
			t.Errorf("trigger parent %q", object.Key.Parent)
		}

		adminExec(t, adminDB, "ALTER TABLE dbo.T ADD CONSTRAINT DF_T_V DEFAULT (42) FOR V")
		objectDetail = readDetail(t, conn, dbName, key)
		if objectDetail.Columns[2].Default.Text != "((42))" || objectDetail.Columns[2].DefaultName != "DF_T_V" {
			t.Errorf("default: %+v", objectDetail.Columns[2])
		}

		adminExec(t, adminDB, "CREATE INDEX IX_T_V ON dbo.T (V DESC)")
		objectDetail = readDetail(t, conn, dbName, key)
		if len(objectDetail.Indexes) != 1 || objectDetail.Indexes[0].Name != "IX_T_V" || !objectDetail.Indexes[0].Parts[0].Descending {
			t.Errorf("index: %+v", objectDetail.Indexes)
		}

		adminExec(t, adminDB, "ALTER TABLE dbo.T ADD CONSTRAINT FK_T_P FOREIGN KEY (PId) REFERENCES dbo.P (Id)")
		listing, _ = readNames(t, conn, dbName)
		found := false
		for _, edge := range listing.Edges {
			if edge.Name == "FK_T_P" && edge.From.Key == key && edge.To.Name == "P" && edge.From.Columns[0] == "PId" && edge.To.Columns[0] == "Id" {
				found = true
			}
		}
		if !found {
			t.Errorf("foreign key not listed: %+v", listing.Edges)
		}
	})
}

// C15: repeated index numbers on different tables; a synonym, view and
// routine with similar names: no collisions.
func TestC15NoCollisions(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminExec(t, admin(t, container, dbName), "CREATE SCHEMA sales",
			"CREATE TABLE dbo.A (Id int NOT NULL PRIMARY KEY, V int NULL)", "CREATE INDEX IX_A ON dbo.A (V)",
			"CREATE TABLE dbo.B (Id int NOT NULL PRIMARY KEY, V int NULL)", "CREATE INDEX IX_B ON dbo.B (V)",
			"CREATE VIEW dbo.Item AS SELECT Id FROM dbo.A",
			"CREATE SYNONYM dbo.Item_ FOR dbo.A",
			"CREATE PROCEDURE dbo.Item_p AS SELECT 1",
			"CREATE FUNCTION dbo.Item_f () RETURNS int AS BEGIN RETURN 1 END",
			"CREATE SYNONYM sales.Item FOR dbo.B",
			"CREATE SEQUENCE sales.Item_s AS int START WITH 1")
		conn := openSA(t, container)
		listing, _ := readNames(t, conn, dbName)
		seen := map[model.ObjectKey]string{}
		for _, object := range listing.Objects {
			if prev, dup := seen[object.Key]; dup {
				t.Errorf("key collision %s and %s", prev, object.Name)
			}
			seen[object.Key] = object.Schema + "." + object.Name
		}
		want := map[string]model.Class{"dbo.Item": model.ClassView, "dbo.Item_": model.ClassSynonym, "dbo.Item_p": model.ClassProcedure,
			"dbo.Item_f": model.ClassFunction, "sales.Item": model.ClassSynonym, "sales.Item_s": model.ClassSequence}
		for qualifiedName, class := range want {
			parts := strings.SplitN(qualifiedName, ".", 2)
			object := mustFind(t, listing, parts[0], parts[1], class)
			resolvedKey, res, err := conn.Resolve(withTimeout(t, 30*time.Second), dbRef(dbName), model.QualifiedName{Schema: parts[0], Name: parts[1]})
			if err != nil || res != model.ResolvedFound || resolvedKey != object.Key {
				t.Errorf("resolve %s: %v %v", qualifiedName, res, err)
			}
		}
		syn := readDetail(t, conn, dbName, mustFind(t, listing, "sales", "Item", model.ClassSynonym).Key)
		if syn.SynonymFor != "[dbo].[B]" {
			t.Errorf("synonym target %q", syn.SynonymFor)
		}
		functionDetail := readDetail(t, conn, dbName, mustFind(t, listing, "dbo", "Item_f", model.ClassFunction).Key)
		if len(functionDetail.Parameters) != 1 || functionDetail.Parameters[0].Ordinal != 0 || functionDetail.Parameters[0].Type != "int" {
			t.Errorf("function return: %+v", functionDetail.Parameters)
		}
		tableADetail := readDetail(t, conn, dbName, mustFind(t, listing, "dbo", "A", model.ClassTable).Key)
		db2 := readDetail(t, conn, dbName, mustFind(t, listing, "dbo", "B", model.ClassTable).Key)
		if tableADetail.Indexes[1].Key.ID != db2.Indexes[1].Key.ID || tableADetail.Indexes[1].Key == db2.Indexes[1].Key {
			t.Errorf("index keys: %+v %+v", tableADetail.Indexes[1].Key, db2.Indexes[1].Key)
		}
	})
}

// The outlines read for a whole database say the same as each object's detail.
func TestOutlinesAgreeWithDetails(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminExec(t, admin(t, container, dbName), append(slices.Clone(manyObjectsDDL),
			"CREATE TYPE dbo.[Phone Number] FROM varchar(20) NOT NULL",
			"CREATE TABLE dbo.Types (A dbo.[Phone Number], B nvarchar(max) NULL, C decimal(12,2) NULL, D datetime2(3) NULL, E int IDENTITY NOT NULL, F AS E * 2, G xml NULL)",
			"CREATE FUNCTION dbo.Rows (@from int) RETURNS TABLE AS RETURN SELECT Id, Amount FROM dbo.Orders WHERE Id > @from",
			"CREATE TYPE dbo.IdList AS TABLE (Id int NOT NULL PRIMARY KEY)",
			"CREATE PROCEDURE dbo.Take @ids dbo.IdList READONLY AS SELECT 1")...)
		conn := openSA(t, container)
		listing, _ := readNames(t, conn, dbName)

		withOutline := 0
		for _, object := range listing.Objects {
			detail := readDetail(t, conn, dbName, object.Key)
			var want model.Outline
			for _, column := range detail.Columns {
				want.Columns = append(want.Columns, model.OutlineColumn{
					Name: column.Name, Type: column.Type, Nullable: column.Nullable, Identity: column.Identity != nil,
					Computed: column.Computed.State != model.DefAbsent, HasDefault: column.Default.State != model.DefAbsent,
				})
			}
			for _, index := range detail.Indexes {
				key := model.OutlineKey{Name: index.Name, Primary: index.PrimaryKey, Unique: index.Unique}
				for _, part := range index.Parts {
					if !part.Included {
						key.Columns = append(key.Columns, part.Text)
					}
				}
				want.Keys = append(want.Keys, key)
			}
			want.Parameters = append(want.Parameters, detail.Parameters...)
			got, has := listing.Outlines[object.Key]
			if has {
				withOutline++
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s %s\noutline %+v\ndetail  %+v", object.Key.Class, object.Name, got, want)
			}
		}
		if withOutline < 10 || withOutline != len(listing.Outlines) {
			t.Errorf("%d objects with an outline, %d outlines", withOutline, len(listing.Outlines))
		}
	})
}

// The outlines are read once. A change while they are read still shows, because
// the object list is read before and after them.
func TestChangeWhileOutlinesAreReadIsFound(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		for change, statement := range map[string]string{
			"new column":     "ALTER TABLE dbo.Orders ADD Extra int NULL",
			"renamed column": "EXEC sp_rename 'dbo.Orders.Amount', 'Sum', 'COLUMN'",
			"new index":      "CREATE INDEX IX_New ON dbo.Orders (Amount)",
			"dropped table":  "DROP TABLE dbo.Orders",
		} {
			t.Run(change, func(t *testing.T) {
				fixture := newPaused(t, container, Options{})
				fixture.pause.install(fixture.conn, "pass1:outline_keys")
				_, evidence, err := during(fixture.pause, func() (model.NamesAndEdges, model.ReadEvidence, error) {
					return fixture.conn.Names(withTimeout(t, 60*time.Second), dbRef(fixture.dbName))
				}, func() { fixture.adminExec(statement) })
				if err != nil || evidence.PassesMatched {
					t.Errorf("the change was not found: error %v, mismatch %q", err, evidence.Mismatch)
				}
			})
		}
	})
}
