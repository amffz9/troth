package mysql

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

// A login with rights on part of a database sees less, and its coverage is
// unproven: a view it may use but not read the text of is hidden, a view it
// has no right on is not listed, and a procedure it may only run has no body.
func TestLiveRestrictedLogin(t *testing.T) {
	forEngines(t, func(t *testing.T, container *testkit.Container, mariaDB bool) {
		database := newDB(t, container)
		adminExec(t, admin(t, container, database),
			"CREATE TABLE t (id int PRIMARY KEY, secret int)",
			"CREATE TABLE hidden_table (x int)",
			"CREATE VIEW v_seen AS SELECT id FROM t",
			"CREATE VIEW v_hidden AS SELECT secret FROM t",
			"CREATE PROCEDURE p() SELECT 1",
		)
		user, password := newUser(t, container,
			"GRANT SELECT ON `"+database+"`.t TO %s",
			"GRANT SELECT ON `"+database+"`.v_seen TO %s",
			"GRANT EXECUTE ON PROCEDURE `"+database+"`.p TO %s",
		)
		root := openRoot(t, container)
		rootListing, _ := readNames(t, root, database)
		conn := openAs(t, container, user, password, Options{})
		info, databases, err := conn.Server(withTimeout(t, 30*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if info.IsSysadmin || info.CanListAll || !strings.HasPrefix(info.Principal, user+"@") {
			t.Errorf("restricted server info %+v", info)
		}
		listed := false
		for _, d := range databases {
			listed = listed || d.Name == database
		}
		if !listed {
			t.Errorf("the database the login has rights in is not listed")
		}
		listing, evidence := readNames(t, conn, database)
		if evidence.Stamp.Coverage != model.CoverageUnproven {
			t.Errorf("restricted coverage %s", evidence.Stamp.Coverage)
		}
		if len(listing.Objects) >= len(rootListing.Objects) {
			t.Errorf("the restricted login sees %d objects, root %d", len(listing.Objects), len(rootListing.Objects))
		}
		for _, name := range []string{"hidden_table", "v_hidden"} {
			if _, seen := find(listing, name, ""); seen {
				t.Errorf("%s is listed for a login without rights on it", name)
			}
		}
		view := mustFind(t, listing, "v_seen", model.ClassView)
		if source := readSource(t, conn, database, view.Key); source.Definition.State != model.DefHidden {
			t.Errorf("view text without SHOW VIEW: %+v", source.Definition)
		}
		procedure := mustFind(t, listing, "p", model.ClassProcedure)
		if source := readSource(t, conn, database, procedure.Key); source.Definition.State != model.DefHidden {
			t.Errorf("procedure body with EXECUTE only: %+v", source.Definition)
		}
		hidden := mustFind(t, rootListing, "v_hidden", model.ClassView)
		if _, _, err := conn.Detail(withTimeout(t, 30*time.Second), dbRef(database), hidden.Key); kindOf(err) != model.ErrNotFound {
			t.Errorf("detail of a view the login cannot see: %v", err)
		}
		results, _, err := conn.Details(withTimeout(t, 30*time.Second), dbRef(database), []model.ObjectKey{view.Key, hidden.Key})
		if err != nil || len(results) != 2 || results[0].Err != nil || kindOf(results[1].Err) != model.ErrNotFound {
			t.Errorf("details, one visible and one not: %v %+v", err, results)
		}
		if _, err := conn.Probe(withTimeout(t, 30*time.Second), dbRef("mysql")); kindOf(err) != model.ErrNotFound {
			t.Errorf("a database the login cannot see: %v", err)
		}
	})
}

// Events and MariaDB sequences are counted as not read.
func TestLiveNotRead(t *testing.T) {
	forEngines(t, func(t *testing.T, container *testkit.Container, mariaDB bool) {
		database := newDB(t, container)
		statements := []string{"CREATE EVENT e ON SCHEDULE EVERY 1 DAY DISABLE DO SELECT 1", "CREATE EVENT e2 ON SCHEDULE EVERY 1 DAY DISABLE DO SELECT 1"}
		if mariaDB {
			statements = append(statements, "CREATE SEQUENCE s")
		}
		adminExec(t, admin(t, container, database), statements...)
		listing, _ := readNames(t, openRoot(t, container), database)
		counts := map[string]int{}
		for _, unread := range listing.NotRead {
			counts[unread.Kind] = unread.Count
		}
		if counts["event"] != 2 {
			t.Errorf("not read: %+v", listing.NotRead)
		}
		if mariaDB && counts["sequence"] != 1 {
			t.Errorf("not read: %+v", listing.NotRead)
		}
		if _, listed := find(listing, "s", ""); listed {
			t.Errorf("the sequence is listed as an object")
		}
	})
}

// The consistency finding (doc.go). A read is paused after its first
// section, the database is changed, and the read goes on. On MySQL the read
// is one pass inside START TRANSACTION WITH CONSISTENT SNAPSHOT, READ ONLY,
// whose view of information_schema does not move: it sees the database as it
// was. On MariaDB the snapshot does not hold for information_schema, so the
// read is two passes, and they differ: the read gives no data and says why.
func TestLiveConsistency(t *testing.T) {
	forEngines(t, func(t *testing.T, container *testkit.Container, mariaDB bool) {
		database := newDB(t, container)
		pool := admin(t, container, database)
		adminExec(t, pool, "CREATE TABLE t (a int PRIMARY KEY)", "CREATE TABLE u (a int)")
		lockName := randomName("pause_")
		holder, err := pool.Conn(withTimeout(t, time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		defer holder.Close()
		var got int
		if err := holder.QueryRowContext(withTimeout(t, time.Minute), "SELECT GET_LOCK(?, 10)", lockName).Scan(&got); err != nil || got != 1 {
			t.Fatalf("lock: %v %d", err, got)
		}
		a := New(Options{})
		pausing := true
		var mu sync.Mutex
		a.hooks.pause = func() string {
			mu.Lock()
			defer mu.Unlock()
			if !pausing {
				return ""
			}
			pausing = false // only the read under test waits
			return "DO GET_LOCK('" + lockName + "', 60)"
		}
		conn, err := a.Open(withTimeout(t, 30*time.Second), profileFor(container.Port, "root"), container.Password)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		type outcome struct {
			listing  model.NamesAndEdges
			evidence model.ReadEvidence
			err      error
		}
		done := make(chan outcome, 1)
		go func() {
			listing, evidence, err := conn.Names(withTimeout(t, 2*time.Minute), dbRef(database))
			done <- outcome{listing, evidence, err}
		}()
		waitForWaiter(t, pool, lockName)
		adminExec(t, pool, "ALTER TABLE t ADD COLUMN b int", "CREATE TABLE v (x int)", "DROP TABLE u")
		if _, err := holder.ExecContext(withTimeout(t, time.Minute), "DO RELEASE_LOCK(?)", lockName); err != nil {
			t.Fatal(err)
		}
		var result outcome
		select {
		case result = <-done:
		case <-time.After(2 * time.Minute):
			t.Fatal("the paused read never finished")
		}
		if result.err != nil {
			t.Fatalf("names: %v", result.err)
		}
		if want := map[bool]model.ReadMethod{true: model.ReadTwoPass, false: model.ReadSnapshot}[mariaDB]; result.evidence.Method != want {
			t.Errorf("the read says it was made by %q, want %q", result.evidence.Method, want)
		}
		if mariaDB {
			if result.evidence.PassesMatched || result.evidence.Mismatch == "" || len(result.listing.Objects) != 0 {
				t.Errorf("MariaDB: the passes should differ: %+v, %d objects", result.evidence, len(result.listing.Objects))
			}
			t.Logf("MariaDB: two passes differ as expected: %s", result.evidence.Mismatch)
			return
		}
		if !result.evidence.PassesMatched {
			t.Fatalf("MySQL: the snapshot read did not hold: %s", result.evidence.Mismatch)
		}
		var names []string
		for _, object := range result.listing.Objects {
			if object.Key.Class == model.ClassTable {
				names = append(names, object.Name)
			}
		}
		table := mustFind(t, result.listing, "t", model.ClassTable)
		if strings.Join(names, ",") != "t,u" || len(result.listing.Outlines[table.Key].Columns) != 1 {
			t.Errorf("MySQL: the read saw the change made during it: tables %v, columns of t %+v", names, result.listing.Outlines[table.Key].Columns)
		}
		// The next read sees the change.
		listing, _ := readNames(t, conn, database)
		if _, listed := find(listing, "v", model.ClassTable); !listed {
			t.Errorf("the read after the change does not see it")
		}
	})
}

// waitForWaiter waits until a session waits on the named user lock.
func waitForWaiter(t *testing.T, pool *sql.DB, lockName string) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		var n int
		err := pool.QueryRowContext(withTimeout(t, 10*time.Second),
			"SELECT COUNT(*) FROM information_schema.PROCESSLIST WHERE INFO LIKE CONCAT('%GET_LOCK(''', ?, '''%') AND ID <> CONNECTION_ID()", lockName).Scan(&n)
		if err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the read never reached the pause")
}

// A locked object gives a lock timeout within the limit; nothing hangs.
//
// On MySQL, SHOW CREATE TRIGGER waits for a table with an ALTER queued
// behind an open transaction, and gives up after lock_wait_timeout. MariaDB's
// catalog reads were measured not to wait in the same place (11.8), so there
// the test asserts that the read finishes. On both, a query tab's SELECT on a
// table another session locked for writing gives up after the careful
// session's lock wait.
func TestLiveLockTimeout(t *testing.T) {
	forEngines(t, func(t *testing.T, container *testkit.Container, mariaDB bool) {
		database := newDB(t, container)
		pool := admin(t, container, database)
		adminExec(t, pool, "CREATE TABLE t (a int)", "CREATE TRIGGER tr BEFORE INSERT ON t FOR EACH ROW SET NEW.a = NEW.a")
		conn := openAs(t, container, "root", container.Password, Options{LockTimeout: 2 * time.Second})
		listing, _ := readNames(t, conn, database)
		trigger := mustFind(t, listing, "tr", model.ClassTrigger)

		reader, err := pool.Conn(withTimeout(t, time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		for _, statement := range []string{"BEGIN", "SELECT * FROM t"} {
			if _, err := reader.ExecContext(withTimeout(t, time.Minute), statement); err != nil {
				t.Fatal(err)
			}
		}
		alterDone := make(chan error, 1)
		go func() {
			alterer, err := container.MySQLAdmin(database)
			if err != nil {
				alterDone <- err
				return
			}
			defer alterer.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			session, err := alterer.Conn(ctx)
			if err != nil {
				alterDone <- err
				return
			}
			defer session.Close()
			if _, err := session.ExecContext(ctx, "SET SESSION lock_wait_timeout = 60"); err != nil {
				alterDone <- err
				return
			}
			_, err = session.ExecContext(ctx, "ALTER TABLE t ADD COLUMN b int")
			alterDone <- err
		}()
		waitForState(t, pool, "Waiting for table metadata lock")

		started := time.Now()
		_, _, err = conn.Source(withTimeout(t, time.Minute), dbRef(database), trigger.Key)
		took := time.Since(started)
		if mariaDB {
			if err != nil || took > 10*time.Second {
				t.Errorf("MariaDB: trigger source under a pending ALTER: %v after %v", err, took)
			}
		} else if kindOf(err) != model.ErrLockTimeout || took > 20*time.Second {
			t.Errorf("MySQL: trigger source under a pending ALTER: %v after %v", err, took)
		}
		// The catalog connection is still usable.
		if _, err := conn.Probe(withTimeout(t, 30*time.Second), dbRef(database)); err != nil {
			t.Errorf("probe after the lock timeout: %v", err)
		}
		if _, err := reader.ExecContext(withTimeout(t, time.Minute), "COMMIT"); err != nil {
			t.Fatal(err)
		}
		if err := <-alterDone; err != nil {
			t.Fatalf("alter: %v", err)
		}

		// A query tab on a table locked for writing.
		locker, err := pool.Conn(withTimeout(t, time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		defer locker.Close()
		if _, err := locker.ExecContext(withTimeout(t, time.Minute), "LOCK TABLES t WRITE"); err != nil {
			t.Fatal(err)
		}
		defer locker.ExecContext(context.Background(), "UNLOCK TABLES")
		session := openQuery(t, conn, database, true)
		var r recorder
		started = time.Now()
		err = session.Run(withTimeout(t, time.Minute), "SELECT * FROM t", &r)
		took = time.Since(started)
		events := r.all()
		if err != nil || len(events) != 1 || !strings.HasPrefix(events[0], "error 1205 line 1:") || took > 20*time.Second {
			t.Errorf("careful select of a locked table: %v after %v: %q", err, took, events)
		}
	})
}

// waitForState waits until a session shows the given state.
func waitForState(t *testing.T, pool *sql.DB, state string) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		var n int
		if err := pool.QueryRowContext(withTimeout(t, 10*time.Second),
			"SELECT COUNT(*) FROM information_schema.PROCESSLIST WHERE STATE = ?", state).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("no session reached %q", state)
}

// A certificate that differs from the pinned one stops the login before the
// password is judged: even a wrong password gives a TLS error naming the
// certificate, never a refused login. (The fake server in the unit tests
// shows that nothing of the login is sent.)
func TestLivePinMismatch(t *testing.T) {
	forEngines(t, func(t *testing.T, container *testkit.Container, mariaDB bool) {
		info, _, err := openRoot(t, container).Server(withTimeout(t, 30*time.Second))
		if err != nil || info.CertSHA256 == "" {
			t.Fatalf("server: %v %+v", err, info)
		}
		profile := profileFor(container.Port, "root")
		profile.PinnedCert = strings.Repeat("0", 64)
		for _, password := range []string{container.Password, "wrong-password"} {
			_, err := New(Options{}).Open(withTimeout(t, 30*time.Second), profile, password)
			var e *model.Error
			if kindOf(err) != model.ErrTLS || !asModelError(err, &e) || e.PresentedCert != info.CertSHA256 {
				t.Errorf("pin mismatch: %v", err)
			}
			if err != nil && strings.Contains(err.Error(), password) {
				t.Errorf("the error shows the password")
			}
		}
		profile.PinnedCert = info.CertSHA256
		conn, err := New(Options{}).Open(withTimeout(t, 30*time.Second), profile, container.Password)
		if err != nil {
			t.Fatalf("the matching pin: %v", err)
		}
		conn.Close()
		// Verify fails: the image's certificate is self-signed.
		profile.PinnedCert, profile.TLSPolicy = "", model.TLSVerify
		if _, err := New(Options{}).Open(withTimeout(t, 30*time.Second), profile, container.Password); kindOf(err) != model.ErrTLS {
			t.Errorf("verify against a self-signed certificate: %v", err)
		}
	})
}

// Wrong passwords and unknown databases.
func TestLiveRefusals(t *testing.T) {
	forEngines(t, func(t *testing.T, container *testkit.Container, mariaDB bool) {
		_, err := New(Options{}).Open(withTimeout(t, 30*time.Second), profileFor(container.Port, "root"), "not-the-password")
		if kindOf(err) != model.ErrLoginRefused || strings.Contains(err.Error(), "not-the-password") {
			t.Errorf("wrong password: %v", err)
		}
		conn := openRoot(t, container)
		if _, _, err := conn.Names(withTimeout(t, 30*time.Second), dbRef("no_such_database")); kindOf(err) != model.ErrNotFound {
			t.Errorf("names of a missing database: %v", err)
		}
		if _, err := conn.OpenQuery(withTimeout(t, 30*time.Second), dbRef("no_such_database"), model.QueryOptions{}); kindOf(err) != model.ErrNotFound {
			t.Errorf("query in a missing database: %v", err)
		}
	})
}

// A server without TLS: refused under verify and pin, allowed under
// trust-unverified, where the TLS state says it is not encrypted.
func TestLiveServerWithoutTLS(t *testing.T) {
	for _, e := range engines {
		t.Run(e.tag, func(t *testing.T) {
			args := []string{"--tls-version="}
			if testkit.IsMariaDB(e.image) {
				args = []string{"--skip-ssl"}
			}
			container := serverFor(t, e.tag+"-notls", testkit.MySQLOptions{Image: e.image, Tag: e.tag + "-notls", ServerArgs: args})
			logEngineBuild(t, container)
			for _, policy := range []model.TLSPolicy{model.TLSVerify, model.TLSPinFirstUse} {
				profile := profileFor(container.Port, "root")
				profile.TLSPolicy = policy
				if _, err := New(Options{}).Open(withTimeout(t, 30*time.Second), profile, container.Password); kindOf(err) != model.ErrTLS {
					t.Errorf("%s: %v", policy, err)
				}
			}
			profile := profileFor(container.Port, "root")
			profile.TLSPolicy = model.TLSTrustAnyway
			conn, err := New(Options{}).Open(withTimeout(t, 30*time.Second), profile, container.Password)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			info, _, err := conn.Server(withTimeout(t, 30*time.Second))
			if err != nil || !strings.HasPrefix(info.TLSState, "NOT encrypted") || info.CertSHA256 != "" {
				t.Errorf("server without TLS: %v %+v", err, info)
			}
		})
	}
}
