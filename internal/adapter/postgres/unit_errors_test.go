package postgres

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"strings"
	"syscall"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"troth/internal/model"
	"troth/internal/testkit"
)

func validProfile() model.Profile {
	return model.Profile{Engine: model.EnginePostgres, Host: "127.0.0.1", Port: 5432, TLSPolicy: model.TLSPinFirstUse, User: "troth"}
}

func TestCheckProfile(t *testing.T) {
	cases := map[string]func(*model.Profile){
		"other engine":      func(p *model.Profile) { p.Engine = model.EngineSQLServer },
		"empty host":        func(p *model.Profile) { p.Host = "" },
		"spaces":            func(p *model.Profile) { p.Host = " 127.0.0.1" },
		"localhost":         func(p *model.Profile) { p.Host = "LocalHost." },
		"host with port":    func(p *model.Profile) { p.Host = "db/x" },
		"bracketed":         func(p *model.Profile) { p.Host = "[::1]" },
		"port zero":         func(p *model.Profile) { p.Port = 0 },
		"port too high":     func(p *model.Profile) { p.Port = 70000 },
		"no TLS policy":     func(p *model.Profile) { p.TLSPolicy = "" },
		"pin without pin":   func(p *model.Profile) { p.TLSPolicy, p.PinnedCert = model.TLSVerify, "ab" },
		"no login":          func(p *model.Profile) { p.User = "" },
		"unknown TLS value": func(p *model.Profile) { p.TLSPolicy = "maybe" },
	}
	for name, change := range cases {
		profile := validProfile()
		change(&profile)
		if err := checkProfile(profile); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := checkProfile(validProfile()); err != nil {
		t.Errorf("valid profile refused: %v", err)
	}
	profile := validProfile()
	profile.TLSPolicy = ""
	if err := checkProfile(profile); err.Kind != model.ErrTLS {
		t.Errorf("missing policy is %s, want tls", err.Kind)
	}
}

func TestClassifyServerErrors(t *testing.T) {
	cases := []struct {
		code     string
		severity string
		during   phase
		want     model.ErrorKind
	}{
		{"28P01", "FATAL", phaseConnect, model.ErrLoginRefused},
		{"28000", "FATAL", phaseConnect, model.ErrLoginRefused},
		{"3D000", "FATAL", phaseConnect, model.ErrNotReady},
		{"57P03", "FATAL", phaseConnect, model.ErrNotReady},
		{"55000", "FATAL", phaseConnect, model.ErrNotReady},
		{"42501", "FATAL", phaseConnect, model.ErrNotReady},
		{"42501", "ERROR", phaseRead, model.ErrOther},
		{"55P03", "ERROR", phaseRead, model.ErrLockTimeout},
		{"57014", "ERROR", phaseRead, model.ErrDeadline},
		{"08006", "FATAL", phaseRead, model.ErrInterrupted},
		{"57P01", "FATAL", phaseRead, model.ErrInterrupted},
		{"25P03", "FATAL", phaseRead, model.ErrInterrupted},
		{"42P01", "ERROR", phaseRead, model.ErrOther},
		{"55000", "ERROR", phaseRead, model.ErrOther},
	}
	for _, c := range cases {
		err := &pgconn.PgError{Severity: c.severity, SeverityUnlocalized: c.severity, Code: c.code, Message: "the server said secret-password"}
		got := classify(context.Background(), err, c.during, nil, "secret-password")
		if got.Kind != c.want {
			t.Errorf("%s %s: %s, want %s", c.code, c.severity, got.Kind, c.want)
		}
		if strings.Contains(got.Message, "secret-password") || !strings.Contains(got.Message, c.code) {
			t.Errorf("%s: message %q", c.code, got.Message)
		}
		if stateOf(got) != c.code || got.State != c.code || got.Code != 0 {
			t.Errorf("%s: state %q code %d", c.code, stateOf(got), got.Code)
		}
		var pgErr *pgconn.PgError
		if errors.As(got, &pgErr) {
			t.Errorf("%s: the driver's error is kept", c.code)
		}
	}
}

func TestClassifyDialAndSocketFailures(t *testing.T) {
	refused := &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
	if got := classifyDialFailure(refused, false); got.Kind != model.ErrUnreachable {
		t.Errorf("refused: %s", got.Kind)
	}
	if got := classifyDialFailure(&net.DNSError{Name: "nowhere.invalid", IsNotFound: true}, false); got.Kind != model.ErrUnreachable || !strings.Contains(got.Message, "nowhere.invalid") {
		t.Errorf("dns: %+v", got)
	}
	if got := classifyReadFailure(io.EOF, false); got.Kind != model.ErrInterrupted {
		t.Errorf("eof during read: %s", got.Kind)
	}
	if got := classifyReadFailure(io.EOF, true); got.Kind != model.ErrDeadline {
		t.Errorf("after deadline: %s", got.Kind)
	}
}

// A port that accepts and then says nothing, or something that is not
// PostgreSQL's answer, is engine-silent; an answer of N under a policy that
// requires TLS is a TLS refusal.
func TestClassifyLoginEvidence(t *testing.T) {
	silent := &loginAttempt{ctx: context.Background(), dialed: true, socket: newWatchedSocket(nil)}
	silent.socket.recordFailure(io.EOF)
	if got := classifyLoginFailure(errors.New("x"), silent, false); got.Kind != model.ErrEngineSilent {
		t.Errorf("silent: %s", got.Kind)
	}
	noTLS := &loginAttempt{ctx: context.Background(), dialed: true, tlsRequested: true, socket: newWatchedSocket(nil)}
	noTLS.socket.bytesRead.Store(1)
	noTLS.socket.firstByte.Store('N')
	if got := classifyLoginFailure(errors.New("server refused TLS connection"), noTLS, false); got.Kind != model.ErrTLS {
		t.Errorf("no TLS: %s", got.Kind)
	}
	refusedCert := &loginAttempt{ctx: context.Background(), dialed: true}
	refusedCert.recordTLSCheck("abc", tls.VersionTLS13, errors.New("certificate SHA-256 abc differs from the pinned def"))
	if got := classify(context.Background(), errors.New("tls"), phaseConnect, refusedCert, ""); got.Kind != model.ErrTLS || got.PresentedCert != "abc" {
		t.Errorf("refused certificate: %+v", got)
	}
	redirect := &loginAttempt{ctx: context.Background()}
	redirect.recordRedirect("10.0.0.1:5432")
	if got := classifyLoginFailure(errRedirectRefused, redirect, false); got.Kind != model.ErrOther {
		t.Errorf("redirect: %s", got.Kind)
	}
}

func TestSameHostPort(t *testing.T) {
	if !sameHostPort("127.0.0.1:5432", "127.0.0.1:5432") || !sameHostPort("DB.example:1", "db.example:1") {
		t.Error("equal addresses differ")
	}
	if sameHostPort("127.0.0.1:5432", "127.0.0.1:5433") || sameHostPort("127.0.0.2:5432", "127.0.0.1:5432") {
		t.Error("different addresses match")
	}
}

// The certificate check of each policy.
func TestCheckCertificate(t *testing.T) {
	ca, err := testkit.NewCA()
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := ca.Issue("db.test", []string{"db.test"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	other, err := ca.Issue("db.test", []string{"db.test"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	state := func(l *testkit.Leaf) tls.ConnectionState {
		cert, err := x509.ParseCertificate(l.TLS.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		return tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, Version: tls.VersionTLS13}
	}
	verify := &transport{tlsName: "db.test", policy: tlsPolicy{mode: model.TLSVerify}, rootCAs: ca.Pool()}
	if err := verify.checkCertificate(state(leaf)); err != nil {
		t.Errorf("verify: %v", err)
	}
	wrongName := &transport{tlsName: "other.test", policy: tlsPolicy{mode: model.TLSVerify}, rootCAs: ca.Pool()}
	if err := wrongName.checkCertificate(state(leaf)); err == nil {
		t.Error("a certificate for another name was accepted")
	}
	pinned := &transport{policy: tlsPolicy{mode: model.TLSPinFirstUse, pinned: leaf.SHA256}}
	if err := pinned.checkCertificate(state(leaf)); err != nil {
		t.Errorf("pinned: %v", err)
	}
	if err := pinned.checkCertificate(state(other)); err == nil {
		t.Error("another certificate was accepted against the pin")
	}
	firstUse := &transport{policy: tlsPolicy{mode: model.TLSPinFirstUse}}
	if err := firstUse.checkCertificate(state(leaf)); err != nil || firstUse.firstUsePin != leaf.SHA256 {
		t.Errorf("first use: %v %q", err, firstUse.firstUsePin)
	}
	if err := firstUse.checkCertificate(state(other)); err == nil {
		t.Error("the certificate changed within one connection and was accepted")
	}
	anyway := &transport{policy: tlsPolicy{mode: model.TLSTrustAnyway}}
	if err := anyway.checkCertificate(state(other)); err != nil {
		t.Errorf("trust-unverified: %v", err)
	}
	if text := anyway.tlsState(linkEvidence{plain: true}); !strings.Contains(text, "NOT encrypted") {
		t.Errorf("plain link: %q", text)
	}
	if text := pinned.tlsState(linkEvidence{tlsVersion: tls.VersionTLS13}); !strings.Contains(text, "remembered SHA-256") {
		t.Errorf("pinned link: %q", text)
	}
}

func TestWithoutPassword(t *testing.T) {
	err := withoutPassword(&model.Error{Kind: model.ErrOther, Message: "bad pw hunter2", Err: errors.New("hunter2")}, "hunter2")
	if strings.Contains(err.Message, "hunter2") || err.Err != nil {
		t.Errorf("%+v", err)
	}
}
