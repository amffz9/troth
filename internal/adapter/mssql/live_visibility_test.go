package mssql

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

// login creates a SQL login with a user in db (when db is not empty) and
// returns its name and password. setup runs in db as sa after the user exists.
func login(t *testing.T, container *testkit.Container, dbName string, setup ...string) (string, string) {
	t.Helper()
	name := randomName("tl_")
	password := testkit.Password()
	master := admin(t, container, "master")
	adminExec(t, master, fmt.Sprintf("CREATE LOGIN [%s] WITH PASSWORD = N'%s', CHECK_POLICY = OFF", name, password))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		masterPool, err := container.Admin("master")
		if err != nil {
			return
		}
		defer masterPool.Close()
		masterPool.ExecContext(ctx, fmt.Sprintf("DECLARE @k nvarchar(max) = N''; SELECT @k += N'KILL ' + CAST(session_id AS nvarchar(10)) + N';' FROM sys.dm_exec_sessions WHERE login_name = N'%s'; EXEC (@k); DROP LOGIN [%s]", name, name))
	})
	if dbName != "" {
		adminDB := admin(t, container, dbName)
		adminExec(t, adminDB, fmt.Sprintf("CREATE USER [%s] FOR LOGIN [%s]", name, name))
		for _, statement := range setup {
			adminExec(t, adminDB, strings.ReplaceAll(statement, "$U", "["+name+"]"))
		}
	}
	return name, password
}

func coverage(evidence model.ReadEvidence) string {
	return string(evidence.Header.Coverage) + "/" + string(evidence.Trailer.Coverage)
}

const visDDL = `CREATE TABLE dbo.Orders (Id int NOT NULL PRIMARY KEY, Total int NOT NULL CONSTRAINT DF_Orders_Total DEFAULT (0), Twice AS (Total * 2));
CREATE TABLE dbo.Secret (Id int NOT NULL PRIMARY KEY, V int NULL CONSTRAINT DF_Secret_V DEFAULT (5) CONSTRAINT CK_Secret_V CHECK (V > 0));
EXEC ('CREATE VIEW dbo.vSecret AS SELECT Id FROM dbo.Secret');
EXEC ('CREATE PROCEDURE dbo.pOrders AS SELECT Id FROM dbo.Orders');`

// C10: logins sysadmin, database owner, db_owner member with an object DENY,
// and rights on a subset. Coverage is full only for the first two. No total
// is claimed for the others. Hidden definitions say HIDDEN. Also records what
// an object-level DENY VIEW DEFINITION does to the metadata (unverified).
func TestC10Logins(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminExec(t, admin(t, container, dbName), visDDL)
		owner, ownerPW := login(t, container, "")
		adminExec(t, admin(t, container, "master"), fmt.Sprintf("ALTER AUTHORIZATION ON DATABASE::[%s] TO [%s]", dbName, owner))
		t.Cleanup(func() {
			masterPool, err := container.Admin("master")
			if err == nil {
				masterPool.Exec(fmt.Sprintf("IF DB_ID(N'%s') IS NOT NULL ALTER AUTHORIZATION ON DATABASE::[%s] TO sa", dbName, dbName))
				masterPool.Close()
			}
		})
		member, memberPW := login(t, container, dbName, "ALTER ROLE db_owner ADD MEMBER $U",
			"DENY VIEW DEFINITION ON OBJECT::dbo.vSecret TO $U", "DENY VIEW DEFINITION ON OBJECT::dbo.Secret TO $U")
		subset, subsetPW := login(t, container, dbName, "GRANT SELECT ON dbo.Orders TO $U", "GRANT EXECUTE ON dbo.pOrders TO $U")

		cases := []struct {
			who, user, password string
			full                bool
			sees                []string // of Orders, Secret, vSecret and pOrders
		}{
			{"sysadmin", "sa", container.Password, true, []string{"Orders", "Secret", "vSecret", "pOrders"}},
			{"database owner", owner, ownerPW, true, []string{"Orders", "Secret", "vSecret", "pOrders"}},
			// Recorded on 2019 and 2022: these DENYs hide nothing from a
			// db_owner member.
			{"db_owner member with DENY", member, memberPW, false, []string{"Orders", "Secret", "vSecret", "pOrders"}},
			{"rights on a subset", subset, subsetPW, false, []string{"Orders", "pOrders"}},
		}
		for _, testCase := range cases {
			conn := openAs(t, container, testCase.user, testCase.password, Options{})
			info, _, err := conn.Server(withTimeout(t, 30*time.Second))
			if err != nil {
				t.Fatalf("%s: server: %v", testCase.who, err)
			}
			listing, evidence := readNames(t, conn, dbName)
			want := model.CoverageUnproven
			if testCase.full {
				want = model.CoverageFull
			}
			if evidence.Header.Coverage != want || evidence.Trailer.Coverage != want {
				t.Errorf("%s: coverage %s, want %s", testCase.who, coverage(evidence), want)
			}
			if info.CanListAll != (testCase.user == "sa") {
				t.Errorf("%s: CanListAll %v", testCase.who, info.CanListAll)
			}
			var listed []string
			for _, object := range listing.Objects {
				listed = append(listed, object.Schema+"."+object.Name+"("+string(object.Key.Class)+")")
			}
			t.Logf("%s: coverage %s, principal %q, sysadmin %v, listed %v", testCase.who, coverage(evidence), evidence.Header.Principal, info.IsSysadmin, listed)

			// look finds an object and fails the test when it is listed
			// against expectation or missing against it.
			look := func(name string, class model.Class) (model.Object, bool) {
				object, listed := find(listing, "dbo", name, class)
				if expected := slices.Contains(testCase.sees, name); listed != expected {
					t.Errorf("%s: %s listed is %v, want %v", testCase.who, name, listed, expected)
				}
				return object, listed
			}

			if object, ok := look("Orders", model.ClassTable); ok {
				objectDetail := readDetail(t, conn, dbName, object.Key)
				t.Logf("%s: Orders.Total default %+v, Twice computed %+v", testCase.who, objectDetail.Columns[1].Default, objectDetail.Columns[2].Computed)
				// The design's example: a default this login cannot read is
				// hidden, never absent.
				wantState := model.DefPresent
				if testCase.who == "rights on a subset" {
					wantState = model.DefHidden
				}
				if got := objectDetail.Columns[1].Default.State; got != wantState {
					t.Errorf("%s: the default of Orders.Total is %s, want %s", testCase.who, got, wantState)
				}
				for _, col := range objectDetail.Columns {
					for _, def := range []model.Definition{col.Default, col.Computed} {
						if def.State == model.DefPresent && def.Text == "" || def.State == model.DefHidden && def.Text != "" {
							t.Errorf("%s: inconsistent definition %+v", testCase.who, def)
						}
					}
				}
			}
			if object, ok := look("vSecret", model.ClassView); ok {
				source, _, err := conn.Source(withTimeout(t, 30*time.Second), dbRef(dbName), object.Key)
				t.Logf("%s: vSecret source state %s (err %v)", testCase.who, source.Definition.State, err)
				if testCase.who == "db_owner member with DENY" {
					// What the server itself shows this login, asked as that login.
					var def *string
					query := fmt.Sprintf("EXECUTE AS LOGIN = N'%s'; SELECT OBJECT_DEFINITION(OBJECT_ID(N'dbo.vSecret')); REVERT;", testCase.user)
					if err := admin(t, container, dbName).QueryRow(query).Scan(&def); err != nil {
						t.Fatal(err)
					}
					want := model.DefHidden
					if def != nil {
						want = model.DefPresent
					}
					t.Logf("%s: the server itself returns the denied definition: %v", testCase.who, def != nil)
					if source.Definition.State != want {
						t.Errorf("%s: adapter says %s, server returns definition: %v", testCase.who, source.Definition.State, def != nil)
					}
				}
				if testCase.full && source.Definition.State != model.DefPresent {
					t.Errorf("%s: definition %s", testCase.who, source.Definition.State)
				}
			} else {
				t.Logf("%s: vSecret is not listed", testCase.who)
			}
			if object, ok := look("Secret", model.ClassTable); ok {
				objectDetail, evidence, err := conn.Detail(withTimeout(t, 30*time.Second), dbRef(dbName), object.Key)
				if err != nil {
					t.Errorf("%s: Secret detail error %v", testCase.who, err)
				} else {
					t.Logf("%s: Secret detail: %d columns, V default %+v, checks %+v (passes %v)", testCase.who, len(objectDetail.Columns), objectDetail.Columns[1].Default, objectDetail.Checks, evidence.PassesMatched)
				}
			} else {
				t.Logf("%s: Secret is not listed", testCase.who)
			}
			if object, ok := look("pOrders", model.ClassProcedure); ok {
				source, _, _ := conn.Source(withTimeout(t, 30*time.Second), dbRef(dbName), object.Key)
				t.Logf("%s: pOrders source state %s", testCase.who, source.Definition.State)
				if !testCase.full && testCase.who == "rights on a subset" && source.Definition.State != model.DefHidden {
					t.Errorf("%s: procedure definition visible with EXECUTE only: %s", testCase.who, source.Definition.State)
				}
			}
		}
	})
}

// C19: a restricted login sees a table whose foreign key refers to a hidden
// table. The list loads, the end is "not accessible", and there is no
// mismatch. Records what SQL Server reports for such a key (unverified).
func TestC19ForeignKeyToHiddenTable(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminExec(t, admin(t, container, dbName), "CREATE TABLE dbo.Parent (Id int NOT NULL PRIMARY KEY, Name nvarchar(10) NULL)",
			"CREATE TABLE dbo.Child (Id int NOT NULL PRIMARY KEY, ParentId int NULL CONSTRAINT FK_Child_Parent REFERENCES dbo.Parent (Id))")
		user, password := login(t, container, dbName, "GRANT SELECT ON dbo.Child TO $U")
		conn := openAs(t, container, user, password, Options{})
		listing, evidence := readNames(t, conn, dbName)
		if evidence.Header.Coverage != model.CoverageUnproven {
			t.Fatalf("coverage %s", coverage(evidence))
		}
		if _, ok := find(listing, "dbo", "Parent", model.ClassTable); ok {
			t.Fatal("the hidden table is listed")
		}
		var parentID string
		admin(t, container, dbName).QueryRow("SELECT CAST(OBJECT_ID(N'dbo.Parent') AS nvarchar(20))").Scan(&parentID)
		var foreignKey *model.Edge
		for i := range listing.Edges {
			t.Logf("edge as read: %+v", listing.Edges[i])
			if listing.Edges[i].Name == "FK_Child_Parent" {
				foreignKey = &listing.Edges[i]
			}
		}
		if foreignKey == nil {
			t.Fatalf("the foreign key of a visible table is not listed; edges %+v", listing.Edges)
		}
		if foreignKey.From.State != model.EndResolved || foreignKey.To.State != model.EndNotAccessible || foreignKey.To.Reason != "a table this login cannot see" {
			t.Errorf("ends: from %+v to %+v", foreignKey.From, foreignKey.To)
		}
		if foreignKey.To.ObjectID != parentID {
			t.Errorf("referenced id %s, the hidden table is %s", foreignKey.To.ObjectID, parentID)
		}
		t.Logf("FK to a hidden table: listed, referenced_object_id=%s (the real id), referenced column name %q (COL_NAME on the hidden table), from columns %q",
			foreignKey.To.ObjectID, strings.Join(foreignKey.To.Columns, ","), strings.Join(foreignKey.From.Columns, ","))
	})
}

// C20: a restricted login loses access to one referencing table. The table
// is no longer listed, and the edges claim only what is visible. "Never
// dropped" is the core's wording; the adapter's half is that coverage stays
// unproven and the table is simply absent.
func TestC20RevokeReferencingTable(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminDB := admin(t, container, dbName)
		adminExec(t, adminDB, "CREATE TABLE dbo.Parent (Id int NOT NULL PRIMARY KEY)",
			"CREATE TABLE dbo.Child1 (Id int NOT NULL PRIMARY KEY, PId int NULL CONSTRAINT FK_C1 REFERENCES dbo.Parent (Id))",
			"CREATE TABLE dbo.Child2 (Id int NOT NULL PRIMARY KEY, PId int NULL CONSTRAINT FK_C2 REFERENCES dbo.Parent (Id))")
		user, password := login(t, container, dbName, "GRANT SELECT ON dbo.Parent TO $U", "GRANT SELECT ON dbo.Child1 TO $U", "GRANT SELECT ON dbo.Child2 TO $U")
		conn := openAs(t, container, user, password, Options{})
		listingBefore, _ := readNames(t, conn, dbName)
		parent := mustFind(t, listingBefore, "dbo", "Parent", model.ClassTable).Key
		child2Key := mustFind(t, listingBefore, "dbo", "Child2", model.ClassTable).Key
		refs := func(listing model.NamesAndEdges) []string {
			var out []string
			for _, edge := range listing.Edges {
				if edge.To.Key == parent {
					out = append(out, edge.Name)
				}
			}
			return out
		}
		if got := strings.Join(refs(listingBefore), ","); got != "FK_C1,FK_C2" {
			t.Fatalf("before: %s", got)
		}
		adminExec(t, adminDB, fmt.Sprintf("REVOKE SELECT ON dbo.Child2 FROM [%s]", user))
		listingAfter, evidence := readNames(t, conn, dbName)
		if _, ok := find(listingAfter, "dbo", "Child2", model.ClassTable); ok {
			t.Error("Child2 still listed after the revoke")
		}
		if got := strings.Join(refs(listingAfter), ","); got != "FK_C1" {
			t.Errorf("referenced by after revoke: %s", got)
		}
		if evidence.Header.Coverage != model.CoverageUnproven {
			t.Errorf("coverage %s", coverage(evidence))
		}
		_, _, err := conn.Detail(withTimeout(t, 30*time.Second), dbRef(dbName), child2Key)
		var modelErr *model.Error
		if !asModelError(err, &modelErr) || modelErr.Kind != model.ErrNotFound {
			t.Errorf("detail of the revoked table: %v", err)
		}
	})
}

// Unverified fact from the design: what an object-level DENY does to
// metadata for a login that otherwise has rights on the object.
func TestUnverifiedObjectLevelDeny(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminExec(t, admin(t, container, dbName), "CREATE TABLE dbo.A (Id int NOT NULL PRIMARY KEY, V int NULL CONSTRAINT DF_A DEFAULT (1))",
			"CREATE TABLE dbo.B (Id int NOT NULL PRIMARY KEY, V int NULL CONSTRAINT DF_B DEFAULT (2))",
			"CREATE TABLE dbo.C (Id int NOT NULL PRIMARY KEY)")
		user, password := login(t, container, dbName, "GRANT SELECT ON dbo.A TO $U", "GRANT SELECT, VIEW DEFINITION ON dbo.B TO $U",
			"GRANT VIEW DEFINITION ON dbo.C TO $U", "DENY SELECT ON dbo.C TO $U", "DENY VIEW DEFINITION ON dbo.A TO $U")
		conn := openAs(t, container, user, password, Options{})
		listing, _ := readNames(t, conn, dbName)
		for _, tableName := range []string{"A", "B", "C"} {
			object, ok := find(listing, "dbo", tableName, model.ClassTable)
			if !ok {
				t.Logf("%s: not listed", tableName)
				continue
			}
			objectDetail, _, err := conn.Detail(withTimeout(t, 30*time.Second), dbRef(dbName), object.Key)
			if err != nil {
				t.Logf("%s: listed; detail error %v", tableName, err)
				continue
			}
			var cols []string
			for _, col := range objectDetail.Columns {
				cols = append(cols, fmt.Sprintf("%s default=%s", col.Name, col.Default.State))
			}
			t.Logf("%s: listed; %d columns [%s]; %d indexes", tableName, len(objectDetail.Columns), strings.Join(cols, ", "), len(objectDetail.Indexes))
		}
		t.Log("A: SELECT granted, VIEW DEFINITION denied. B: SELECT and VIEW DEFINITION granted. C: VIEW DEFINITION granted, SELECT denied.")
	})
}
