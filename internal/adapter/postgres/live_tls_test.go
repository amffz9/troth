package postgres

import (
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

// fakeTLSServer answers one PostgreSQL SSLRequest with 'S', makes the TLS
// handshake with its own certificate, and reports what the client sent after
// it: nothing when the client refused the certificate.
func fakeTLSServer(t *testing.T, leaf *testkit.Leaf) (port int, received <-chan string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	out := make(chan string, 1)
	go func() {
		client, err := listener.Accept()
		if err != nil {
			out <- "accept failed"
			return
		}
		defer client.Close()
		client.SetDeadline(time.Now().Add(10 * time.Second))
		request := make([]byte, 8)
		if _, err := io.ReadFull(client, request); err != nil || binary.BigEndian.Uint32(request[4:]) != 80877103 {
			out <- "no SSLRequest"
			return
		}
		client.Write([]byte{'S'})
		server := tls.Server(client, &tls.Config{Certificates: []tls.Certificate{leaf.TLS}})
		if err := server.Handshake(); err != nil {
			out <- ""
			return
		}
		buffer := make([]byte, 4096)
		n, _ := server.Read(buffer)
		out <- string(buffer[:n])
	}()
	return listener.Addr().(*net.TCPAddr).Port, out
}

// With the wrong certificate pinned, the login stops in the TLS handshake:
// the server receives neither the login name nor the password (row F10). The
// same fake server, trusted, does receive the startup message, which shows
// that the fake would have seen it.
func TestLivePinMismatchSendsNothing(t *testing.T) {
	needLive(t)
	ca, err := testkit.NewCA()
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := ca.Issue("fake", nil, []net.IP{net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	profile := func(port int, policy model.TLSPolicy, pinned string) model.Profile {
		return model.Profile{Engine: model.EnginePostgres, Host: "127.0.0.1", Port: port, TLSPolicy: policy, PinnedCert: pinned, User: "troth_probe_user"}
	}

	port, received := fakeTLSServer(t, leaf)
	_, err = New(Options{}).Open(withTimeout(t, 30*time.Second), profile(port, model.TLSPinFirstUse, strings.Repeat("ab", 32)), "secret-password-1")
	own, _ := err.(*model.Error)
	if own == nil || own.Kind != model.ErrTLS || own.PresentedCert != leaf.SHA256 {
		t.Fatalf("pin mismatch: %+v", err)
	}
	if got := <-received; got != "" {
		t.Fatalf("the server received %q after a refused certificate", got)
	}

	port, received = fakeTLSServer(t, leaf)
	New(Options{}).Open(withTimeout(t, 30*time.Second), profile(port, model.TLSTrustAnyway, ""), "secret-password-2")
	if got := <-received; !strings.Contains(got, "troth_probe_user") {
		t.Fatalf("control: the trusted login sent %q", got)
	}
}

func TestLiveTLSPolicies(t *testing.T) {
	forVersions(t, func(t *testing.T, server *liveServer) {
		password := server.container.Password
		open := func(options Options, change func(*model.Profile)) (model.Conn, error) {
			profile := profileFor(server, "postgres")
			change(&profile)
			conn, err := New(options).Open(withTimeout(t, time.Minute), profile, password)
			if err == nil {
				t.Cleanup(func() { conn.Close() })
			}
			return conn, err
		}

		_, err := open(Options{}, func(p *model.Profile) { p.PinnedCert = strings.Repeat("0", 64) })
		if own, _ := err.(*model.Error); own == nil || own.Kind != model.ErrTLS || own.PresentedCert != server.leaf.SHA256 {
			t.Errorf("pin mismatch: %+v", err)
		}

		conn, err := open(Options{}, func(p *model.Profile) { p.PinnedCert = strings.ToUpper(server.leaf.SHA256) })
		if err != nil {
			t.Fatalf("pinned: %v", err)
		}
		if info, _, err := conn.Server(withTimeout(t, time.Minute)); err != nil || !strings.Contains(info.TLSState, "matches the remembered SHA-256") {
			t.Errorf("pinned server info %+v %v", info, err)
		}

		conn, err = open(Options{RootCAs: server.ca.Pool()}, func(p *model.Profile) { p.TLSPolicy, p.TLSName = model.TLSVerify, "db.test" })
		if err != nil {
			t.Fatalf("verify: %v", err)
		}
		if info, _, err := conn.Server(withTimeout(t, time.Minute)); err != nil || !strings.Contains(info.TLSState, `name "db.test" verified`) {
			t.Errorf("verified server info %+v %v", info, err)
		}

		if _, err := open(Options{}, func(p *model.Profile) { p.TLSPolicy, p.TLSName = model.TLSVerify, "db.test" }); errorKind(err) != model.ErrTLS {
			t.Errorf("verify against system roots: %v", err)
		}
		if _, err := open(Options{RootCAs: server.ca.Pool()}, func(p *model.Profile) { p.TLSPolicy, p.TLSName = model.TLSVerify, "other.test" }); errorKind(err) != model.ErrTLS {
			t.Errorf("verify with the wrong name: %v", err)
		}
	})
}

// A server without TLS is refused under verify and pin-first-use, and used,
// with the state saying so, only when the profile trusts unverified
// connections.
func TestLiveServerWithoutTLS(t *testing.T) {
	needLive(t)
	server, err := startServer(testkit.ImagePostgres17, false, "plain")
	if err != nil {
		t.Fatal(err)
	}
	for _, policy := range []model.TLSPolicy{model.TLSVerify, model.TLSPinFirstUse} {
		profile := profileFor(server, "postgres")
		profile.TLSPolicy = policy
		_, err := New(Options{}).Open(withTimeout(t, time.Minute), profile, server.container.Password)
		if errorKind(err) != model.ErrTLS || !strings.Contains(err.Error(), "does not offer TLS") {
			t.Errorf("%s: %v", policy, err)
		}
	}
	profile := profileFor(server, "postgres")
	profile.TLSPolicy = model.TLSTrustAnyway
	conn, err := New(Options{}).Open(withTimeout(t, time.Minute), profile, server.container.Password)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	info, _, err := conn.Server(withTimeout(t, time.Minute))
	if err != nil || !strings.HasPrefix(info.TLSState, "NOT encrypted") || info.CertSHA256 != "" {
		t.Errorf("plain server info %+v %v", info, err)
	}
	session, err := conn.OpenQuery(withTimeout(t, time.Minute), dbRef("postgres"), model.QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	r := &heard{}
	if err := session.Run(withTimeout(t, time.Minute), "SELECT 1 AS one", r); err != nil || !r.has("row 1") {
		t.Errorf("query over a plain connection: %v %q", err, r.lines)
	}
}

// What a port that is not a PostgreSQL server does is named from what the
// socket saw.
func TestLiveNotAServer(t *testing.T) {
	needLive(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			client.Write([]byte("HTTP/1.1 400 Bad Request\r\n\r\n"))
			client.Close()
		}
	}()
	profile := model.Profile{Engine: model.EnginePostgres, Host: "127.0.0.1", Port: port, TLSPolicy: model.TLSTrustAnyway, User: "x"}
	if _, err := New(Options{}).Open(withTimeout(t, 30*time.Second), profile, "pw"); errorKind(err) != model.ErrEngineSilent {
		t.Errorf("an HTTP port: %v", err)
	}
	listener.Close()
	if _, err := New(Options{}).Open(withTimeout(t, 30*time.Second), profile, "pw"); errorKind(err) != model.ErrUnreachable {
		t.Errorf("a closed port: %v", err)
	}
	profile.Port, _ = strconv.Atoi("1")
	if _, err := New(Options{}).Open(withTimeout(t, 30*time.Second), profile, "pw"); errorKind(err) != model.ErrUnreachable {
		t.Errorf("port 1: %v", err)
	}
}
