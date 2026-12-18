package endtoend

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

// The servers of the other engines, one container of each for the whole run,
// and a SQLite file per test. Each gives the tests a profile, a way to set up
// a database, and a way to ask the server for one value as its administrator.

// engineServer is one database of another engine, ready to be connected to.
type engineServer struct {
	profile  model.Profile
	password string
	database string // as Troth lists it
	schema   string // the schema of the tables, "" where the engine has none
	// exec runs statements as the administrator, one by one, in the database.
	exec func(t *testing.T, statements ...string)
	// scalar asks for one value as the administrator, in the database.
	scalar func(t *testing.T, query string) string
}

var engineContainers struct {
	sync.Mutex
	postgres, mysql *testkit.Container
	errs            map[string]error
}

// engineContainer starts one container per engine for the run.
func engineContainer(t *testing.T, engine string) *testkit.Container {
	t.Helper()
	needLive(t)
	engineContainers.Lock()
	defer engineContainers.Unlock()
	if err := engineContainers.errs[engine]; err != nil {
		t.Fatal(err)
	}
	slot := &engineContainers.postgres
	if engine == model.EngineMySQL {
		slot = &engineContainers.mysql
	}
	if *slot != nil {
		return *slot
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	var container *testkit.Container
	var err error
	if engine == model.EnginePostgres {
		container, err = startPostgresServer(ctx)
	} else {
		container, err = testkit.StartMySQL(ctx, testkit.MySQLOptions{Image: testkit.ImageMySQL84, Tag: "e2e-mysql"})
		if err == nil {
			err = container.WaitMySQLReady(ctx, 6*time.Minute)
		}
	}
	if err != nil {
		if engineContainers.errs == nil {
			engineContainers.errs = map[string]error{}
		}
		engineContainers.errs[engine] = err
		t.Fatal(err)
	}
	*slot = container
	return container
}

// startPostgresServer starts PostgreSQL 17 with a certificate of its own, so
// that the default "remember on first use" applies as it would to any server.
func startPostgresServer(ctx context.Context) (*testkit.Container, error) {
	ca, err := testkit.NewCA()
	if err != nil {
		return nil, err
	}
	leaf, err := ca.Issue("db.test", []string{"db.test"}, []net.IP{net.ParseIP("127.0.0.1")})
	if err != nil {
		return nil, err
	}
	container, err := testkit.StartPostgres(ctx, testkit.PostgresOptions{Image: testkit.ImagePostgres17, Tag: "e2e-postgres", TLS: leaf})
	if err != nil {
		return nil, err
	}
	return container, container.WaitPostgresReady(ctx, 4*time.Minute)
}

// postgresDatabase makes a database of its own on the shared PostgreSQL server.
func postgresDatabase(t *testing.T, name string) engineServer {
	t.Helper()
	server := engineContainer(t, model.EnginePostgres)
	ctx := testContext(t)
	admin, err := server.PostgresAdmin(ctx, "postgres")
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	return engineServer{
		profile: model.Profile{Label: "PG", Colour: "teal", Glyph: "PG", Engine: model.EnginePostgres,
			Host: "127.0.0.1", Port: server.Port, TLSPolicy: model.TLSPinFirstUse, User: "postgres", AllowChanges: true},
		password: server.Password, database: name, schema: "public",
		exec: func(t *testing.T, statements ...string) {
			t.Helper()
			ctx := testContext(t)
			conn, err := server.PostgresAdmin(ctx, name)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close(ctx)
			for _, statement := range statements {
				if _, err := conn.Exec(ctx, statement); err != nil {
					t.Fatalf("%s: %v", statement, err)
				}
			}
		},
		scalar: func(t *testing.T, query string) string {
			t.Helper()
			ctx := testContext(t)
			conn, err := server.PostgresAdmin(ctx, name)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close(ctx)
			var value *string
			if err := conn.QueryRow(ctx, query).Scan(&value); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
			if value == nil {
				return "NULL"
			}
			return *value
		},
	}
}

// mysqlDatabase makes a database of its own on the shared MySQL server.
func mysqlDatabase(t *testing.T, name string) engineServer {
	t.Helper()
	server := engineContainer(t, model.EngineMySQL)
	admin, err := server.MySQLAdmin("")
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	for _, statement := range []string{"DROP DATABASE IF EXISTS " + name, "CREATE DATABASE " + name} {
		if _, err := admin.ExecContext(testContext(t), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	open := func(t *testing.T) *sql.DB {
		t.Helper()
		pool, err := server.MySQLAdmin(name)
		if err != nil {
			t.Fatal(err)
		}
		return pool
	}
	return engineServer{
		profile: model.Profile{Label: "My", Colour: "blue", Glyph: "My", Engine: model.EngineMySQL,
			Host: "127.0.0.1", Port: server.Port, TLSPolicy: model.TLSPinFirstUse, User: "root", AllowChanges: true},
		password: server.Password, database: name,
		exec: func(t *testing.T, statements ...string) {
			t.Helper()
			pool := open(t)
			defer pool.Close()
			execAll(t, pool, statements)
		},
		scalar: func(t *testing.T, query string) string {
			t.Helper()
			pool := open(t)
			defer pool.Close()
			return scalarOf(t, pool, query)
		},
	}
}

// sqliteDatabase makes a database file in a test folder. Troth names its one
// database after the file's name.
func sqliteDatabase(t *testing.T, file string) engineServer {
	t.Helper()
	needLive(t)
	path := filepath.Join(t.TempDir(), file)
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	open := func(t *testing.T) *sql.DB {
		t.Helper()
		pool, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		pool.SetMaxOpenConns(1)
		return pool
	}
	return engineServer{
		profile:  model.Profile{Label: "Lite", Colour: "green", Glyph: "SL", Engine: model.EngineSQLite, File: path, AllowChanges: true},
		database: file,
		exec: func(t *testing.T, statements ...string) {
			t.Helper()
			pool := open(t)
			defer pool.Close() // so that the file is free
			execAll(t, pool, statements)
		},
		scalar: func(t *testing.T, query string) string {
			t.Helper()
			pool := open(t)
			defer pool.Close()
			return scalarOf(t, pool, query)
		},
	}
}

func execAll(t *testing.T, pool *sql.DB, statements []string) {
	t.Helper()
	for _, statement := range statements {
		if _, err := pool.ExecContext(testContext(t), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

func scalarOf(t *testing.T, pool *sql.DB, query string) string {
	t.Helper()
	var value sql.NullString
	if err := pool.QueryRowContext(testContext(t), query).Scan(&value); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	if !value.Valid {
		return "NULL"
	}
	return value.String
}

// addProfile saves a connection of any engine, with its password.
func (troth *tool) addProfile(server engineServer) model.ProfileID {
	troth.t.Helper()
	view, err := troth.core.SaveConnection(testContext(troth.t), apiInput(server))
	if err != nil {
		troth.t.Fatalf("save %s: %v", server.profile.Label, err)
	}
	return view.Profile.ID
}

func (s engineServer) String() string { return fmt.Sprintf("%s %s", s.profile.Engine, s.database) }
