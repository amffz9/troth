package mssql

import (
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

func kindOf(err error) model.ErrorKind {
	var modelErr *model.Error
	if asModelError(err, &modelErr) {
		return modelErr.Kind
	}
	return "(not a model.Error)"
}

func openProfile(ctx context.Context, profile model.Profile, password string, opts Options) (model.Conn, error) {
	return New(opts).Open(ctx, profile, password)
}

type attemptLog struct {
	mu      sync.Mutex
	entries []string
	kinds   map[string]int
}

func (l *attemptLog) add(elapsed time.Duration, outcome string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.kinds == nil {
		l.kinds = map[string]int{}
	}
	l.kinds[outcome]++
	if len(l.entries) == 0 || !strings.HasSuffix(l.entries[len(l.entries)-1], outcome) {
		l.entries = append(l.entries, fmt.Sprintf("%6.1fs %s", elapsed.Seconds(), outcome))
	}
}

// requireEngineAnswers asks the engine itself, over a new admin connection
// that shares nothing with the adapter. F1 calls it right after the adapter's
// first success: if the engine does not answer a question asked later, that
// success was not real.
func requireEngineAnswers(t *testing.T, container *testkit.Container, query string) {
	t.Helper()
	pool, err := container.Admin("master")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var answer string
	if err := pool.QueryRowContext(ctx, query).Scan(&answer); err != nil || answer != "ONLINE" {
		t.Errorf("the adapter succeeded, but the engine asked directly afterwards answered %q (%v)", answer, err)
	}
}

// F1: refresh repeatedly while the container starts, and while a user
// database recovers after a restart. No call succeeds before the engine truly
// answers: right after the first success an independent admin connection must
// get the same answer. Every failure has a kind.
func TestF1RefreshWhileStarting(t *testing.T) {
	needLive(t)
	ctx := withTimeout(t, 8*time.Minute)
	container, err := testkit.Start(ctx, testkit.StartOptions{Image: testkit.Image2022, Tag: "f1"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { container.Remove(context.Background()) })
	begin := time.Now()
	log := &attemptLog{}
	prof := profileFor("127.0.0.1", container.Port, "sa")
	var firstOKDone time.Time
	for time.Since(begin) < 4*time.Minute {
		start := time.Now()
		actx, cancel := context.WithTimeout(ctx, 3*time.Second)
		conn, err := openProfile(actx, prof, container.Password, Options{Grace: 500 * time.Millisecond})
		var stamp model.Stamp
		if err == nil {
			stamp, err = conn.Probe(actx, dbRef("master"))
			conn.Close()
		}
		cancel()
		took := time.Since(start)
		if took > 3*time.Second+time.Second {
			t.Errorf("an attempt took %v with a 3s deadline", took)
		}
		if err != nil {
			var modelErr *model.Error
			if !asModelError(err, &modelErr) || modelErr.Kind == "" || modelErr.Message == "" {
				t.Errorf("failure without kind or message: %v", err)
			}
			log.add(time.Since(begin), string(kindOf(err))+": "+modelErr.Message)
			time.Sleep(200 * time.Millisecond)
			continue
		}
		if stamp.Evidence.State != "ONLINE" || stamp.Evidence.Name != "master" {
			t.Errorf("success with evidence %+v", stamp.Evidence)
		}
		log.add(time.Since(begin), "ok "+stamp.Evidence.State)
		requireEngineAnswers(t, container, "SELECT state_desc FROM sys.databases WHERE name = N'master'")
		firstOKDone = time.Now()
		break
	}
	t.Logf("start-up sequence seen by the adapter:\n%s", strings.Join(log.entries, "\n"))
	if firstOKDone.IsZero() {
		t.Fatal("the adapter never succeeded")
	}
	if len(log.kinds) < 2 {
		t.Error("the adapter never failed, so nothing was proven about a server that is still starting")
	}

	// Phase two: a user database recovering after a restart.
	if err := container.WaitReady(ctx, 2*time.Minute); err != nil {
		t.Fatal(err)
	}
	logEngineBuild(t, container)
	dbname := randomName("f1_")
	master := admin(t, container, "master")
	adminExec(t, master, "CREATE DATABASE ["+dbname+"]")
	adminExec(t, admin(t, container, dbname), "CREATE TABLE dbo.T (Id int NOT NULL)")
	if err := container.Restart(ctx); err != nil {
		t.Fatal(err)
	}
	begin = time.Now()
	log2 := &attemptLog{}
	ok := false
	for time.Since(begin) < 4*time.Minute && !ok {
		actx, cancel := context.WithTimeout(ctx, 3*time.Second)
		conn, err := openProfile(actx, prof, container.Password, Options{Grace: 500 * time.Millisecond})
		var listing model.NamesAndEdges
		var evidence model.ReadEvidence
		if err == nil {
			listing, evidence, err = conn.Names(actx, dbRef(dbname))
			conn.Close()
		}
		cancel()
		switch {
		case err != nil:
			var modelErr *model.Error
			asModelError(err, &modelErr)
			log2.add(time.Since(begin), string(kindOf(err))+": "+modelErr.Message)
			time.Sleep(200 * time.Millisecond)
		case !evidence.PassesMatched:
			log2.add(time.Since(begin), "passes differ: "+evidence.Mismatch)
		default:
			if evidence.Header.Evidence.State != "ONLINE" || len(listing.Objects) != 1 {
				t.Errorf("names published with state %s and %d objects", evidence.Header.Evidence.State, len(listing.Objects))
			}
			requireEngineAnswers(t, container, "SELECT d.state_desc FROM sys.databases AS d CROSS JOIN ["+dbname+"].sys.tables AS t WHERE d.name = N'"+dbname+"' AND t.name = N'T'")
			log2.add(time.Since(begin), "ok names, state "+evidence.Header.Evidence.State)
			ok = true
		}
	}
	t.Logf("user database after restart, seen by the adapter:\n%s", strings.Join(log2.entries, "\n"))
	if !ok {
		t.Fatal("names never succeeded after the restart")
	}
}

// F2: accept then close, reset, stall or send garbage; and a paused
// container. Each is "the port answers but no database engine does", within
// the deadline. Also cuts reads at many byte counts: never a published unit.
func TestF2PortAnswersNoEngine(t *testing.T) {
	container := sharedServer(t, "2022")
	proxy, err := testkit.NewProxy(container.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	prof := profileFor("127.0.0.1", proxy.Port(), "sa")
	try := func(what string, want model.ErrorKind, port int) {
		profile := prof
		profile.Port = port
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		conn, err := openProfile(ctx, profile, container.Password, Options{Grace: 500 * time.Millisecond})
		cancel()
		took := time.Since(start)
		if err == nil {
			conn.Close()
			if want != "" {
				t.Errorf("%s: opened", what)
			}
			return
		}
		var modelErr *model.Error
		asModelError(err, &modelErr)
		t.Logf("%s: %s after %v: %s", what, kindOf(err), took.Round(time.Millisecond), modelErr.Message)
		if kindOf(err) != want {
			t.Errorf("%s: kind %s, want %s", what, kindOf(err), want)
		}
		if took > 3*time.Second+time.Second {
			t.Errorf("%s: took %v", what, took)
		}
	}
	for _, mode := range []struct {
		name string
		mode testkit.Mode
		want model.ErrorKind
	}{
		{"accept then close", testkit.CloseOnAccept, model.ErrEngineSilent},
		{"accept then reset", testkit.ResetOnAccept, model.ErrEngineSilent},
		{"stall", testkit.Stall, model.ErrEngineSilent},
		{"garbage", testkit.Garbage, model.ErrEngineSilent},
		{"refuse", testkit.Refuse, model.ErrUnreachable},
	} {
		if err := proxy.SetMode(mode.mode); err != nil {
			t.Fatal(err)
		}
		try(mode.name, mode.want, proxy.Port())
	}
	proxy.SetMode(testkit.Pass)
	try("pass (control)", "", proxy.Port())

	if err := container.Pause(context.Background()); err != nil {
		t.Fatal(err)
	}
	func() {
		defer container.Unpause(context.Background())
		try("paused container", model.ErrEngineSilent, container.Port)
	}()

	// Cut the connection at many points: login and inside a names batch.
	dbName := newDB(t, container, "")
	adminExec(t, admin(t, container, dbName), c9DDL)
	for _, cutAfterBytes := range []int64{0, 30, 200, 1000, 2500, 4000, 6000, 9000, 11000, 12000, 13000, 14000, 20000} {
		proxy.SetResetAfter(cutAfterBytes)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		conn, err := openProfile(ctx, prof, container.Password, Options{})
		stage := "open"
		var evidence model.ReadEvidence
		var names model.NamesAndEdges
		if err == nil {
			stage = "names"
			names, evidence, err = conn.Names(ctx, dbRef(dbName))
			conn.Close()
		}
		cancel()
		if err == nil {
			t.Logf("reset after %d bytes: names completed (%d objects, matched %v) before the cut", cutAfterBytes, len(names.Objects), evidence.PassesMatched)
			continue
		}
		var modelErr *model.Error
		asModelError(err, &modelErr)
		t.Logf("reset after %d bytes: %s failed with %s: %s", cutAfterBytes, stage, modelErr.Kind, modelErr.Message)
		if len(names.Objects) != 0 {
			t.Errorf("reset after %d bytes: objects returned with an error", cutAfterBytes)
		}
		if stage == "names" && modelErr.Kind != model.ErrInterrupted {
			t.Errorf("reset after %d bytes during a read: kind %s", cutAfterBytes, modelErr.Kind)
		}
	}
	proxy.SetMode(testkit.Pass)
}

// F3: one database held in RESTORING: not ready, with the engine's word;
// siblings work.
func TestF3Restoring(t *testing.T) {
	container := sharedServer(t, "2022")
	src := newDB(t, container, "")
	adminExec(t, admin(t, container, src), "CREATE TABLE dbo.T (Id int NOT NULL)")
	dst := randomName("tr_")
	master := admin(t, container, "master")
	bak := "/var/opt/mssql/data/" + dst + ".bak"
	adminExec(t, master, "BACKUP DATABASE ["+src+"] TO DISK = N'"+bak+"' WITH INIT",
		fmt.Sprintf("RESTORE DATABASE [%s] FROM DISK = N'%s' WITH NORECOVERY, MOVE N'%s' TO N'/var/opt/mssql/data/%s.mdf', MOVE N'%s_log' TO N'/var/opt/mssql/data/%s.ldf'", dst, bak, src, dst, src, dst))
	t.Cleanup(func() {
		masterPool, _ := container.Admin("master")
		defer masterPool.Close()
		masterPool.Exec("DROP DATABASE [" + dst + "]")
	})
	conn := openSA(t, container)
	_, dbs, err := conn.Server(withTimeout(t, 30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	for _, databaseRow := range dbs {
		if databaseRow.Name == dst {
			t.Logf("server lists %s: state %s guid %v", dst, databaseRow.State, databaseRow.GUID != nil)
			if databaseRow.State != "RESTORING" {
				t.Errorf("state %s", databaseRow.State)
			}
		}
	}
	_, err = conn.Probe(withTimeout(t, 30*time.Second), dbRef(dst))
	var modelErr *model.Error
	if !asModelError(err, &modelErr) {
		t.Fatalf("probe of a restoring database: %v", err)
	}
	t.Logf("probe of the restoring database: %s code %d: %s", modelErr.Kind, modelErr.Code, modelErr.Message)
	if modelErr.Kind != model.ErrNotReady {
		t.Errorf("kind %s, want %s", modelErr.Kind, model.ErrNotReady)
	}
	if _, _, err := conn.Names(withTimeout(t, 30*time.Second), dbRef(dst)); kindOf(err) != model.ErrNotReady {
		t.Errorf("names of a restoring database: %v", err)
	}
	if stamp, err := conn.Probe(withTimeout(t, 30*time.Second), dbRef(src)); err != nil || stamp.Evidence.State != "ONLINE" {
		t.Errorf("sibling: %v %+v", err, stamp)
	}
}

// F6: drop the network. Every call ends within its limit.
func TestF6NetworkDrops(t *testing.T) {
	container := sharedServer(t, "2022")
	dbName := newDB(t, container, "")
	adb := admin(t, container, dbName)
	adminExec(t, adb, c9DDL)
	proxy, err := testkit.NewProxy(container.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	opts := Options{Grace: time.Second}
	ctx0 := withTimeout(t, 30*time.Second)
	conn, err := openProfile(ctx0, profileFor("127.0.0.1", proxy.Port(), "sa"), container.Password, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	readNames(t, conn, dbName) // a pooled session now exists
	limit := 3 * time.Second
	bound := limit + opts.Grace + 700*time.Millisecond
	timed := func(what string, call func(ctx context.Context) error) {
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		start := time.Now()
		err := call(ctx)
		took := time.Since(start)
		t.Logf("%s: %s after %v", what, kindOf(err), took.Round(time.Millisecond))
		if err == nil {
			t.Errorf("%s: succeeded with the network frozen", what)
		}
		if took > bound {
			t.Errorf("%s: took %v, bound %v", what, took, bound)
		}
	}
	proxy.Freeze(true)
	timed("names on a pooled session", func(ctx context.Context) error { _, _, err := conn.Names(ctx, dbRef(dbName)); return err })
	timed("probe needing a new login", func(ctx context.Context) error { _, err := conn.Probe(ctx, dbRef("msdb")); return err })
	timed("server", func(ctx context.Context) error { _, _, err := conn.Server(ctx); return err })
	proxy.Freeze(false)

	// Frozen while the batch waits on the server between its passes.
	conn2, err := openProfile(withTimeout(t, 30*time.Second), profileFor("127.0.0.1", proxy.Port(), "sa"), container.Password, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer conn2.Close()
	pause := newPauser(t, adb, admin(t, container, "master"))
	pause.install(conn2, "pass2:context")
	pause.hold()
	done := make(chan struct{})
	var took time.Duration
	var rerr error
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		start := time.Now()
		_, _, rerr = conn2.Names(ctx, dbRef(dbName))
		took = time.Since(start)
		close(done)
	}()
	pause.waitBlocked()
	proxy.Freeze(true)
	pause.release()
	<-done
	proxy.Freeze(false)
	t.Logf("names frozen mid-batch: %s after %v", kindOf(rerr), took.Round(time.Millisecond))
	if rerr == nil || took > bound {
		t.Errorf("mid-batch: err=%v took=%v", rerr, took)
	}
}

// F7: wrong password: login refused, with no invented cause and no password
// in the error.
func TestF7WrongPassword(t *testing.T) {
	container := sharedServer(t, "2022")
	wrong := "Wrong-" + testkit.Password()
	_, err := openProfile(withTimeout(t, 30*time.Second), profileFor("127.0.0.1", container.Port, "sa"), wrong, Options{})
	var modelErr *model.Error
	if !asModelError(err, &modelErr) {
		t.Fatalf("got %v", err)
	}
	t.Logf("wrong password: %s code %d: %q", modelErr.Kind, modelErr.Code, modelErr.Message)
	if modelErr.Kind != model.ErrLoginRefused || modelErr.Code != 18456 {
		t.Errorf("kind %s code %d", modelErr.Kind, modelErr.Code)
	}
	if strings.Contains(err.Error(), wrong) || strings.Contains(fmt.Sprintf("%+v", modelErr), wrong) {
		t.Error("the password appears in the error")
	}
	if !strings.HasPrefix(modelErr.Message, "Login failed for user 'sa'.") {
		t.Errorf("message is not the server's own text: %q", modelErr.Message)
	}
}

// F8: two listeners on 127.0.0.1 and [::1]: the literal address is the one
// reached, and localhost is refused before any connection is made.
func TestF8LiteralAddress(t *testing.T) {
	container := sharedServer(t, "2022")
	listener, err := net.Listen("tcp", net.JoinHostPort("::1", strconv.Itoa(container.Port)))
	if err != nil {
		t.Skipf("cannot listen on [::1]:%d (%v): reaching the IPv6 literal stays unproven", container.Port, err)
	}
	defer listener.Close()
	var handlers sync.WaitGroup
	var count int
	var mu sync.Mutex
	go func() {
		for {
			accepted, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			count++
			mu.Unlock()
			handlers.Add(1)
			go func() {
				defer handlers.Done()
				buffer := make([]byte, 256)
				rand.Read(buffer)
				accepted.Write(buffer)
				time.Sleep(time.Second)
				accepted.Close()
			}()
		}
	}()
	conn, err := openProfile(withTimeout(t, 30*time.Second), profileFor("127.0.0.1", container.Port, "sa"), container.Password, Options{})
	if err != nil {
		t.Fatalf("127.0.0.1: %v", err)
	}
	info, _, err := conn.Server(withTimeout(t, 30*time.Second))
	conn.Close()
	if err != nil || !strings.HasPrefix(info.PeerAddress, "127.0.0.1:") {
		t.Errorf("127.0.0.1 reached %q (%v)", info.PeerAddress, err)
	}
	_, err = openProfile(withTimeout(t, 5*time.Second), profileFor("::1", container.Port, "sa"), container.Password, Options{})
	if kindOf(err) != model.ErrEngineSilent {
		t.Errorf("::1: %v", err)
	}
	mu.Lock()
	before := count
	mu.Unlock()
	if before == 0 {
		t.Error("::1 did not reach the [::1] listener")
	}
	_, err = openProfile(withTimeout(t, 5*time.Second), profileFor("localhost", container.Port, "sa"), container.Password, Options{})
	var modelErr *model.Error
	if !asModelError(err, &modelErr) || !strings.Contains(modelErr.Message, "127.0.0.1") {
		t.Errorf("localhost: %v", err)
	}
	mu.Lock()
	after := count
	mu.Unlock()
	if after != before {
		t.Error("localhost made a connection")
	}
	t.Logf("localhost refused: %s", modelErr.Message)
}

// F11: the Azure SQL Edge container.
func TestF11AzureSQLEdge(t *testing.T) {
	t.Skip("Azure SQL Edge is out of scope on this x86-64 Windows machine: the image is retired and is the Mac's ARM64 stand-in. " +
		"Unproven: database_guid availability, the optional catalog views it lacks, and every structure, approval and publication row on it.")
}
