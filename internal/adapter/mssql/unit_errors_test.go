package mssql

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"strings"
	"syscall"
	"testing"

	mssqldrv "github.com/microsoft/go-mssqldb"

	"troth/internal/model"
	"troth/internal/testkit"
)

func TestCheckProfile(t *testing.T) {
	valid := model.Profile{Engine: "sqlserver", Host: "127.0.0.1", Port: 1433, TLSPolicy: model.TLSPinFirstUse, User: "sa"}
	if err := checkProfile(valid); err != nil {
		t.Fatal(err)
	}
	change := func(edit func(*model.Profile)) model.Profile {
		p := valid
		edit(&p)
		return p
	}
	if err := checkProfile(change(func(p *model.Profile) { p.Host = "db.example.com" })); err != nil {
		t.Errorf("a remote server's certificate may be remembered too: %v", err)
	}
	cases := []struct {
		scenario string
		profile  model.Profile
		wantKind model.ErrorKind
	}{
		{"localhost", change(func(p *model.Profile) { p.Host = "localhost" }), model.ErrOther},
		{"no TLS policy", change(func(p *model.Profile) { p.TLSPolicy = "" }), model.ErrTLS},
		{"instance in the host", change(func(p *model.Profile) { p.Host = `127.0.0.1\SQL` }), model.ErrOther},
		{"no login", change(func(p *model.Profile) { p.User = "" }), model.ErrOther},
	}
	for _, c := range cases {
		err := checkProfile(c.profile)
		if err == nil || err.Kind != c.wantKind {
			t.Errorf("%s: got %v, want kind %s", c.scenario, err, c.wantKind)
		}
	}
}

func TestClassifyServerErrors(t *testing.T) {
	ctx := context.Background()
	dialed := &loginAttempt{dialed: true}
	cases := []struct {
		scenario string
		err      mssqldrv.Error
		during   phase
		wantKind model.ErrorKind
		wantCode int
	}{
		{"login refused", mssqldrv.Error{Number: 18456, Message: "Login failed for user 'x'."}, phaseConnect, model.ErrLoginRefused, 18456},
		{"database restoring, then login refused", mssqldrv.Error{Number: 18456, All: []mssqldrv.Error{{Number: 927, Message: "restoring"}, {Number: 18456, Message: "Login failed"}}}, phaseConnect, model.ErrNotReady, 927},
		{"one database closed to the login", mssqldrv.Error{Number: 18456, All: []mssqldrv.Error{{Number: 4060, Message: "Cannot open database"}, {Number: 18456, Message: "Login failed"}}}, phaseConnect, model.ErrNotReady, 4060},
		{"lock timeout", mssqldrv.Error{Number: 1222, Message: "Lock request time out period exceeded."}, phaseRead, model.ErrLockTimeout, 1222},
		{"any other engine error", mssqldrv.Error{Number: 50002, Message: "raised"}, phaseRead, model.ErrOther, 50002},
	}
	for _, c := range cases {
		got := classify(ctx, c.err, c.during, dialed, "")
		if got.Kind != c.wantKind || got.Code != c.wantCode {
			t.Errorf("%s: got %s %d, want %s %d", c.scenario, got.Kind, got.Code, c.wantKind, c.wantCode)
		}
	}
}

func TestClassifySocket(t *testing.T) {
	ctx := context.Background()
	deadlinePassed, cancel := context.WithCancel(ctx)
	cancel()
	closedSocket := newWatchedSocket(nil)
	closedSocket.recordFailure(io.EOF)

	cases := []struct {
		scenario string
		ctx      context.Context
		err      error
		during   phase
		attempt  *loginAttempt
		want     model.ErrorKind
	}{
		{"connection refused", ctx, errors.New("x"), phaseConnect, &loginAttempt{dialFailure: &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}}, model.ErrUnreachable},
		{"closed after accept", ctx, errors.New("unexpected EOF"), phaseConnect, &loginAttempt{dialed: true, socket: closedSocket}, model.ErrEngineSilent},
		{"our certificate check refused", ctx, errors.New("TLS Handshake failed: x"), phaseConnect, &loginAttempt{dialed: true, tlsRefusal: errors.New("certificate SHA-256 a differs")}, model.ErrTLS},
		{"redirect refused", ctx, errRedirectRefused, phaseConnect, &loginAttempt{redirectRefusedTo: "10.0.0.9:1433"}, model.ErrOther},
		{"socket closed during a read", ctx, io.EOF, phaseRead, nil, model.ErrInterrupted},
		{"deadline during a read", deadlinePassed, errors.New("x"), phaseRead, nil, model.ErrDeadline},
	}
	for _, c := range cases {
		if got := classify(c.ctx, c.err, c.during, c.attempt, ""); got.Kind != c.want {
			t.Errorf("%s: got %+v, want %s", c.scenario, got, c.want)
		}
	}
}

// handshake runs a TLS handshake between a server presenting leaf and the
// transport's client configuration, as the login client.currentAttempt.
func handshake(t *testing.T, client *transport, leaf *testkit.Leaf) error {
	t.Helper()
	serverEnd, clientEnd := net.Pipe()
	defer serverEnd.Close()
	defer clientEnd.Close()
	client.currentAttempt = &loginAttempt{ctx: context.Background()}
	server := tls.Server(serverEnd, &tls.Config{Certificates: []tls.Certificate{leaf.TLS}})
	go server.Handshake()
	return tls.Client(clientEnd, client.tlsConfig()).Handshake()
}

// F10 (local certificates, without a server): each TLS policy accepts and
// refuses what §3.1 says it should.
func TestF10TLSPolicies(t *testing.T) {
	ca, err := testkit.NewCA()
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := ca.Issue("db.test", []string{"db.test"}, []net.IP{net.ParseIP("127.0.0.1")})
	rotated, _ := ca.Issue("db.test", []string{"db.test"}, nil)
	otherName, _ := ca.Issue("other.test", []string{"other.test"}, nil)
	clientFor := func(mode model.TLSPolicy, name, pinned string) *transport {
		return newTransport("127.0.0.1", 1433, name, tlsPolicy{mode: mode, pinned: pinned}, ca.Pool(), 0, testHooks{})
	}

	t.Run("verify", func(t *testing.T) {
		client := clientFor(model.TLSVerify, "db.test", "")
		if err := handshake(t, client, leaf); err != nil {
			t.Fatalf("valid certificate refused: %v", err)
		}
		if hash := client.currentAttempt.linkEvidence().certSHA256; hash != leaf.SHA256 {
			t.Errorf("reported hash %s, want %s", hash, leaf.SHA256)
		}
		if err := handshake(t, client, rotated); err != nil {
			t.Errorf("rotated certificate from the same authority refused: %v", err)
		}
		if err := handshake(t, client, otherName); err == nil {
			t.Error("wrong name accepted")
		}
		if err := handshake(t, clientFor(model.TLSVerify, "127.0.0.1", ""), leaf); err != nil {
			t.Errorf("IP address in the certificate refused: %v", err)
		}
		systemRoots := newTransport("127.0.0.1", 1433, "db.test", tlsPolicy{mode: model.TLSVerify}, nil, 0, testHooks{})
		if err := handshake(t, systemRoots, leaf); err == nil {
			t.Error("certificate from an unknown authority accepted")
		}
	})
	t.Run("pin-first-use", func(t *testing.T) {
		firstUse := clientFor(model.TLSPinFirstUse, "127.0.0.1", "")
		if err := handshake(t, firstUse, leaf); err != nil {
			t.Fatalf("first use refused: %v", err)
		}
		if hash := firstUse.currentAttempt.linkEvidence().certSHA256; hash != leaf.SHA256 {
			t.Errorf("first-use hash %s", hash)
		}
		if err := handshake(t, firstUse, rotated); err == nil {
			t.Error("a different certificate accepted after first use in the same connection")
		}
		pinned := clientFor(model.TLSPinFirstUse, "127.0.0.1", leaf.SHA256)
		if err := handshake(t, pinned, leaf); err != nil {
			t.Errorf("pinned certificate refused: %v", err)
		}
		if err := handshake(t, pinned, rotated); err == nil {
			t.Error("rotated certificate accepted against a pin")
		}
	})
	t.Run("trust-unverified", func(t *testing.T) {
		client := clientFor(model.TLSTrustAnyway, "x", "")
		if err := handshake(t, client, otherName); err != nil {
			t.Errorf("refused: %v", err)
		}
		if description := client.tlsState(client.currentAttempt.linkEvidence()); !strings.Contains(description, "NOT verified") {
			t.Errorf("description: %s", description)
		}
	})
}

// A self-signed and expired certificate serves to recognise the server again,
// though no authority vouches for it. "Encrypt and verify" still refuses it.
func TestNeglectedCertificates(t *testing.T) {
	expired, err := testkit.ExpiredSelfSigned("db.test")
	if err != nil {
		t.Fatal(err)
	}
	negative, err := testkit.WithNegativeSerial(expired)
	if err != nil {
		t.Fatal(err)
	}
	for what, leaf := range map[string]*testkit.Leaf{"expired": expired, "negative serial number": negative} {
		t.Run(what, func(t *testing.T) {
			clientFor := func(mode model.TLSPolicy, pinned string) *transport {
				return newTransport("db.test", 1433, "db.test", tlsPolicy{mode: mode, pinned: pinned}, nil, 0, testHooks{})
			}
			if err := handshake(t, clientFor(model.TLSPinFirstUse, ""), leaf); err != nil {
				t.Errorf("first use refused: %v", err)
			}
			if err := handshake(t, clientFor(model.TLSPinFirstUse, leaf.SHA256), leaf); err != nil {
				t.Errorf("remembered certificate refused: %v", err)
			}
			if err := handshake(t, clientFor(model.TLSPinFirstUse, strings.Repeat("0", 64)), leaf); err == nil {
				t.Error("accepted in place of another remembered certificate")
			}
			if err := handshake(t, clientFor(model.TLSTrustAnyway, ""), leaf); err != nil {
				t.Errorf("trust-unverified refused: %v", err)
			}
			if err := handshake(t, clientFor(model.TLSVerify, ""), leaf); err == nil {
				t.Error("verified although no authority vouches for it")
			}
		})
	}
}
