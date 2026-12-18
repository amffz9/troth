package mssql

import (
	"context"
	"sync"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

// One session per database serves every call, also calls made together, and
// stays open between them.
func TestOneSessionPerDatabase(t *testing.T) {
	container := sharedServer(t, "2022")
	names := []string{newDB(t, container, ""), newDB(t, container, "")}
	conn := openSA(t, container)

	sessionIDs := map[string]map[int]bool{names[0]: {}, names[1]: {}}
	var mu sync.Mutex
	probe := func(name string) {
		stamp, err := conn.Probe(withTimeout(t, 30*time.Second), dbRef(name))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		sessionIDs[name][stamp.SessionID] = true
	}
	var calls sync.WaitGroup
	for range 10 {
		for _, name := range names {
			calls.Go(func() { probe(name) })
		}
	}
	calls.Wait()
	time.Sleep(time.Second)

	for _, name := range names {
		probe(name)
		if len(sessionIDs[name]) != 1 {
			t.Errorf("%s was read through sessions %v, want one", name, sessionIDs[name])
		}
		var open int
		if err := admin(t, container, "master").QueryRow(
			`SELECT COUNT(*) FROM sys.dm_exec_sessions WHERE program_name = N'troth' AND database_id = DB_ID(@p1)`, name).Scan(&open); err != nil {
			t.Fatal(err)
		}
		if open != 1 {
			t.Errorf("%s has %d open sessions, want 1", name, open)
		}
	}
}

func TestCatalogExpiryLeavesQueryTransactionAlone(t *testing.T) {
	container := sharedServer(t, "2022")
	name := newDB(t, container, "")
	connection := openAs(t, container, "sa", container.Password, Options{CatalogIdleTimeout: 100 * time.Millisecond})
	query := openQueryOn(t, connection, name)
	runBatch(t, query, "BEGIN TRAN; CREATE TABLE #kept (a int); INSERT #kept VALUES (1);")
	if _, err := connection.Probe(withTimeout(t, 30*time.Second), dbRef(name)); err != nil {
		t.Fatal(err)
	}
	pool, err := connection.(*conn).poolFor(name)
	if err != nil {
		t.Fatal(err)
	}
	waitForIdleCleanup(t, pool)
	if _, err := connection.Probe(withTimeout(t, 30*time.Second), dbRef(name)); err != nil {
		t.Fatal(err)
	}
	if placeOf(t, query).Transactions != 1 {
		t.Fatal("catalog expiry ended a query transaction")
	}
	wantLines(t, runBatch(t, query, "SELECT a FROM #kept;"), "columns a int", "row <1>")
	runBatch(t, query, "ROLLBACK;")
}

// A kept session can die unnoticed. The next call finds out before it reads
// anything, logs in again and succeeds.
func TestDeadSessionIsReplaced(t *testing.T) {
	container := sharedServer(t, "2022")
	dbName := newDB(t, container, "")
	proxy, err := testkit.NewProxy(container.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	conn, err := openProfile(withTimeout(t, 30*time.Second), profileFor("127.0.0.1", proxy.Port(), "sa"), container.Password, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	before, err := conn.Probe(withTimeout(t, 30*time.Second), dbRef(dbName))
	if err != nil {
		t.Fatal(err)
	}

	proxy.ResetAll()
	if _, err := conn.Probe(withTimeout(t, 30*time.Second), dbRef(dbName)); err != nil {
		t.Errorf("the first call after the connection was cut: %v", err)
	}

	// Ended by the server, as when an administrator kills it.
	adminExec(t, admin(t, container, "master"), `DECLARE @kill nvarchar(50) = (SELECT TOP 1 N'KILL ' + CAST(session_id AS nvarchar(10))
FROM sys.dm_exec_sessions WHERE program_name = N'troth' AND database_id = DB_ID(N'`+dbName+`') ORDER BY login_time DESC); EXEC (@kill)`)
	after, err := conn.Probe(withTimeout(t, 30*time.Second), dbRef(dbName))
	if err != nil {
		t.Errorf("the first call after the session was killed: %v", err)
	}
	if after.Evidence.CreateDate != before.Evidence.CreateDate || after.Evidence.ServerName != before.Evidence.ServerName {
		t.Errorf("before %+v, after %+v", before, after)
	}

	// With the server gone there is nothing to log in to, and the call says so.
	proxy.ResetAll()
	proxy.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err = conn.Probe(ctx, dbRef(dbName))
	expectKind(t, err, model.ErrUnreachable)
}
