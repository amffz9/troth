package postgres

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"troth/internal/model"
)

// pauser holds an advisory lock so that a read paused at a hook point waits
// on the server, inside its transaction, until the test releases it. The
// statement the hook inserts polls for the lock with pg_sleep, so that the
// read's own lock timeout does not end the wait. Advisory locks belong to one
// database, so the lock is held in the database the read is in.
type pauser struct {
	t      *testing.T
	key    int64
	holder *pgx.Conn
	server *liveServer
}

var pauseKeys atomic.Int64

func newPauser(t *testing.T, server *liveServer, database string) *pauser {
	return &pauser{t: t, key: 7000 + pauseKeys.Add(1), holder: admin(t, server, database), server: server}
}

func (p *pauser) hold() {
	p.t.Helper()
	execAll(p.t, p.holder, fmt.Sprintf("SELECT pg_advisory_lock(%d)", p.key))
}

func (p *pauser) release() {
	p.t.Helper()
	execAll(p.t, p.holder, fmt.Sprintf("SELECT pg_advisory_unlock(%d)", p.key))
}

func (p *pauser) statement() string {
	return fmt.Sprintf("DO $$BEGIN WHILE NOT pg_try_advisory_lock_shared(%d) LOOP PERFORM pg_sleep(0.05); END LOOP; PERFORM pg_advisory_unlock_shared(%d); END$$;", p.key, p.key)
}

// install makes conn's reads wait at point.
func (p *pauser) install(modelConn model.Conn, point string) {
	modelConn.(*conn).hook = func(reached hookPoint) string {
		if string(reached) == point {
			return p.statement()
		}
		return ""
	}
}

// waitPaused waits until a troth session sleeps in the hook.
func (p *pauser) waitPaused() {
	p.t.Helper()
	observer := admin(p.t, p.server, "")
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		var count int
		err := observer.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity WHERE application_name = 'troth' AND wait_event = 'PgSleep'`).Scan(&count)
		if err != nil {
			p.t.Fatal(err)
		}
		if count > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	p.t.Fatal("the read never reached its pause point")
}

// A table changed while a read is open is not seen half: the read shows the
// state of its snapshot, and the next read the new one.
func TestLiveConsistentRead(t *testing.T) {
	forVersions(t, func(t *testing.T, server *liveServer) {
		database := newDB(t, server)
		oracle := admin(t, server, database)
		execAll(t, oracle, `CREATE TABLE kept (a integer)`, `CREATE TABLE gone (g integer)`)
		conn := openAs(t, server, "", "", Options{})
		pause := newPauser(t, server, database)
		pause.install(conn, "before:outline_columns")
		pause.hold()
		type outcome struct {
			names    model.NamesAndEdges
			evidence model.ReadEvidence
			err      error
		}
		done := make(chan outcome, 1)
		go func() {
			names, evidence, err := conn.Names(context.Background(), dbRef(database))
			done <- outcome{names, evidence, err}
		}()
		pause.waitPaused()
		execAll(t, oracle, `ALTER TABLE kept ADD COLUMN added integer`, `CREATE TABLE fresh (f integer)`, `DROP TABLE gone`)
		pause.release()
		result := <-done
		if result.err != nil || !result.evidence.PassesMatched {
			t.Fatalf("paused read: %v %+v", result.err, result.evidence)
		}
		kept := mustFind(t, result.names, model.ClassTable, "public", "kept")
		mustFind(t, result.names, model.ClassTable, "public", "gone")
		if _, listed := find(result.names, model.ClassTable, "public", "fresh"); listed {
			t.Error("a table made after the snapshot is listed")
		}
		if columns := result.names.Outlines[kept.Key].Columns; len(columns) != 1 || columns[0].Name != "a" {
			t.Errorf("the outline shows a column added after the snapshot: %+v", columns)
		}

		adapterConn(conn).hook = nil
		after := readNames(t, conn, database)
		if _, listed := find(after, model.ClassTable, "public", "gone"); listed {
			t.Error("the dropped table is still listed")
		}
		mustFind(t, after, model.ClassTable, "public", "fresh")
		kept = mustFind(t, after, model.ClassTable, "public", "kept")
		if len(after.Outlines[kept.Key].Columns) != 2 {
			t.Errorf("the next read misses the new column: %+v", after.Outlines[kept.Key])
		}
	})
}

// A read that cannot finish is ended by the server shortly before the
// call's deadline, as a deadline error; the session stays usable.
func TestLiveReadEndsAtDeadline(t *testing.T) {
	forVersions(t, func(t *testing.T, server *liveServer) {
		database := newDB(t, server)
		conn := openAs(t, server, "", "", Options{})
		pause := newPauser(t, server, database)
		pause.install(conn, "before:objects")
		pause.hold()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		started := time.Now()
		_, _, err := conn.Names(ctx, dbRef(database))
		if errorKind(err) != model.ErrDeadline || time.Since(started) > 5*time.Second {
			t.Fatalf("after %v: %v", time.Since(started), err)
		}
		pause.release()
		adapterConn(conn).hook = nil
		readNames(t, conn, database)
	})
}

// A table held exclusively by another session does not stop the names: they
// read only catalog rows. A read that has to open the relation (the text of
// a view) fails with a lock timeout within its limit, never hangs.
func TestLiveLockedTable(t *testing.T) {
	forVersions(t, func(t *testing.T, server *liveServer) {
		database := newDB(t, server)
		holder := admin(t, server, database)
		execAll(t, holder, `CREATE TABLE locked (id integer DEFAULT 1, note text)`, `CREATE VIEW locked_view AS SELECT id FROM locked`)
		conn := openAs(t, server, "", "", Options{LockTimeout: time.Second})
		before := readNames(t, conn, database)
		table := mustFind(t, before, model.ClassTable, "public", "locked")
		view := mustFind(t, before, model.ClassView, "public", "locked_view")

		execAll(t, holder, `BEGIN`, `LOCK TABLE locked IN ACCESS EXCLUSIVE MODE`, `LOCK TABLE locked_view IN ACCESS EXCLUSIVE MODE`)
		defer execAll(t, holder, `ROLLBACK`)

		started := time.Now()
		readNames(t, conn, database)
		if elapsed := time.Since(started); elapsed > 5*time.Second {
			t.Errorf("names waited %v", elapsed)
		}

		started = time.Now()
		_, _, err := conn.Source(withTimeout(t, 30*time.Second), dbRef(database), view.Key)
		if errorKind(err) != model.ErrLockTimeout || time.Since(started) > 10*time.Second {
			t.Errorf("view source under lock after %v: %v", time.Since(started), err)
		}
		if err != nil && !strings.Contains(err.Error(), "55P03") {
			t.Errorf("lock timeout without its SQLSTATE: %v", err)
		}

		started = time.Now()
		_, _, err = conn.Detail(withTimeout(t, 30*time.Second), dbRef(database), table.Key)
		if err != nil && errorKind(err) != model.ErrLockTimeout || time.Since(started) > 10*time.Second {
			t.Errorf("table detail under lock after %v: %v", time.Since(started), err)
		}

		// The session that timed out is still good for the next read.
		readNames(t, conn, database)
	})
}

// A catalog session nobody uses is logged out after the idle timeout, and
// the next read logs in again.
func TestLiveCatalogSessionExpires(t *testing.T) {
	forVersions(t, func(t *testing.T, server *liveServer) {
		database := newDB(t, server)
		conn := openAs(t, server, "", "", Options{CatalogIdleTimeout: 300 * time.Millisecond})
		readNames(t, conn, database)
		pool, err := adapterConn(conn).poolFor(database)
		if err != nil {
			t.Fatal(err)
		}
		if pool.idleCount() != 1 {
			t.Fatalf("%d idle sessions after a read", pool.idleCount())
		}
		observer := admin(t, server, "")
		deadline := time.Now().Add(10 * time.Second)
		for {
			var count int
			if err := observer.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity WHERE application_name = 'troth' AND datname = $1`, database).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count == 0 && pool.idleCount() == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%d sessions still logged in, %d idle", count, pool.idleCount())
			}
			time.Sleep(100 * time.Millisecond)
		}
		readNames(t, conn, database)
	})
}

// The server unit and the stamp of a session in a database agree, for the
// superuser and for a role without rights.
func TestLiveServerAndProbe(t *testing.T) {
	forVersions(t, func(t *testing.T, server *liveServer) {
		database := newDB(t, server)
		role, password := newRole(t, server, "")
		for _, login := range []struct{ user, password string }{{"", ""}, {role, password}} {
			conn := openAs(t, server, login.user, login.password, Options{})
			info, databases, err := conn.Server(withTimeout(t, time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			superuser := login.user == ""
			if info.IsSysadmin != superuser || !info.CanListAll || !strings.Contains(info.Version, "PostgreSQL") ||
				info.CertSHA256 != server.leaf.SHA256 || !strings.Contains(info.TLSState, "accepted on first use") ||
				info.PeerAddress != server.container.Addr() {
				t.Errorf("server info %+v", info)
			}
			var listed *model.DatabaseEvidence
			for i, evidence := range databases {
				if evidence.Name == "template0" || evidence.Name == "template1" {
					t.Errorf("a template is listed: %s", evidence.Name)
				}
				if evidence.Name == database {
					listed = &databases[i]
				}
			}
			if listed == nil {
				t.Fatalf("%s is not listed: %+v", database, databases)
			}
			stamp, err := conn.Probe(withTimeout(t, time.Minute), dbRef(database))
			if err != nil {
				t.Fatal(err)
			}
			if *stamp.Evidence.GUID != *listed.GUID || stamp.Evidence.Name != listed.Name || stamp.Evidence.ServerName != listed.ServerName ||
				stamp.Evidence.CreateDate != listed.CreateDate || stamp.Evidence.State != "ONLINE" || stamp.Coverage != model.CoverageFull {
				t.Errorf("stamp %+v, listed %+v", stamp, *listed)
			}
			wantPrincipal := login.user
			if superuser {
				wantPrincipal = "postgres"
			}
			if stamp.Principal != wantPrincipal || info.Principal != wantPrincipal || stamp.SessionID == 0 {
				t.Errorf("principal %q / %q, session %d", stamp.Principal, info.Principal, stamp.SessionID)
			}
			if superuser && strings.HasPrefix(*listed.GUID, server.container.Addr()) {
				t.Errorf("the superuser's GUID is the address: %s", *listed.GUID)
			}
			t.Logf("login %q: GUID %s, server %s", wantPrincipal, *listed.GUID, listed.ServerName)
		}
	})
}

// A role without any right on the tables still sees every one of them:
// PostgreSQL shows every catalog row to every login.
func TestLiveRestrictedRole(t *testing.T) {
	forVersions(t, func(t *testing.T, server *liveServer) {
		database := newDB(t, server)
		execAll(t, admin(t, server, database), structureSQL...)
		role, password := newRole(t, server, "")
		reader := openAs(t, server, role, password, Options{})
		owner := openAs(t, server, "", "", Options{})
		seen, all := readNames(t, reader, database), readNames(t, owner, database)
		if len(seen.Objects) != len(all.Objects) || len(seen.Edges) != len(all.Edges) {
			t.Errorf("the reader sees %d objects and %d edges, the owner %d and %d", len(seen.Objects), len(seen.Edges), len(all.Objects), len(all.Edges))
		}
		orders := mustFind(t, seen, model.ClassTable, "sales", "orders")
		if detail := readDetail(t, reader, database, orders.Key); len(detail.Columns) != 5 || len(detail.Indexes) != 4 {
			t.Errorf("the reader's detail %d columns, %d indexes", len(detail.Columns), len(detail.Indexes))
		}

		// A wrong password is refused; a database the role may not enter, or
		// one that does not exist, is not ready.
		if _, err := New(Options{}).Open(withTimeout(t, time.Minute), profileFor(server, role), "wrong"); errorKind(err) != model.ErrLoginRefused {
			t.Errorf("wrong password: %v", err)
		}
		if _, err := reader.Probe(withTimeout(t, time.Minute), dbRef("no_such_database")); errorKind(err) != model.ErrNotReady {
			t.Errorf("missing database: %v", err)
		}
		execAll(t, admin(t, server, ""), "REVOKE CONNECT ON DATABASE "+database+" FROM PUBLIC")
		// A new Conn, because the reader's kept session is still logged in.
		fresh := openAs(t, server, role, password, Options{})
		if _, err := fresh.Probe(withTimeout(t, time.Minute), dbRef(database)); errorKind(err) != model.ErrNotReady {
			t.Errorf("database without CONNECT: %v", err)
		}
	})
}
