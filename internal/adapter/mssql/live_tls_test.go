package mssql

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

const tlsConf = `[network]
tlscert = /var/opt/mssql/troth-test.pem
tlskey = /var/opt/mssql/troth-test.key
tlsprotocols = 1.2
forceencryption = 0
`

// F10, as far as local certificates allow: a container serving a certificate
// from a test authority for the name troth-db.test. Verify accepts it with
// the right name, refuses a wrong name and an unknown authority, and accepts
// a rotated certificate from the same authority; pin-first-use refuses the
// rotated one against the old pin. The address is 127.0.0.1 with the name
// given as the TLS name: resolving a real remote DNS name stays unproven here.
func TestF10Certificates(t *testing.T) {
	needLive(t)
	ctx := withTimeout(t, 6*time.Minute)
	ca, err := testkit.NewCA()
	if err != nil {
		t.Fatal(err)
	}
	ips := []net.IP{net.ParseIP("127.0.0.1")}
	leaf1, err := ca.Issue("troth-db.test", []string{"troth-db.test"}, ips)
	if err != nil {
		t.Fatal(err)
	}
	container, err := testkit.Start(ctx, testkit.StartOptions{Image: testkit.Image2022, Tag: "f10", Files: map[string][]byte{
		"/var/opt/mssql/mssql.conf":     []byte(tlsConf),
		"/var/opt/mssql/troth-test.pem": leaf1.CertPEM,
		"/var/opt/mssql/troth-test.key": leaf1.KeyPEM,
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { container.Remove(context.Background()) })
	if err := container.WaitReady(ctx, 3*time.Minute); err != nil {
		t.Fatal(err)
	}
	logEngineBuild(t, container)

	verify := func(name string, pool bool) model.Profile {
		profile := profileFor("127.0.0.1", container.Port, "sa")
		profile.TLSPolicy, profile.TLSName = model.TLSVerify, name
		return profile
	}
	withCA := Options{RootCAs: ca.Pool()}
	open := func(what string, profile model.Profile, opts Options) (model.ServerInfo, error) {
		conn, err := openProfile(withTimeout(t, 30*time.Second), profile, container.Password, opts)
		if err != nil {
			var modelErr *model.Error
			asModelError(err, &modelErr)
			t.Logf("%s: %s: %s", what, modelErr.Kind, modelErr.Message)
			return model.ServerInfo{}, err
		}
		defer conn.Close()
		info, _, err := conn.Server(withTimeout(t, 30*time.Second))
		t.Logf("%s: opened; %s; leaf %s", what, info.TLSState, info.CertSHA256)
		return info, err
	}

	info, err := open("verify, right name", verify("troth-db.test", true), withCA)
	if err != nil || info.CertSHA256 != leaf1.SHA256 || !strings.Contains(info.TLSState, "verified") {
		t.Fatalf("valid certificate: %v %+v", err, info)
	}
	if _, err := open("verify, wrong name", verify("wrong.test", true), withCA); kindOf(err) != model.ErrTLS {
		t.Errorf("wrong name: %v", err)
	}
	if _, err := open("verify, system roots", verify("troth-db.test", false), Options{}); kindOf(err) != model.ErrTLS {
		t.Errorf("unknown authority: %v", err)
	}
	if _, err := open("verify, IP as name", verify("", true), withCA); err != nil {
		t.Errorf("IP SAN: %v", err)
	}

	// Rotate: a new leaf from the same authority, then restart.
	leaf2, err := ca.Issue("troth-db.test", []string{"troth-db.test"}, ips)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, content := range map[string][]byte{"troth-test.pem": leaf2.CertPEM, "troth-test.key": leaf2.KeyPEM} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := container.CopyIn(ctx, path, "/var/opt/mssql/"+name); err != nil {
			t.Fatal(err)
		}
	}
	if err := container.Restart(ctx); err != nil {
		t.Fatal(err)
	}
	if err := container.WaitReady(ctx, 3*time.Minute); err != nil {
		t.Fatal(err)
	}
	logEngineBuild(t, container)
	info, err = open("verify after rotation", verify("troth-db.test", true), withCA)
	if err != nil || info.CertSHA256 != leaf2.SHA256 {
		t.Errorf("rotated certificate under verify: %v %s", err, info.CertSHA256)
	}
	pin := profileFor("127.0.0.1", container.Port, "sa")
	pin.PinnedCert = leaf1.SHA256
	if _, err := open("pin of the old leaf after rotation", pin, Options{}); kindOf(err) != model.ErrTLS {
		t.Errorf("old pin: %v", err)
	}
	pin.PinnedCert = strings.ToUpper(leaf2.SHA256)
	if _, err := open("pin of the new leaf", pin, Options{}); err != nil {
		t.Errorf("new pin: %v", err)
	}
	trust := profileFor("127.0.0.1", container.Port, "sa")
	trust.TLSPolicy = model.TLSTrustAnyway
	if info, err := open("trust-unverified", trust, Options{}); err != nil || !strings.Contains(info.TLSState, "NOT verified") {
		t.Errorf("trust-unverified: %v", err)
	}
}

// A server whose own certificate is self-signed and has expired: it can be
// remembered or trusted, and "Encrypt and verify" refuses it.
func TestF10ExpiredSelfSigned(t *testing.T) {
	needLive(t)
	ctx := withTimeout(t, 6*time.Minute)
	leaf, err := testkit.ExpiredSelfSigned("old-server.test")
	if err != nil {
		t.Fatal(err)
	}
	container, err := testkit.Start(ctx, testkit.StartOptions{Image: testkit.Image2022, Tag: "expired", Files: map[string][]byte{
		"/var/opt/mssql/mssql.conf":     []byte(tlsConf),
		"/var/opt/mssql/troth-test.pem": leaf.CertPEM,
		"/var/opt/mssql/troth-test.key": leaf.KeyPEM,
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { container.Remove(context.Background()) })
	if err := container.WaitReady(ctx, 3*time.Minute); err != nil {
		t.Fatal(err)
	}
	connect := func(policy model.TLSPolicy, pinned string) (model.ServerInfo, error) {
		profile := profileFor("127.0.0.1", container.Port, "sa")
		profile.TLSPolicy, profile.PinnedCert = policy, pinned
		conn, err := openProfile(withTimeout(t, 30*time.Second), profile, container.Password, Options{})
		if err != nil {
			return model.ServerInfo{}, err
		}
		defer conn.Close()
		info, _, err := conn.Server(withTimeout(t, 30*time.Second))
		return info, err
	}

	info, err := connect(model.TLSPinFirstUse, "")
	if err != nil || info.CertSHA256 != leaf.SHA256 {
		t.Fatalf("first use: %v, certificate %s, want %s", err, info.CertSHA256, leaf.SHA256)
	}
	if _, err := connect(model.TLSPinFirstUse, info.CertSHA256); err != nil {
		t.Errorf("remembered: %v", err)
	}
	if _, err := connect(model.TLSTrustAnyway, ""); err != nil {
		t.Errorf("trusted: %v", err)
	}
	if _, err := connect(model.TLSVerify, ""); kindOf(err) != model.ErrTLS {
		t.Errorf("verify must refuse it: %v", err)
	}
}
