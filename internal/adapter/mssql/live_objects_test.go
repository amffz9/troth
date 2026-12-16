package mssql

import (
	"reflect"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

// manyObjectsDDL is a small database with every kind of object a read of
// several objects can meet, each with something in its own sections.
var manyObjectsDDL = []string{
	"CREATE TABLE dbo.Customers (Id int NOT NULL CONSTRAINT PK_Customers PRIMARY KEY, Name nvarchar(50) NOT NULL CONSTRAINT DF_Name DEFAULT N'?', CONSTRAINT CK_Name CHECK (Name <> N''))",
	"CREATE TABLE dbo.Orders (Id int NOT NULL CONSTRAINT PK_Orders PRIMARY KEY NONCLUSTERED, CustomerId int NULL CONSTRAINT FK_Customer REFERENCES dbo.Customers (Id) ON DELETE CASCADE, Amount int NULL, Twice AS Amount * 2)",
	"CREATE INDEX IX_Amount ON dbo.Orders (Amount DESC) INCLUDE (CustomerId) WHERE Amount > 0",
	"CREATE TABLE dbo.Plain (Id int NULL)",
	"CREATE TABLE dbo.Doomed (Id int NULL)",
	"CREATE VIEW dbo.vOrders AS SELECT Id, Amount FROM dbo.Orders",
	"CREATE PROCEDURE dbo.GetOrder @Id int, @Found bit OUTPUT AS SELECT @Found = 1",
	"CREATE FUNCTION dbo.Twice (@n int) RETURNS int AS BEGIN RETURN @n * 2 END",
	"CREATE TRIGGER dbo.trOrders ON dbo.Orders AFTER INSERT, UPDATE AS SET NOCOUNT ON",
	"CREATE SYNONYM dbo.OrdersAlias FOR dbo.Orders",
	"CREATE SEQUENCE dbo.Numbers AS int START WITH 5 INCREMENT BY 2",
}

func hasStoredText(class model.Class) bool {
	switch class {
	case model.ClassView, model.ClassProcedure, model.ClassFunction, model.ClassTrigger, model.ClassDBTrigger:
		return true
	}
	return false
}

// A read of many objects returns for each exactly what a read of that object
// alone returns.
func TestManyObjectsReadLikeOne(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminExec(t, admin(t, container, dbName), manyObjectsDDL...)
		conn := openSA(t, container)
		listing, _ := readNames(t, conn, dbName)
		ctx := withTimeout(t, 3*time.Minute)

		var all, withText []model.ObjectKey
		for _, object := range listing.Objects {
			all = append(all, object.Key)
			if hasStoredText(object.Key.Class) {
				withText = append(withText, object.Key)
			}
		}
		details, _, err := conn.Details(ctx, dbRef(dbName), all)
		if err != nil || len(details) != len(all) {
			t.Fatalf("details: %v, %d results for %d objects", err, len(details), len(all))
		}
		for i, key := range all {
			alone := readDetail(t, conn, dbName, key)
			if details[i].Err != nil || !details[i].Evidence.PassesMatched || !reflect.DeepEqual(details[i].Detail, alone) {
				t.Errorf("%s %s: err=%v mismatch=%q\nmany:  %+v\nalone: %+v", key.Class, key.ID, details[i].Err, details[i].Evidence.Mismatch, details[i].Detail, alone)
			}
		}
		if len(withText) != 4 {
			t.Errorf("%d objects with a stored text, want 4", len(withText))
		}
		sources, _, err := conn.Sources(ctx, dbRef(dbName), withText)
		if err != nil || len(sources) != len(withText) {
			t.Fatalf("sources: %v, %d results", err, len(sources))
		}
		for i, key := range withText {
			alone, _, err := conn.Source(ctx, dbRef(dbName), key)
			if err != nil || sources[i].Err != nil || sources[i].Source != alone || alone.Definition.Text == "" {
				t.Errorf("%s %s: %v %v\nmany:  %+v\nalone: %+v", key.Class, key.ID, err, sources[i].Err, sources[i].Source, alone)
			}
		}
	})
}

// Objects altered or dropped between the passes of one read are reported as
// changing. The others of the same read are not affected.
func TestChangeConcernsOnlyItsObject(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		fixture := newPaused(t, container, Options{})
		fixture.adminExec("CREATE TABLE dbo.Doomed (Id int NULL, CONSTRAINT CK_Doomed CHECK (Id > 0))", "CREATE TABLE dbo.Plain (Id int NULL)")
		listing, _ := readNames(t, fixture.conn, fixture.dbName)
		var keys []model.ObjectKey
		for _, name := range []string{"Orders", "Doomed", "Plain"} {
			keys = append(keys, mustFind(t, listing, "dbo", name, model.ClassTable).Key)
		}
		fixture.pause.install(fixture.conn, "pass2:object")
		results, evidence, err := during(fixture.pause, func() ([]model.DetailResult, model.ReadEvidence, error) {
			return fixture.conn.Details(withTimeout(t, 60*time.Second), dbRef(fixture.dbName), keys)
		}, func() { fixture.adminExec("ALTER TABLE dbo.Orders ADD Extra int NULL", "DROP TABLE dbo.Doomed") })
		if err != nil || evidence.PassesMatched {
			t.Fatalf("err=%v matched=%v", err, evidence.PassesMatched)
		}
		for i, name := range []string{"Orders", "Doomed"} {
			if results[i].Evidence.PassesMatched || results[i].Evidence.Mismatch == "" || len(results[i].Detail.Columns) != 0 {
				t.Errorf("%s changed during the read but was returned: %+v", name, results[i])
			}
		}
		if plain := results[2]; plain.Err != nil || !plain.Evidence.PassesMatched || len(plain.Detail.Columns) != 1 {
			t.Errorf("Plain did not change but was not returned: %+v", plain)
		}

		// An object that is gone before the read is an error of its own.
		results, evidence, err = fixture.conn.Details(withTimeout(t, 60*time.Second), dbRef(fixture.dbName), keys)
		if err != nil || !evidence.PassesMatched {
			t.Fatalf("err=%v mismatch=%q", err, evidence.Mismatch)
		}
		expectKind(t, results[1].Err, model.ErrNotFound)
		if results[0].Err != nil || len(results[0].Detail.Columns) != 3 || results[2].Err != nil {
			t.Errorf("the other tables: %+v %+v", results[0], results[2])
		}
	})
}
