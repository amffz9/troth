package postgres

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"troth/internal/model"
	"troth/internal/testkit"
)

// Helpers of the live tests. They run only with TROTH_LIVE=1, against
// containers this run starts (testkit.StartPostgres), and remove them at the
// end of the run.

func TestMain(m *testing.M) {
	if testkit.LiveEnabled() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		testkit.RemoveStale(ctx, testkit.StaleAfter)
		cancel()
	}
	code := m.Run()
	if testkit.LiveEnabled() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		if _, err := testkit.RemoveRun(ctx); err != nil {
			fmt.Fprintln(os.Stderr, "removing this run's containers:", err)
		}
		cancel()
	}
	os.Exit(code)
}

func needLive(t *testing.T) {
	t.Helper()
	if !testkit.LiveEnabled() {
		t.Skip("live test: set TROTH_LIVE=1 to run it against throwaway PostgreSQL containers")
	}
}

// liveServer is one container with the certificate it presents.
type liveServer struct {
	container *testkit.Container
	leaf      *testkit.Leaf
	ca        *testkit.CA
	image     string
}

var shared = struct {
	sync.Mutex
	servers map[string]*liveServer
	errs    map[string]error
}{servers: map[string]*liveServer{}, errs: map[string]error{}}

// sharedServer starts one TLS container per image for the whole run.
func sharedServer(t *testing.T, image string) *liveServer {
	t.Helper()
	shared.Lock()
	defer shared.Unlock()
	if server, ok := shared.servers[image]; ok {
		return server
	}
	if err, failed := shared.errs[image]; failed {
		t.Fatal(err)
	}
	server, err := startServer(image, true, "shared")
	if err != nil {
		shared.errs[image] = err
		t.Fatal(err)
	}
	shared.servers[image] = server
	return server
}

func startServer(image string, withTLS bool, tag string) (*liveServer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	server := &liveServer{image: image}
	options := testkit.PostgresOptions{Image: image, Tag: tag + "-" + strings.ReplaceAll(image, ":", ""), ServerArgs: []string{"-c", "max_connections=300"}}
	if withTLS {
		ca, err := testkit.NewCA()
		if err != nil {
			return nil, err
		}
		leaf, err := ca.Issue("db.test", []string{"db.test"}, []net.IP{net.ParseIP("127.0.0.1")})
		if err != nil {
			return nil, err
		}
		server.ca, server.leaf, options.TLS = ca, leaf, leaf
	}
	container, err := testkit.StartPostgres(ctx, options)
	if err != nil {
		return nil, err
	}
	server.container = container
	if err := container.WaitPostgresReady(ctx, 4*time.Minute); err != nil {
		return nil, err
	}
	return server, nil
}

var images = []string{testkit.ImagePostgres17, testkit.ImagePostgres13}

// forVersions runs test against every image.
func forVersions(t *testing.T, test func(t *testing.T, server *liveServer)) {
	needLive(t)
	for _, image := range images {
		t.Run(strings.ReplaceAll(image, ":", ""), func(t *testing.T) {
			test(t, sharedServer(t, image))
		})
	}
}

func withTimeout(t *testing.T, limit time.Duration) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	t.Cleanup(cancel)
	return ctx
}

// admin is the superuser oracle in one database.
func admin(t *testing.T, server *liveServer, database string) *pgx.Conn {
	t.Helper()
	conn, err := server.container.PostgresAdmin(withTimeout(t, 30*time.Second), database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(context.Background()) })
	return conn
}

// execAll runs statements on an oracle connection, one by one.
func execAll(t *testing.T, conn *pgx.Conn, statements ...string) {
	t.Helper()
	for _, statement := range statements {
		if _, err := conn.Exec(withTimeout(t, time.Minute), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

var nameCounter struct {
	sync.Mutex
	n int
}

func randomName(prefix string) string {
	nameCounter.Lock()
	defer nameCounter.Unlock()
	nameCounter.n++
	return fmt.Sprintf("%s%d_%d", prefix, time.Now().UnixNano()%1000000, nameCounter.n)
}

// newDB makes a database that is dropped when the test ends.
func newDB(t *testing.T, server *liveServer) string {
	t.Helper()
	name := randomName("troth_db_")
	execAll(t, admin(t, server, ""), "CREATE DATABASE "+name)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		conn, err := server.container.PostgresAdmin(ctx, "")
		if err != nil {
			return
		}
		defer conn.Close(ctx)
		conn.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})
	return name
}

// newRole makes a login role that is dropped when the test ends.
func newRole(t *testing.T, server *liveServer, attributes string) (name, password string) {
	t.Helper()
	name, password = randomName("troth_role_"), testkit.Password()
	conn := admin(t, server, "")
	if _, err := conn.Exec(withTimeout(t, time.Minute), "CREATE ROLE "+name+" LOGIN "+attributes+" PASSWORD '"+strings.ReplaceAll(password, "'", "''")+"'"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if conn, err := server.container.PostgresAdmin(ctx, ""); err == nil {
			defer conn.Close(ctx)
			conn.Exec(ctx, "DROP ROLE IF EXISTS "+name)
		}
	})
	return name, password
}

func profileFor(server *liveServer, user string) model.Profile {
	return model.Profile{ID: "p", Engine: model.EnginePostgres, Host: "127.0.0.1", Port: server.container.Port, TLSPolicy: model.TLSPinFirstUse, User: user}
}

// openAs opens a Conn as user; the superuser when user is "".
func openAs(t *testing.T, server *liveServer, user, password string, options Options) model.Conn {
	t.Helper()
	if user == "" {
		user, password = "postgres", server.container.Password
	}
	conn, err := New(options).Open(withTimeout(t, time.Minute), profileFor(server, user), password)
	if err != nil {
		t.Fatalf("open as %s: %v", user, err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func dbRef(name string) model.DatabaseRef {
	return model.DatabaseRef{Profile: "p", ID: model.DatabaseID("id-" + name), Name: name}
}

func readNames(t *testing.T, conn model.Conn, database string) model.NamesAndEdges {
	t.Helper()
	names, evidence, err := conn.Names(withTimeout(t, time.Minute), dbRef(database))
	if err != nil {
		t.Fatalf("names: %v", err)
	}
	if !evidence.PassesMatched {
		t.Fatalf("names did not match: %s", evidence.Mismatch)
	}
	return names
}

func readDetail(t *testing.T, conn model.Conn, database string, key model.ObjectKey) model.ObjectDetail {
	t.Helper()
	detail, evidence, err := conn.Detail(withTimeout(t, time.Minute), dbRef(database), key)
	if err != nil {
		t.Fatalf("detail of %+v: %v", key, err)
	}
	if !evidence.PassesMatched {
		t.Fatalf("detail did not match: %s", evidence.Mismatch)
	}
	return detail
}

func readSource(t *testing.T, conn model.Conn, database string, key model.ObjectKey) model.SourceText {
	t.Helper()
	source, evidence, err := conn.Source(withTimeout(t, time.Minute), dbRef(database), key)
	if err != nil {
		t.Fatalf("source of %+v: %v", key, err)
	}
	if !evidence.PassesMatched {
		t.Fatalf("source did not match: %s", evidence.Mismatch)
	}
	return source
}

func find(names model.NamesAndEdges, class model.Class, schema, name string) (model.Object, bool) {
	for _, object := range names.Objects {
		if object.Key.Class == class && object.Schema == schema && object.Name == name {
			return object, true
		}
	}
	return model.Object{}, false
}

// mustFindRoutine finds one overload: the name is bare, the identity
// arguments are in the key's Signature.
func mustFindRoutine(t *testing.T, names model.NamesAndEdges, schema, name, signature string) model.Object {
	t.Helper()
	for _, object := range names.Objects {
		if (object.Key.Class == model.ClassFunction || object.Key.Class == model.ClassProcedure) &&
			object.Schema == schema && object.Name == name && object.Key.Signature == signature {
			return object
		}
	}
	t.Fatalf("routine %s.%s(%s) is not listed", schema, name, signature)
	return model.Object{}
}

func mustFind(t *testing.T, names model.NamesAndEdges, class model.Class, schema, name string) model.Object {
	t.Helper()
	object, ok := find(names, class, schema, name)
	if !ok {
		var listed []string
		for _, o := range names.Objects {
			listed = append(listed, string(o.Key.Class)+" "+o.Schema+"."+o.Name)
		}
		t.Fatalf("%s %s.%s is not listed; listed: %s", class, schema, name, strings.Join(listed, "; "))
	}
	return object
}

func errorKind(err error) model.ErrorKind {
	if own, ok := err.(*model.Error); ok {
		return own.Kind
	}
	return ""
}

// adapterConn is the adapter's own type behind a model.Conn, for tests that
// set its hook or look at its pools.
func adapterConn(c model.Conn) *conn { return c.(*conn) }
