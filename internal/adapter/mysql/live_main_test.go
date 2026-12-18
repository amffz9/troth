package mysql

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

// Live tests run only with TROTH_LIVE=1. They start their own labelled
// containers (testkit/mysql.go) and remove every container of this run when
// it ends.

type engine struct{ tag, image string }

var engines = []engine{
	{"mysql", testkit.ImageMySQL84},
	{"mariadb", testkit.ImageMariaDB11},
}

type liveServer struct {
	once      sync.Once
	container *testkit.Container
	err       error
}

var (
	serversMu sync.Mutex
	servers   = map[string]*liveServer{}
)

func TestMain(m *testing.M) {
	if testkit.LiveEnabled() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		removed, _ := testkit.RemoveStale(ctx, testkit.StaleAfter)
		cancel()
		if len(removed) > 0 {
			fmt.Fprintf(os.Stderr, "live: removed test containers older than %v left by other runs: %v\n", testkit.StaleAfter, removed)
		}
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

func needLive(t *testing.T) {
	t.Helper()
	if !testkit.LiveEnabled() {
		t.Skip("TROTH_LIVE=1 not set: behaviour against a real MySQL or MariaDB stays unproven by this run")
	}
}

// serverFor returns a container started once per key: an image and its
// server arguments.
func serverFor(t *testing.T, key string, options testkit.MySQLOptions) *testkit.Container {
	t.Helper()
	needLive(t)
	serversMu.Lock()
	shared, ok := servers[key]
	if !ok {
		shared = &liveServer{}
		servers[key] = shared
	}
	serversMu.Unlock()
	shared.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
		defer cancel()
		shared.container, shared.err = testkit.StartMySQL(ctx, options)
		if shared.err == nil {
			shared.err = shared.container.WaitMySQLReady(ctx, 5*time.Minute)
		}
	})
	if shared.err != nil {
		t.Fatalf("container %s: %v", key, shared.err)
	}
	return shared.container
}

func sharedServer(t *testing.T, e engine) *testkit.Container {
	t.Helper()
	container := serverFor(t, e.tag, testkit.MySQLOptions{Image: e.image, Tag: e.tag})
	logEngineBuild(t, container)
	return container
}

// logEngineBuild records which build answered: an image tag such as
// mysql:8.4 does not identify it (§9).
func logEngineBuild(t *testing.T, container *testkit.Container) {
	t.Helper()
	pool := admin(t, container, "")
	var version string
	if err := pool.QueryRowContext(withTimeout(t, 30*time.Second), "SELECT VERSION()").Scan(&version); err != nil {
		t.Fatalf("engine build: %v", err)
	}
	t.Logf("engine: %s (image %s)", version, container.Image)
}

// forEngines runs a test on MySQL and on MariaDB.
func forEngines(t *testing.T, run func(t *testing.T, container *testkit.Container, mariaDB bool)) {
	for _, e := range engines {
		t.Run(e.tag, func(t *testing.T) {
			run(t, sharedServer(t, e), testkit.IsMariaDB(e.image))
		})
	}
}

func randomName(prefix string) string {
	random := make([]byte, 5)
	rand.Read(random)
	return prefix + hex.EncodeToString(random)
}

func admin(t *testing.T, container *testkit.Container, database string) *sql.DB {
	t.Helper()
	pool, err := container.MySQLAdmin(database)
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(4)
	t.Cleanup(func() { pool.Close() })
	return pool
}

func adminExec(t *testing.T, pool *sql.DB, statements ...string) {
	t.Helper()
	for _, statement := range statements {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		_, err := pool.ExecContext(ctx, statement)
		cancel()
		if err != nil {
			t.Fatalf("admin: %v\n%s", err, statement)
		}
	}
}

// newDB creates a database for one test and drops it afterwards.
func newDB(t *testing.T, container *testkit.Container) string {
	t.Helper()
	name := randomName("tt_")
	adminExec(t, admin(t, container, ""), "CREATE DATABASE `"+name+"`")
	t.Cleanup(func() {
		pool, err := container.MySQLAdmin("")
		if err != nil {
			return
		}
		defer pool.Close()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		pool.ExecContext(ctx, "SET SESSION foreign_key_checks = 0")
		pool.ExecContext(ctx, "DROP DATABASE IF EXISTS `"+name+"`")
	})
	return name
}

// newUser creates a login for one test and drops it afterwards.
func newUser(t *testing.T, container *testkit.Container, grants ...string) (string, string) {
	t.Helper()
	user, password := randomName("u_"), "Pw-"+randomName("")
	pool := admin(t, container, "")
	adminExec(t, pool, "CREATE USER `"+user+"`@'%' IDENTIFIED BY '"+password+"'")
	for _, grant := range grants {
		adminExec(t, pool, fmt.Sprintf(grant, "`"+user+"`@'%'"))
	}
	t.Cleanup(func() {
		pool, err := container.MySQLAdmin("")
		if err != nil {
			return
		}
		defer pool.Close()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		pool.ExecContext(ctx, "DROP USER IF EXISTS `"+user+"`@'%'")
	})
	return user, password
}

func profileFor(port int, user string) model.Profile {
	return model.Profile{
		ID: "p-test", Label: "test", Colour: "blue", Glyph: "T", Engine: model.EngineMySQL,
		Host: "127.0.0.1", Port: port, TLSPolicy: model.TLSPinFirstUse, User: user,
	}
}

func openAs(t *testing.T, container *testkit.Container, user, password string, opts Options) model.Conn {
	t.Helper()
	conn, err := New(opts).Open(withTimeout(t, 30*time.Second), profileFor(container.Port, user), password)
	if err != nil {
		t.Fatalf("open as %s: %v", user, err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func openRoot(t *testing.T, container *testkit.Container) model.Conn {
	return openAs(t, container, "root", container.Password, Options{})
}

func dbRef(name string) model.DatabaseRef {
	return model.DatabaseRef{Profile: "p-test", ID: model.DatabaseID("id-" + name), Name: name}
}

func withTimeout(t *testing.T, timeout time.Duration) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	t.Cleanup(cancel)
	return ctx
}

// readNames reads names and fails the test unless the read was consistent.
func readNames(t *testing.T, conn model.Conn, database string) (model.NamesAndEdges, model.ReadEvidence) {
	t.Helper()
	listing, evidence, err := conn.Names(withTimeout(t, 60*time.Second), dbRef(database))
	if err != nil {
		t.Fatalf("names: %v", err)
	}
	if !evidence.PassesMatched {
		t.Fatalf("names: passes differ: %s", evidence.Mismatch)
	}
	if evidence.Stamp.Evidence.Name != database {
		t.Fatalf("names: read from %q, asked %q", evidence.Stamp.Evidence.Name, database)
	}
	return listing, evidence
}

func readDetail(t *testing.T, conn model.Conn, database string, key model.ObjectKey) model.ObjectDetail {
	t.Helper()
	detail, evidence, err := conn.Detail(withTimeout(t, 60*time.Second), dbRef(database), key)
	if err != nil {
		t.Fatalf("detail of %s: %v", key.Name, err)
	}
	if !evidence.PassesMatched {
		t.Fatalf("detail of %s: passes differ: %s", key.Name, evidence.Mismatch)
	}
	return detail
}

func readSource(t *testing.T, conn model.Conn, database string, key model.ObjectKey) model.SourceText {
	t.Helper()
	source, evidence, err := conn.Source(withTimeout(t, 60*time.Second), dbRef(database), key)
	if err != nil {
		t.Fatalf("source of %s: %v", key.Name, err)
	}
	if !evidence.PassesMatched {
		t.Fatalf("source of %s: passes differ: %s", key.Name, evidence.Mismatch)
	}
	return source
}

func find(listing model.NamesAndEdges, name string, class model.Class) (model.Object, bool) {
	for _, object := range listing.Objects {
		if object.Name == name && (class == "" || object.Key.Class == class) {
			return object, true
		}
	}
	return model.Object{}, false
}

func mustFind(t *testing.T, listing model.NamesAndEdges, name string, class model.Class) model.Object {
	t.Helper()
	object, ok := find(listing, name, class)
	if !ok {
		t.Fatalf("%s (%s) not listed", name, class)
	}
	return object
}

func kindOf(err error) model.ErrorKind {
	var modelErr *model.Error
	if errors.As(err, &modelErr) {
		return modelErr.Kind
	}
	return ""
}

func asModelError(err error, target **model.Error) bool { return errors.As(err, target) }
