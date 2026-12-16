package mssql

import (
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

func TestLiveSmoke(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminExec(t, admin(t, container, dbName),
			"CREATE TABLE dbo.Orders (Id bigint IDENTITY(1,1) PRIMARY KEY, Number nvarchar(20) NOT NULL, Total decimal(12,2) NOT NULL CONSTRAINT DF_Orders_Total DEFAULT (0))",
			"CREATE VIEW dbo.vOrders AS SELECT Id, Number FROM dbo.Orders")
		conn := openSA(t, container)
		info, dbs, err := conn.Server(withTimeout(t, 30*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("server %+v", info)
		t.Logf("%d databases, first %+v", len(dbs), dbs[0])
		listing, evidence := readNames(t, conn, dbName)
		t.Logf("names: %d objects, %d schemas, notRead %+v, header %+v, took %v", len(listing.Objects), len(listing.Schemas), listing.NotRead, evidence.Header, evidence.FinishedAt.Sub(evidence.StartedAt))
		object := mustFind(t, listing, "dbo", "Orders", model.ClassTable)
		objectDetail := readDetail(t, conn, dbName, object.Key)
		t.Logf("detail: %+v", objectDetail)
		view := mustFind(t, listing, "dbo", "vOrders", model.ClassView)
		source, _, err := conn.Source(withTimeout(t, 30*time.Second), dbRef(dbName), view.Key)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("source: %+v", source)
		resolvedKey, res, err := conn.Resolve(withTimeout(t, 30*time.Second), dbRef(dbName), model.QualifiedName{Schema: "dbo", Name: "Orders"})
		if err != nil || res != model.ResolvedFound || resolvedKey != object.Key {
			t.Fatalf("resolve: %v %v %+v", err, res, resolvedKey)
		}
		cols, _, err := conn.SecondSource(withTimeout(t, 30*time.Second), dbRef(dbName))
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("second source: %+v", cols)
		stamp, err := conn.Probe(withTimeout(t, 30*time.Second), dbRef(dbName))
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("probe: %+v guid=%v", stamp, *stamp.Evidence.GUID)
	})
}
