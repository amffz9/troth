package mssql

import (
	"github.com/microsoft/go-mssqldb/integratedauth"
	"github.com/microsoft/go-mssqldb/integratedauth/winsspi"
	"testing"
	"troth/internal/model"
)

func TestWindowsSSPI(t *testing.T) {
	p := profileFor("127.0.0.1", 1433, "")
	p.WindowsAuth = true
	p.TLSPolicy = model.TLSVerify
	if err := checkProfile(p); err != nil {
		t.Fatal(err)
	}
	c := conn{profile: p, transport: newTransport(p.Host, p.Port, p.Host, tlsPolicy{mode: p.TLSPolicy}, nil, 0, New(Options{}).hooks)}
	cfg, err := c.driverConfig("master")
	if err != nil {
		t.Fatal(err)
	}
	auth, err := integratedauth.GetIntegratedAuthenticator(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := auth.(*winsspi.Auth); !ok || cfg.User != "" || cfg.Password != "" {
		t.Fatalf("expected current Windows identity, got %T", auth)
	}
}
