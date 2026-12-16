package mssql

import (
	"context"
	"database/sql"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"troth/internal/model"
)

// appLockWait is the statement the pause hook inserts: wait for a shared
// application lock that the test holds exclusively, then release it.
func appLockWait(resource string, sequence int) string {
	resultVariable := "@troth_test_rc" + strconv.Itoa(sequence)
	return "DECLARE " + resultVariable + " int; EXEC " + resultVariable + " = sp_getapplock @Resource = N'" + resource +
		"', @LockMode = 'Shared', @LockOwner = 'Session', @LockTimeout = 120000; IF " + resultVariable +
		" < 0 THROW 50001, 'test pause hook did not get its lock', 1; EXEC sp_releaseapplock @Resource = N'" +
		resource + "', @LockOwner = 'Session';"
}

// pauser holds an application lock in one database so that a read paused at
// a hook point waits on the server until the test releases it.
type pauser struct {
	t        *testing.T
	resource string
	admin    *sql.Conn
	master   *sql.DB
	calls    atomic.Int32
}

func newPauser(t *testing.T, adminDB *sql.DB, master *sql.DB) *pauser {
	t.Helper()
	session, err := adminDB.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return &pauser{t: t, resource: randomName("troth_pause_"), admin: session, master: master}
}

// hold takes the lock exclusively.
func (p *pauser) hold() {
	p.t.Helper()
	var returnCode int
	err := p.admin.QueryRowContext(context.Background(),
		"DECLARE @rc int; EXEC @rc = sp_getapplock @Resource = @r, @LockMode = 'Exclusive', @LockOwner = 'Session', @LockTimeout = 0; SELECT @rc",
		sql.Named("r", p.resource)).Scan(&returnCode)
	if err != nil || returnCode < 0 {
		p.t.Fatalf("hold applock: %v rc=%d", err, returnCode)
	}
}

func (p *pauser) release() {
	p.t.Helper()
	if _, err := p.admin.ExecContext(context.Background(), "EXEC sp_releaseapplock @Resource = @r, @LockOwner = 'Session'", sql.Named("r", p.resource)); err != nil {
		p.t.Fatalf("release applock: %v", err)
	}
}

// install sets the hook on conn to wait at point.
func (p *pauser) install(modelConn model.Conn, point string) {
	adapterConn := modelConn.(*conn)
	pauses := 0
	adapterConn.hook = func(reached hookPoint) string {
		if string(reached) == point {
			pauses++
			p.calls.Add(1)
			return appLockWait(p.resource, pauses)
		}
		return ""
	}
}

// remove takes the hook off conn again.
func (p *pauser) remove(modelConn model.Conn) { modelConn.(*conn).hook = nil }

// waitBlocked waits until a troth session is waiting on a lock.
func (p *pauser) waitBlocked() {
	p.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		var count int
		err := p.master.QueryRow(`SELECT COUNT(*) FROM sys.dm_exec_requests AS r JOIN sys.dm_exec_sessions AS s ON s.session_id = r.session_id
WHERE s.program_name = N'troth' AND r.wait_type LIKE N'LCK_M_%'`).Scan(&count)
		if err != nil {
			p.t.Fatal(err)
		}
		if count > 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	p.t.Fatal("the read never reached its pause point")
}

// during runs read in the background, waits until it is paused, runs change,
// then releases the read and returns its outcome.
func during[T any](pause *pauser, read func() (T, model.ReadEvidence, error), change func()) (T, model.ReadEvidence, error) {
	type result struct {
		value    T
		evidence model.ReadEvidence
		err      error
	}
	pause.hold()
	outcomes := make(chan result, 1)
	go func() {
		value, evidence, err := read()
		outcomes <- result{value, evidence, err}
	}()
	pause.waitBlocked()
	change()
	pause.release()
	select {
	case outcome := <-outcomes:
		return outcome.value, outcome.evidence, outcome.err
	case <-time.After(90 * time.Second):
		panic("paused read did not finish")
	}
}
