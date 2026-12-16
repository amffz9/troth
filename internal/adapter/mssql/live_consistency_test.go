package mssql

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

// pausedFixture is a database with one table, dbo.Orders, a connection as
// sa, and a pauser that can stop a read between two sections on the server.
type pausedFixture struct {
	dbName    string
	conn      model.Conn
	pause     *pauser
	key       model.ObjectKey // dbo.Orders
	adminExec func(...string) // runs statements as the oracle admin
}

func newPaused(t *testing.T, container *testkit.Container, opts Options) pausedFixture {
	dbName := newDB(t, container, "")
	adminDB := admin(t, container, dbName)
	adminExec(t, adminDB, "CREATE TABLE dbo.Orders (Id int NOT NULL, Amount int NULL)")
	conn := openAs(t, container, "sa", container.Password, opts)
	listing, _ := readNames(t, conn, dbName)
	return pausedFixture{
		dbName: dbName, conn: conn, pause: newPauser(t, adminDB, admin(t, container, "master")),
		key:       mustFind(t, listing, "dbo", "Orders", model.ClassTable).Key,
		adminExec: func(statements ...string) { adminExec(t, adminDB, statements...) },
	}
}

// C7a (adapter half): a change between the two passes is reported as
// PassesMatched=false with the differing section, no data is returned, and
// the adapter does not retry. Discarding and retrying is the core's half.
func TestC7aChangeBetweenPasses(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		fixture := newPaused(t, container, Options{})
		fixture.pause.install(fixture.conn, "pass2:context")
		listing, evidence, err := during(fixture.pause, func() (model.NamesAndEdges, model.ReadEvidence, error) {
			return fixture.conn.Names(withTimeout(t, 60*time.Second), dbRef(fixture.dbName))
		}, func() { fixture.adminExec("EXEC sp_rename 'dbo.Orders', 'Orders_renamed'") })
		if err != nil || evidence.PassesMatched || !strings.HasPrefix(evidence.Mismatch, "objects:") || len(listing.Objects) != 0 {
			t.Fatalf("names: err=%v matched=%v mismatch=%q objects=%d", err, evidence.PassesMatched, evidence.Mismatch, len(listing.Objects))
		}
		if fixture.pause.calls.Load() != 1 {
			t.Fatalf("batch built %d times; the adapter must not retry", fixture.pause.calls.Load())
		}
		t.Logf("names mismatch reported: %q", evidence.Mismatch)

		fixture.pause.install(fixture.conn, "pass2:object")
		objectDetail, evidence, err := during(fixture.pause, func() (model.ObjectDetail, model.ReadEvidence, error) {
			return fixture.conn.Detail(withTimeout(t, 60*time.Second), dbRef(fixture.dbName), fixture.key)
		}, func() { fixture.adminExec("ALTER TABLE dbo.Orders_renamed ADD Extra int NULL") })
		// ADD COLUMN also moves the table's modify_date, which is in the object
		// row, so "object" is the first differing section on 2019 and 2022.
		if err != nil || evidence.PassesMatched || !strings.HasPrefix(evidence.Mismatch, "object: row 1, modify_date") || len(objectDetail.Columns) != 0 {
			t.Fatalf("detail: err=%v matched=%v mismatch=%q columns=%d", err, evidence.PassesMatched, evidence.Mismatch, len(objectDetail.Columns))
		}
		t.Logf("detail mismatch reported: %q", evidence.Mismatch)
	})
}

// C7b: an uncommitted ALTER on a table, then open it. Either the state before
// the change or a visible lock timeout within the limit; never a hang, never
// the uncommitted state. Also records whether LOCK_TIMEOUT covers catalog
// reads (unverified in the design).
func TestC7bUncommittedAlter(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		fixture := newPaused(t, container, Options{LockTimeout: 2 * time.Second})
		adminDB := admin(t, container, fixture.dbName)
		transaction, err := adminDB.BeginTx(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer transaction.Rollback()
		if _, err := transaction.Exec("ALTER TABLE dbo.Orders ADD Uncommitted int NULL"); err != nil {
			t.Fatal(err)
		}
		check := func(what string, read func() (int, model.ReadEvidence, error)) {
			start := time.Now()
			listing, evidence, err := read()
			took := time.Since(start)
			var modelErr *model.Error
			switch {
			case err != nil && asModelError(err, &modelErr) && modelErr.Kind == model.ErrLockTimeout:
				t.Logf("%s: lock timeout after %v: LOCK_TIMEOUT covers this catalog read (%s)", what, took.Round(time.Millisecond), modelErr.Message)
				if took > 8*time.Second {
					t.Errorf("%s: lock timeout took %v with a 2s limit", what, took)
				}
			case err != nil:
				t.Errorf("%s: unexpected error after %v: %v", what, took, err)
			default:
				t.Logf("%s: returned after %v with %d items, passes matched %v", what, took, listing, evidence.PassesMatched)
				if listing < 0 {
					t.Errorf("%s: the uncommitted column is visible", what)
				}
			}
		}
		check("detail", func() (int, model.ReadEvidence, error) {
			objectDetail, evidence, err := fixture.conn.Detail(withTimeout(t, 20*time.Second), dbRef(fixture.dbName), fixture.key)
			for _, col := range objectDetail.Columns {
				if col.Name == "Uncommitted" {
					return -1, evidence, err
				}
			}
			return len(objectDetail.Columns), evidence, err
		})
		check("names", func() (int, model.ReadEvidence, error) {
			listing, evidence, err := fixture.conn.Names(withTimeout(t, 20*time.Second), dbRef(fixture.dbName))
			return len(listing.Objects), evidence, err
		})
		check("source", func() (int, model.ReadEvidence, error) {
			source, evidence, err := fixture.conn.Source(withTimeout(t, 20*time.Second), dbRef(fixture.dbName), fixture.key)
			return len(source.Definition.Text), evidence, err
		})
		check("second source", func() (int, model.ReadEvidence, error) {
			cols, evidence, err := fixture.conn.SecondSource(withTimeout(t, 20*time.Second), dbRef(fixture.dbName))
			for _, col := range cols {
				if col.Column == "Uncommitted" {
					return -1, evidence, err
				}
			}
			return len(cols), evidence, err
		})
		// With a lock timeout longer than the deadline, the deadline ends the call.
		long := openAs(t, container, "sa", container.Password, Options{LockTimeout: time.Minute, Grace: time.Second})
		start := time.Now()
		_, _, err = long.Detail(withTimeout(t, 3*time.Second), dbRef(fixture.dbName), fixture.key)
		took := time.Since(start)
		var modelErr *model.Error
		if !asModelError(err, &modelErr) {
			t.Logf("detail with a 60s lock timeout and a 3s deadline returned without error after %v", took)
		} else {
			t.Logf("detail with a 60s lock timeout and a 3s deadline: %s after %v", modelErr.Kind, took.Round(time.Millisecond))
			if modelErr.Kind != model.ErrDeadline && modelErr.Kind != model.ErrLockTimeout {
				t.Errorf("unexpected kind %s", modelErr.Kind)
			}
		}
		if took > 3*time.Second+2*time.Second {
			t.Errorf("the deadline did not bound the call: %v", took)
		}
	})
}

// C7c (adapter half): a change made and undone between the passes may be
// detected or accepted. Either way, only structure that both passes saw is
// returned. The core shows it as read, never as consistent.
func TestC7cChangeAndRevert(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		fixture := newPaused(t, container, Options{})
		fixture.pause.install(fixture.conn, "pass2:object")
		objectDetail, evidence, err := during(fixture.pause, func() (model.ObjectDetail, model.ReadEvidence, error) {
			return fixture.conn.Detail(withTimeout(t, 60*time.Second), dbRef(fixture.dbName), fixture.key)
		}, func() {
			fixture.adminExec("EXEC sp_rename 'dbo.Orders.Amount', 'Amount2', 'COLUMN'", "EXEC sp_rename 'dbo.Orders.Amount2', 'Amount', 'COLUMN'")
		})
		if err != nil {
			t.Fatal(err)
		}
		if !evidence.PassesMatched {
			// Seen on 2019 and 2022: each rename moves the table's
			// modify_date, so the passes differ in the object row.
			if evidence.Mismatch == "" || len(objectDetail.Columns) != 0 {
				t.Fatalf("an unmatched read must name the difference and return no structure: mismatch=%q cols=%+v", evidence.Mismatch, objectDetail.Columns)
			}
			return
		}
		// The design also allows the read to be accepted, but only with the
		// structure both passes saw.
		if len(objectDetail.Columns) < 2 || objectDetail.Columns[1].Name != "Amount" {
			t.Fatalf("accepted read shows a structure neither pass saw: %+v", objectDetail.Columns)
		}
	})
}

// C7d: a content change between the passes is found by comparing content
// while modify_date is equal. Every edit tried on a live server moves the
// table's modify_date, so modify_date is stubbed: the object row's
// modify_date field is masked in both passes before they are compared. The
// adapter never uses modify_date to accept or skip a read. The edits include
// settings only NotShown can report (§5), because a feature that is named but
// not compared could change unseen between the passes.
func TestC7dContentChangeFound(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		fixture := newPaused(t, container, Options{})
		fixture.adminExec("ALTER TABLE dbo.Orders ADD CONSTRAINT CK_Orders_Amount CHECK (Amount >= 0)",
			"CREATE TRIGGER dbo.trg_Orders ON dbo.Orders AFTER INSERT AS SET NOCOUNT ON;",
			"CREATE INDEX IX_Orders_Amount ON dbo.Orders (Amount)")
		edits := []struct{ edit, section string }{
			{"ALTER TABLE dbo.Orders NOCHECK CONSTRAINT CK_Orders_Amount", "checks"},
			{"DISABLE TRIGGER dbo.trg_Orders ON dbo.Orders", "triggers"},
			{"EXEC sp_rename 'dbo.Orders.IX_Orders_Amount', 'IX_Orders_Amount2', 'INDEX'", "indexes"},
			{"ALTER TABLE dbo.Orders ADD CONSTRAINT DF_Orders_Amount DEFAULT (7) FOR Amount", "columns"},
			{"ALTER INDEX IX_Orders_Amount2 ON dbo.Orders SET (ALLOW_ROW_LOCKS = OFF)", "indexes"},
			{"ALTER TABLE dbo.Orders SET (LOCK_ESCALATION = DISABLE)", "table"},
			{"ALTER TABLE dbo.Orders ALTER COLUMN Amount ADD MASKED WITH (FUNCTION = 'default()')", "columns"},
			{"EXEC sp_settriggerorder 'dbo.trg_Orders', 'First', 'INSERT'", "trigger_events"},
			{"ALTER INDEX IX_Orders_Amount2 ON dbo.Orders REBUILD WITH (DATA_COMPRESSION = PAGE)", "storage"},
		}
		adapterConn := fixture.conn.(*conn)
		id, _ := objectID(fixture.key)
		for _, change := range edits {
			edit := change.edit
			fixture.pause.install(fixture.conn, "pass2:object")
			result, _, err := during(fixture.pause, func() (readResult, model.ReadEvidence, error) {
				return adapterConn.runRead(withTimeout(t, 60*time.Second), fixture.dbName, "detail", forObjects(1, detailSections), sql.Named("id1", id))
			}, func() { fixture.adminExec(edit) })
			if err != nil {
				t.Fatalf("%s: %v", edit, err)
			}
			first, second := result.firstPass[0], result.secondPass[0]
			modifyDate := slices.Index(first.columns, "modify_date")
			movedHint := !sameValue(first.rows[0][modifyDate], second.rows[0][modifyDate])
			first.rows[0][modifyDate], second.rows[0][modifyDate] = "stub", "stub"

			ok, where := comparePasses(result.sections, result.firstPass, result.secondPass)

			if ok || !strings.HasPrefix(where, change.section+":") {
				t.Errorf("%s: compared equal=%v, first difference %q; want a difference in section %s", edit, ok, where, change.section)
				continue
			}
			t.Logf("%s: found in %q with modify_date stubbed equal (it really moved: %v)", edit, where, movedHint)
		}
	})
}

// C7e (adapter half): continuous change gives a mismatch on every read and the
// adapter never retries on its own; failing after three attempts and keeping
// the previous unit marked stale is the core's half.
func TestC7eContinuousChange(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		fixture := newPaused(t, container, Options{})
		fixture.pause.install(fixture.conn, "pass2:object")
		for i := 0; i < 3; i++ {
			_, evidence, err := during(fixture.pause, func() (model.ObjectDetail, model.ReadEvidence, error) {
				return fixture.conn.Detail(withTimeout(t, 60*time.Second), dbRef(fixture.dbName), fixture.key)
			}, func() { fixture.adminExec(fmt.Sprintf("ALTER TABLE dbo.Orders ADD C%d int NULL", i)) })
			if err != nil || evidence.PassesMatched {
				t.Fatalf("attempt %d: err=%v matched=%v", i+1, err, evidence.PassesMatched)
			}
		}
		if got := fixture.pause.calls.Load(); got != 3 {
			t.Fatalf("%d batches for 3 calls", got)
		}
	})
}

// An error raised after rows have arrived (here, just before the trailer) is
// surfaced and no data is returned. Supports C7 and P8: the batch is read to
// its end, never taken from its first result sets alone.
func TestBatchErrorAfterRows(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		fixture := newPaused(t, container, Options{})
		adapterConn := fixture.conn.(*conn)
		adapterConn.hook = func(point hookPoint) string {
			if point == "trailer" {
				return "THROW 50002, 'troth test error after rows', 1;"
			}
			return ""
		}
		listing, _, err := fixture.conn.Names(withTimeout(t, 30*time.Second), dbRef(fixture.dbName))
		var modelErr *model.Error
		if !asModelError(err, &modelErr) || modelErr.Code != 50002 || len(listing.Objects) != 0 {
			t.Fatalf("late error: %v, %d objects", err, len(listing.Objects))
		}
		t.Logf("late error surfaced as %s code %d: %s", modelErr.Kind, modelErr.Code, modelErr.Message)
		adapterConn.hook = nil
		readNames(t, fixture.conn, fixture.dbName) // the session is usable again
	})
}
