package mssql

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

// Live tests run only with TROTH_LIVE=1. They start their own labelled
// containers and remove every troth-test-* container when the run ends.

var versions = []struct{ tag, image string }{
	{"2022", testkit.Image2022},
	{"2019", testkit.Image2019},
}

type liveServer struct {
	once      sync.Once
	container *testkit.Container
	err       error
}

var servers = map[string]*liveServer{"2022": {}, "2019": {}}

func TestMain(m *testing.M) {
	if testkit.LiveEnabled() {
		// Containers left by an earlier run that crashed; a run in progress
		// elsewhere is younger than the limit and is left alone.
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
		t.Skip("TROTH_LIVE=1 not set: behaviour against a real SQL Server stays unproven by this run")
	}
}

// sharedServer returns the shared container for a version, starting it once,
// and logs the engine build it runs.
func sharedServer(t *testing.T, tag string) *testkit.Container {
	t.Helper()
	needLive(t)
	shared := servers[tag]
	shared.once.Do(func() {
		img := testkit.Image2022
		if tag == "2019" {
			img = testkit.Image2019
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		shared.container, shared.err = testkit.Start(ctx, testkit.StartOptions{Image: img, Tag: tag})
		if shared.err == nil {
			shared.err = shared.container.WaitReady(ctx, 3*time.Minute)
		}
	})
	if shared.err != nil {
		t.Fatalf("container %s: %v", tag, shared.err)
	}
	logEngineBuild(t, shared.container)
	return shared.container
}

// logEngineBuild records which engine build answered, from SELECT @@VERSION:
// an image tag such as 2022-latest does not identify the build (§9).
func logEngineBuild(t *testing.T, container *testkit.Container) {
	t.Helper()
	pool, err := container.Admin("master")
	if err != nil {
		t.Fatalf("engine build: %v", err)
	}
	defer pool.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var version string
	if err := pool.QueryRowContext(ctx, "SELECT @@VERSION").Scan(&version); err != nil {
		t.Fatalf("engine build: %v", err)
	}
	firstLine, _, _ := strings.Cut(version, "\n")
	t.Logf("engine: %s (image %s)", strings.TrimSpace(firstLine), container.Image)
}

// forVersions runs a structure row on every version.
func forVersions(t *testing.T, run func(t *testing.T, container *testkit.Container)) {
	for _, version := range versions {
		t.Run(version.tag, func(t *testing.T) {
			run(t, sharedServer(t, version.tag))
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
	pool, err := container.Admin(database)
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(4)
	t.Cleanup(func() { pool.Close() })
	return pool
}

func adminExec(t *testing.T, adminDB *sql.DB, stmts ...string) {
	t.Helper()
	for _, statement := range stmts {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		_, err := adminDB.ExecContext(ctx, statement)
		cancel()
		if err != nil {
			t.Fatalf("admin: %v\n%s", err, statement)
		}
	}
}

// newDB creates a database for one test and drops it afterwards.
func newDB(t *testing.T, container *testkit.Container, collate string) string {
	t.Helper()
	name := randomName("tt_")
	master := admin(t, container, "master")
	createStatement := "CREATE DATABASE [" + name + "]"
	if collate != "" {
		createStatement += " COLLATE " + collate
	}
	adminExec(t, master, createStatement)
	// TROTH_COMPAT=100 gives every test database that compatibility level, as
	// a database has that was moved up from an old server. Statements that
	// are fine on the server can be syntax errors in such a database.
	if level := os.Getenv("TROTH_COMPAT"); level != "" {
		if _, err := strconv.Atoi(level); err != nil {
			t.Fatalf("TROTH_COMPAT=%q is not a number", level)
		}
		adminExec(t, master, "ALTER DATABASE ["+name+"] SET COMPATIBILITY_LEVEL = "+level)
	}
	t.Cleanup(func() {
		masterPool, err := container.Admin("master")
		if err != nil {
			return
		}
		defer masterPool.Close()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		masterPool.ExecContext(ctx, "IF DB_ID(N'"+name+"') IS NOT NULL BEGIN ALTER DATABASE ["+name+"] SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE ["+name+"]; END")
	})
	return name
}

func profileFor(addr string, port int, user string) model.Profile {
	return model.Profile{
		ID: "p-test", Label: "test", Colour: "blue", Glyph: "T", Engine: "sqlserver",
		Host: addr, Port: port, TLSPolicy: model.TLSPinFirstUse, User: user,
	}
}

func openAs(t *testing.T, container *testkit.Container, user, password string, opts Options) model.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := New(opts).Open(ctx, profileFor("127.0.0.1", container.Port, user), password)
	if err != nil {
		t.Fatalf("open as %s: %v", user, err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func openSA(t *testing.T, container *testkit.Container) model.Conn {
	return openAs(t, container, "sa", container.Password, Options{})
}

func dbRef(name string) model.DatabaseRef {
	return model.DatabaseRef{Profile: "p-test", ID: model.DatabaseID("id-" + name), Name: name}
}

func withTimeout(t *testing.T, timeout time.Duration) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	t.Cleanup(cancel)
	return ctx
}

// names reads names and fails the test unless the passes matched.
func readNames(t *testing.T, conn model.Conn, dbName string) (model.NamesAndEdges, model.ReadEvidence) {
	t.Helper()
	listing, evidence, err := conn.Names(withTimeout(t, 60*time.Second), dbRef(dbName))
	if err != nil {
		t.Fatalf("names: %v", err)
	}
	if !evidence.PassesMatched {
		t.Fatalf("names: passes differ: %s", evidence.Mismatch)
	}
	if evidence.Stamp.Evidence.Name != dbName {
		t.Fatalf("names: read from %q, asked %q", evidence.Stamp.Evidence.Name, dbName)
	}
	return listing, evidence
}

func readDetail(t *testing.T, conn model.Conn, dbName string, key model.ObjectKey) model.ObjectDetail {
	t.Helper()
	objectDetail, evidence, err := conn.Detail(withTimeout(t, 60*time.Second), dbRef(dbName), key)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if !evidence.PassesMatched {
		t.Fatalf("detail: passes differ: %s", evidence.Mismatch)
	}
	return objectDetail
}

// find returns the listed object with this schema, name and class.
func find(listing model.NamesAndEdges, schema, name string, class model.Class) (model.Object, bool) {
	for _, object := range listing.Objects {
		if object.Schema == schema && object.Name == name && object.Key.Class == class {
			return object, true
		}
	}
	return model.Object{}, false
}

func mustFind(t *testing.T, listing model.NamesAndEdges, schema, name string, class model.Class) model.Object {
	t.Helper()
	object, ok := find(listing, schema, name, class)
	if !ok {
		t.Fatalf("%s.%s (%s) not listed", schema, name, class)
	}
	return object
}

// expected is the model a test keeps of what should exist.
type expected map[string][]string // "schema.table" -> "name type null|notnull"

func (e expected) check(t *testing.T, conn model.Conn, dbName string) {
	t.Helper()
	listing, _ := readNames(t, conn, dbName)
	got := map[string]bool{}
	for _, object := range listing.Objects {
		if object.Key.Class == model.ClassTable {
			objectName := object.Schema + "." + object.Name
			if got[objectName] {
				t.Errorf("table %s listed twice", objectName)
			}
			got[objectName] = true
			want, ok := e[objectName]
			if !ok {
				t.Errorf("unexpected table %s", objectName)
				continue
			}
			objectDetail := readDetail(t, conn, dbName, object.Key)
			if objectDetail.Object.Schema+"."+objectDetail.Object.Name != objectName || objectDetail.Object.Key != object.Key {
				t.Errorf("detail of %s came back as %s.%s %+v", objectName, objectDetail.Object.Schema, objectDetail.Object.Name, objectDetail.Object.Key)
			}
			var cols []string
			for _, column := range objectDetail.Columns {
				nullability := "notnull"
				if column.Nullable {
					nullability = "null"
				}
				cols = append(cols, column.Name+" "+column.Type+" "+nullability)
			}
			if strings.Join(cols, ", ") != strings.Join(want, ", ") {
				t.Errorf("%s columns\n got  %v\n want %v", objectName, cols, want)
			}
		}
	}
	for objectName := range e {
		if !got[objectName] {
			t.Errorf("table %s missing from names", objectName)
		}
	}
}

func asModelError(err error, target **model.Error) bool { return errors.As(err, target) }
