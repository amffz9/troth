package mssql

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

// What belongs to one session stays with it, also when the profile's address
// starts leading to another server (the adapter's half of F4, F5 and M3;
// what the user sees then is the core's half).

// twoServers is one profile address, a proxy, that can lead to either of two
// servers. Both have a database of the same name with one different table.
type twoServers struct {
	proxy         *testkit.Proxy
	first, second *testkit.Container // 2022 and 2019; the proxy starts at first
	dbName        string
	profile       model.Profile
}

func newTwoServers(t *testing.T) twoServers {
	t.Helper()
	first, second := sharedServer(t, "2022"), sharedServer(t, "2019")
	dbName := newDB(t, first, "")
	adminExec(t, admin(t, first, dbName), "CREATE TABLE dbo.OnFirst (Id int NOT NULL PRIMARY KEY)")
	master := admin(t, second, "master")
	adminExec(t, master, "CREATE DATABASE ["+dbName+"]")
	t.Cleanup(func() {
		adminExec(t, master, "ALTER DATABASE ["+dbName+"] SET SINGLE_USER WITH ROLLBACK IMMEDIATE", "DROP DATABASE ["+dbName+"]")
	})
	adminExec(t, admin(t, second, dbName), "CREATE TABLE dbo.OnSecond (Id int NOT NULL PRIMARY KEY)")
	// One login that works on both servers.
	for _, server := range []*testkit.Container{first, second} {
		pool := admin(t, server, "master")
		adminExec(t, pool, "CREATE LOGIN [swap_"+dbName+"] WITH PASSWORD = N'"+first.Password+"', CHECK_POLICY = OFF",
			"ALTER SERVER ROLE sysadmin ADD MEMBER [swap_"+dbName+"]")
	}
	proxy, err := testkit.NewProxy(first.Addr())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(proxy.Close)
	profile := profileFor("127.0.0.1", proxy.Port(), "swap_"+dbName)
	profile.TLSPolicy = model.TLSTrustAnyway // both certificates are accepted, so only the adapter keeps them apart
	return twoServers{proxy: proxy, first: first, second: second, dbName: dbName, profile: profile}
}

func (s twoServers) open(t *testing.T, opts Options) model.Conn {
	t.Helper()
	conn, err := openProfile(withTimeout(t, 30*time.Second), s.profile, s.first.Password, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func tableNames(listing model.NamesAndEdges) string {
	var names []string
	for _, object := range listing.Objects {
		if object.Key.Class == model.ClassTable {
			names = append(names, object.Name)
		}
	}
	return strings.Join(names, ",")
}

// Finding 12: Server reports the certificate of the session that answered,
// not that of the newest login.
func TestServerDescribesItsOwnSession(t *testing.T) {
	servers := newTwoServers(t)
	conn := servers.open(t, Options{})
	before, _, err := conn.Server(withTimeout(t, 30*time.Second))
	if err != nil {
		t.Fatal(err)
	}

	servers.proxy.Redirect(servers.second.Addr())
	stamp, err := conn.Probe(withTimeout(t, 30*time.Second), dbRef(servers.dbName)) // a new login, to the second server
	if err != nil {
		t.Fatal(err)
	}
	if stamp.Evidence.ServerName == before.ServerName {
		t.Fatal("the second login did not reach the second server, so nothing is proven")
	}
	after, _, err := conn.Server(withTimeout(t, 30*time.Second)) // the pooled session, to the first
	if err != nil {
		t.Fatal(err)
	}

	if after.ServerName != before.ServerName {
		t.Fatalf("the pooled session was not used: %s, then %s", before.ServerName, after.ServerName)
	}
	if after.CertSHA256 != before.CertSHA256 || after.CertSHA256 == "" {
		t.Errorf("server %s reported with certificate %s; its certificate is %s", after.ServerName, after.CertSHA256, before.CertSHA256)
	}
	other, _, err := servers.open(t, Options{}).Server(withTimeout(t, 30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if other.CertSHA256 == before.CertSHA256 {
		t.Error("both servers have the same certificate, so nothing is proven")
	}
}

// Finding 13: each public call takes one session, so it has one deadline
// also when the caller set none and nothing is cached.
func TestOneCheckoutPerCall(t *testing.T) {
	container := sharedServer(t, "2022")
	dbName := newDB(t, container, "")
	adminExec(t, admin(t, container, dbName), "CREATE TABLE dbo.T (Id int NOT NULL PRIMARY KEY)")
	setup := openSA(t, container)
	listing, _ := readNames(t, setup, dbName)
	key := mustFind(t, listing, "dbo", "T", model.ClassTable).Key
	db, noDeadline := dbRef(dbName), context.Background()

	calls := map[string]func(model.Conn) error{
		"Server":       func(c model.Conn) error { _, _, err := c.Server(noDeadline); return err },
		"Probe":        func(c model.Conn) error { _, err := c.Probe(noDeadline, db); return err },
		"Names":        func(c model.Conn) error { _, _, err := c.Names(noDeadline, db); return err },
		"Detail":       func(c model.Conn) error { _, _, err := c.Detail(noDeadline, db, key); return err },
		"Source":       func(c model.Conn) error { _, _, err := c.Source(noDeadline, db, key); return err },
		"SecondSource": func(c model.Conn) error { _, _, err := c.SecondSource(noDeadline, db); return err },
		"Resolve": func(c model.Conn) error {
			_, _, err := c.Resolve(noDeadline, db, model.QualifiedName{Schema: "dbo", Name: "T"})
			return err
		},
	}
	for name, call := range calls {
		fresh := openSA(t, container)
		var deadlines []time.Time
		fresh.(*conn).transport.hooks.checkout = func(_ string, deadline time.Time) { deadlines = append(deadlines, deadline) }
		start := time.Now()
		if err := call(fresh); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if len(deadlines) != 1 {
			t.Errorf("%s took %d sessions, each with its own deadline: %v", name, len(deadlines), deadlines)
			continue
		}
		if limit := deadlines[0].Sub(start); limit <= 0 || limit > 31*time.Second {
			t.Errorf("%s: deadline after %v, want the default 30s", name, limit)
		}
	}
}

// Finding 17: while a read waits on the first server, the address starts
// leading to the second and another call logs in there through the same pool.
// The waiting read finishes wholly on the first server.
func TestReadStaysOnItsServer(t *testing.T) {
	servers := newTwoServers(t)
	conn := servers.open(t, Options{PoolSize: 2}) // two calls at once
	pause := newPauser(t, admin(t, servers.first, servers.dbName), admin(t, servers.first, "master"))
	pause.install(conn, "pass2:objects")
	var meanwhile model.Stamp

	listing, evidence, err := during(pause, func() (model.NamesAndEdges, model.ReadEvidence, error) {
		return conn.Names(withTimeout(t, 60*time.Second), dbRef(servers.dbName))
	}, func() {
		servers.proxy.Redirect(servers.second.Addr())
		var err error
		if meanwhile, err = conn.Probe(withTimeout(t, 30*time.Second), dbRef(servers.dbName)); err != nil {
			t.Errorf("probe of the second server: %v", err)
		}
	})

	if err != nil || !evidence.PassesMatched {
		t.Fatalf("the waiting read: %v, mismatch %q", err, evidence.Mismatch)
	}
	header, trailer := evidence.Header, evidence.Trailer
	if meanwhile.Evidence.ServerName == header.Evidence.ServerName {
		t.Fatal("the other call did not reach the second server, so nothing is proven")
	}
	if header.Evidence.ServerName != trailer.Evidence.ServerName || header.SessionID != trailer.SessionID || tableNames(listing) != "OnFirst" {
		t.Errorf("header %+v, trailer %+v, tables %s", header, trailer, tableNames(listing))
	}

	// Whatever session the pool gives out next, a read is all one server's.
	pause.remove(conn)
	for i := 0; i < 6; i++ {
		listing, evidence := readNames(t, conn, servers.dbName)
		want := "OnFirst"
		if evidence.Header.Evidence.ServerName == meanwhile.Evidence.ServerName {
			want = "OnSecond"
		}
		if evidence.Header.Evidence.ServerName != evidence.Trailer.Evidence.ServerName || tableNames(listing) != want {
			t.Errorf("server %s returned tables %s", evidence.Header.Evidence.ServerName, tableNames(listing))
		}
	}
}

// After the sessions to a 2022 server are gone and the address leads to a
// 2019 server, the same Conn asks that server what it has. Statements built
// for 2022 name catalog columns 2019 does not have.
func TestReplacementServerIsAskedForItsFeatures(t *testing.T) {
	servers := newTwoServers(t)
	conn := servers.open(t, Options{})
	listing, _ := readNames(t, conn, servers.dbName)
	readDetail(t, conn, servers.dbName, mustFind(t, listing, "dbo", "OnFirst", model.ClassTable).Key)

	servers.proxy.Redirect(servers.second.Addr())
	servers.proxy.ResetAll()
	var err error
	for attempt := 0; attempt < 5; attempt++ { // the dropped pooled sessions fail first
		if listing, _, err = conn.Names(withTimeout(t, 30*time.Second), dbRef(servers.dbName)); err == nil {
			break
		}
		t.Logf("after the reset: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}

	detail := readDetail(t, conn, servers.dbName, mustFind(t, listing, "dbo", "OnSecond", model.ClassTable).Key)
	if len(detail.Columns) != 1 {
		t.Errorf("detail from the replacement server: %+v", detail)
	}
}

// Findings 3 and 5 with a real server: the batch raises an ordinary error,
// then one that ends the session while rows are being read. Both texts are
// kept, the kind is "interrupted", and the password in the text is gone.
func TestFatalErrorAfterOrdinaryError(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		modelConn := openSA(t, container)
		adapterConn := modelConn.(*conn)
		batch := "RAISERROR(N'first problem', 16, 1); SELECT name FROM sys.all_objects; RAISERROR(N'second problem %s', 20, 1, N'" +
			container.Password + "') WITH LOG;" // as an argument: the password may contain %

		err := adapterConn.withSession(withTimeout(t, 30*time.Second), "master", func(ctx context.Context, session *sql.Conn) error {
			_, err := readAll(ctx, session, batch)
			return err
		})

		expectKind(t, err, model.ErrInterrupted)
		requireNoPassword(t, err, container.Password)
		firstAt, secondAt := strings.Index(err.Error(), "first problem"), strings.Index(err.Error(), "second problem [password removed]")
		if firstAt < 0 || secondAt < firstAt {
			t.Errorf("not every message is kept in order: %v", err)
		}
		t.Logf("reported as: %v", err)
		if _, err := modelConn.Probe(withTimeout(t, 30*time.Second), dbRef("master")); err != nil {
			t.Errorf("the ended session was given out again: %v", err)
		}
	})
}

// Finding 17, the adapter's half of F4. After a replacement the same address
// and login lead to another server: a profile that remembers the first
// certificate is refused, and the Conn opened before it never returns the
// new server's data.
func TestReplacedServerOnOnePort(t *testing.T) {
	needLive(t)
	ctx := withTimeout(t, 8*time.Minute)
	original, err := testkit.Start(ctx, testkit.StartOptions{Image: testkit.Image2022, Tag: "f4-old"})
	if err != nil {
		t.Fatal(err)
	}
	ready := func(container *testkit.Container) {
		t.Helper()
		if err := container.WaitReady(ctx, 3*time.Minute); err != nil {
			t.Fatal(err)
		}
		logEngineBuild(t, container)
	}
	// describe asks whichever server answers, accepting any certificate.
	describe := func() model.ServerInfo {
		t.Helper()
		profile := profileFor("127.0.0.1", original.Port, "sa")
		profile.TLSPolicy = model.TLSTrustAnyway
		conn, err := openProfile(ctx, profile, original.Password, Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		info, _, err := conn.Server(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	ready(original)
	before := describe()

	old, err := openProfile(ctx, profileFor("127.0.0.1", original.Port, "sa"), original.Password, Options{}) // remembers the certificate
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	replacement, err := testkit.Replace(ctx, original, testkit.StartOptions{Image: testkit.Image2019, Tag: "f4-new", Password: original.Password})
	if err != nil {
		t.Fatal(err)
	}
	ready(replacement)
	replaced := describe()
	if replacement.Port != original.Port || replaced.ServerName == before.ServerName {
		t.Fatalf("not another server on the same port: port %d then %d, server %s then %s", original.Port, replacement.Port, before.ServerName, replaced.ServerName)
	}

	remembering := profileFor("127.0.0.1", original.Port, "sa")
	remembering.PinnedCert = before.CertSHA256
	if conn, err := openProfile(ctx, remembering, original.Password, Options{}); err == nil {
		conn.Close()
		t.Error("the replacement was accepted against the remembered certificate")
	} else {
		requirePresented(t, err, replaced.CertSHA256)
	}
	for attempt := 0; attempt < 3; attempt++ {
		if stamp, err := old.Probe(ctx, dbRef("master")); err == nil {
			t.Errorf("the old connection returned data from %s", stamp.Evidence.ServerName)
		} else {
			t.Logf("the old connection: %v", err)
		}
	}
}

// requirePresented requires a TLS refusal that names this certificate as the
// one the server presented.
func requirePresented(t *testing.T, err error, certSHA256 string) {
	t.Helper()
	expectKind(t, err, model.ErrTLS)
	var refusal *model.Error
	asModelError(err, &refusal)
	if refusal.PresentedCert != certSHA256 || certSHA256 == "" {
		t.Errorf("the refusal names certificate %q, the server's is %q", refusal.PresentedCert, certSHA256)
	}
}

// The adapter's half of F5. SQL Server without a configured certificate makes
// a new self-signed one at every start, so a restarted server is refused
// under the remembered certificate. The refusal carries the new certificate,
// for Open and for a Conn that was open before, and a profile that then
// remembers that one reaches the same server again.
func TestRestartPresentsNewCertificate(t *testing.T) {
	needLive(t)
	for _, version := range versions {
		t.Run(version.tag, func(t *testing.T) {
			ctx := withTimeout(t, 8*time.Minute)
			container, err := testkit.Start(ctx, testkit.StartOptions{Image: version.image, Tag: "f5-" + version.tag})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { container.Remove(context.Background()) })
			if err := container.WaitReady(ctx, 3*time.Minute); err != nil {
				t.Fatal(err)
			}
			logEngineBuild(t, container)
			profile := profileFor("127.0.0.1", container.Port, "sa")
			open, err := openProfile(ctx, profile, container.Password, Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer open.Close()
			before, _, err := open.Server(ctx)
			if err != nil {
				t.Fatal(err)
			}
			profile.PinnedCert = before.CertSHA256

			if err := container.Restart(ctx); err != nil {
				t.Fatal(err)
			}
			if err := container.WaitReady(ctx, 3*time.Minute); err != nil {
				t.Fatal(err)
			}

			refused, err := openProfile(ctx, profile, container.Password, Options{})
			if err == nil {
				refused.Close()
				t.Fatal("the remembered certificate still matched after the restart")
			}
			var refusal *model.Error
			asModelError(err, &refusal)
			profile.PinnedCert = refusal.PresentedCert
			accepted, err := openProfile(ctx, profile, container.Password, Options{})
			if err != nil {
				t.Fatalf("a profile that remembers the presented certificate %q: %v", refusal.PresentedCert, err)
			}
			defer accepted.Close()
			after, _, err := accepted.Server(ctx)
			if err != nil {
				t.Fatal(err)
			}
			requirePresented(t, refusal, after.CertSHA256)
			if after.ServerName != before.ServerName {
				t.Errorf("server %s before, %s after", before.ServerName, after.ServerName)
			}
			t.Logf("certificate before the restart %s, after it %s", before.CertSHA256, after.CertSHA256)

			// Its kept session died with the restart, so the call logs in again.
			_, err = open.Probe(ctx, dbRef("master"))
			requirePresented(t, err, after.CertSHA256)
		})
	}
}
