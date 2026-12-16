package endtoend

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"troth/internal/testkit"
)

func TestMain(m *testing.M) {
	if testkit.LiveEnabled() {
		// Containers left behind by an earlier run that crashed.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		testkit.RemoveStale(ctx, testkit.StaleAfter)
		cancel()
	}
	code := m.Run()
	if testkit.LiveEnabled() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		removed, err := testkit.RemoveRun(ctx)
		cancel()
		fmt.Fprintf(os.Stderr, "live: removed this run's test containers %v (err %v)\n", removed, err)
	}
	os.Exit(code)
}

// sharedServer is used by every test that does not stop or replace its server.
var sharedServer struct {
	once      sync.Once
	container *testkit.Container
	err       error
}

func needLive(t *testing.T) {
	t.Helper()
	if !testkit.LiveEnabled() {
		t.Skip("TROTH_LIVE=1 not set: the joined core and adapter stay unproven by this run")
	}
}

func shared(t *testing.T) *testkit.Container {
	t.Helper()
	needLive(t)
	sharedServer.once.Do(func() {
		sharedServer.container, sharedServer.err = startReady("shared")
	})
	if sharedServer.err != nil {
		t.Fatalf("shared server: %v", sharedServer.err)
	}
	return sharedServer.container
}

// ownServer starts a server that this test may stop or replace.
func ownServer(t *testing.T, tag string) *testkit.Container {
	t.Helper()
	needLive(t)
	container, err := startReady(tag)
	if err != nil {
		t.Fatalf("server %s: %v", tag, err)
	}
	removeAfter(t, container)
	return container
}

func startReady(tag string) (*testkit.Container, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	container, err := testkit.Start(ctx, testkit.StartOptions{Image: testkit.Image2022, Tag: "e2e-" + tag})
	if err != nil {
		return nil, err
	}
	return container, container.WaitReady(ctx, 3*time.Minute)
}

func removeAfter(t *testing.T, container *testkit.Container) {
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		container.Remove(ctx) // fails harmlessly for a container already replaced
	})
}

// proxyTo puts an address in front of a server that can later be redirected.
func proxyTo(t *testing.T, server *testkit.Container) *testkit.Proxy {
	t.Helper()
	proxy, err := testkit.NewProxy(server.Addr())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { proxy.Close() })
	return proxy
}

// run executes statements as sa, over a connection Troth knows nothing about.
func run(t *testing.T, server *testkit.Container, database string, statements ...string) {
	t.Helper()
	pool, err := server.Admin(database)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for _, statement := range statements {
		if _, err := pool.ExecContext(ctx, statement); err != nil {
			t.Fatalf("admin in %s: %v\n%s", database, err, statement)
		}
	}
}

// makeDatabase creates a database, runs statements in it, and drops it when
// the test ends if its server is still there.
func makeDatabase(t *testing.T, server *testkit.Container, name string, statements ...string) {
	t.Helper()
	run(t, server, "master", "CREATE DATABASE ["+name+"]")
	t.Cleanup(func() { dropDatabase(server, name) })
	run(t, server, name, statements...)
}

func dropDatabase(server *testkit.Container, name string) error {
	pool, err := server.Admin("master")
	if err != nil {
		return err
	}
	defer pool.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	statement := strings.ReplaceAll(`IF DB_ID(N'$') IS NOT NULL BEGIN
  IF DATABASEPROPERTYEX(N'$', 'Status') = N'ONLINE' ALTER DATABASE [$] SET SINGLE_USER WITH ROLLBACK IMMEDIATE;
  DROP DATABASE [$];
END`, "$", name)
	_, err = pool.ExecContext(ctx, statement)
	return err
}

// makeLogin creates the same login on each server and returns its password.
func makeLogin(t *testing.T, login string, servers ...*testkit.Container) string {
	t.Helper()
	const password = "L0gin!for-e2e-tests"
	for _, server := range servers {
		run(t, server, "master", "CREATE LOGIN ["+login+"] WITH PASSWORD = N'"+password+"'")
		t.Cleanup(func() {
			if pool, err := server.Admin("master"); err == nil {
				pool.Exec("DROP LOGIN [" + login + "]")
				pool.Close()
			}
		})
	}
	return password
}

// makeSysadminLogin is makeLogin with every right. With one login valid on two
// servers, only the servers' identities can tell them apart.
func makeSysadminLogin(t *testing.T, login string, servers ...*testkit.Container) string {
	t.Helper()
	password := makeLogin(t, login, servers...)
	for _, server := range servers {
		run(t, server, "master", "ALTER SERVER ROLE sysadmin ADD MEMBER ["+login+"]")
	}
	return password
}

// catalogColumns asks the server itself, independently of the adapter.
func catalogColumns(t *testing.T, server *testkit.Container, database, table string) string {
	t.Helper()
	pool, err := server.Admin(database)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var list string
	err = pool.QueryRow(`SELECT STRING_AGG(COLUMN_NAME + ' ' + DATA_TYPE, ', ') WITHIN GROUP (ORDER BY ORDINAL_POSITION)
FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_SCHEMA + '.' + TABLE_NAME = @table`, sql.Named("table", table)).Scan(&list)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// waitOnline waits until the server itself says the database is online.
func waitOnline(t *testing.T, server *testkit.Container, database string) {
	t.Helper()
	pool, err := server.Admin("master")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		var state string
		err := pool.QueryRow("SELECT state_desc FROM sys.databases WHERE name = @name", sql.Named("name", database)).Scan(&state)
		if err == nil && state == "ONLINE" {
			return
		}
	}
	t.Fatalf("%s did not come online", database)
}
