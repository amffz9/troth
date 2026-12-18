package core

import (
	"strings"
	"testing"

	"troth/internal/api"
	"troth/internal/config"
	m "troth/internal/model"
)

// A restarted SQL Server presents a new certificate. The connection is
// refused with both certificates shown; after the user accepts the new one,
// the databases match again.
func TestRestartedServerCertificateIsAccepted(t *testing.T) {
	f := newFixture(t, writable)
	if pinned := f.connectionView(f.profileID).Profile.PinnedCert; pinned != "c0ffeesrvA" {
		t.Fatalf("remembered at the first connection: %q", pinned)
	}
	f.loadNames(f.profileID, f.billingID)
	f.catalog.SetCert("deadbeef")

	refused := f.connect(f.profileID)
	if refused.Transport != api.CertificateRefused || refused.CertificateChange == nil ||
		*refused.CertificateChange != (api.CertificateChange{Remembered: "c0ffeesrvA", Presented: "deadbeef"}) {
		t.Fatalf("the refusal must name both certificates: %s %+v", refused.Transport, refused.CertificateChange)
	}
	if f.databaseView(f.profileID, f.billingID).Read.Allow {
		t.Fatal("nothing may be read before the certificate is accepted")
	}
	f.acceptCertificate(f.profileID, refused)
	accepted := f.connect(f.profileID)

	if accepted.Transport != api.Connected || accepted.CertificateChange != nil || accepted.Profile.PinnedCert != "deadbeef" {
		t.Fatalf("after accepting: %s %+v %q", accepted.Transport, accepted.CertificateChange, accepted.Profile.PinnedCert)
	}
	if identity := f.databaseView(f.profileID, f.billingID).Identity; identity != api.Matching {
		t.Fatalf("the same database must still match: %s", identity)
	}
	if held := f.heldNames(f.profileID, f.billingID); held.Database.Names.Mark.Kind != api.MarkStale {
		t.Fatalf("names read before the restart stay stale until read again: %+v", held.Database.Names.Mark)
	}
	if entries := pinEntries(t, f.harness); len(entries) != 2 || entries[1].OldCertificate != "c0ffeesrvA" || entries[1].NewCertificate != "deadbeef" {
		t.Fatalf("both certificates are logged: %+v", entries)
	}
}

// Only the certificate that was shown can be accepted, and only while it waits.
func TestOnlyTheShownCertificateIsAccepted(t *testing.T) {
	f := newFixture(t, writable)
	if _, err := f.core.AcceptCertificate(f.ctx, f.profileID, "deadbeef"); err == nil {
		t.Fatal("accepted a certificate although none was refused")
	}
	f.catalog.SetCert("deadbeef")
	shown := f.connect(f.profileID).CertificateChange.Presented
	f.catalog.SetCert("badc0de")
	f.connect(f.profileID)

	for _, presented := range []string{shown, ""} {
		if _, err := f.core.AcceptCertificate(f.ctx, f.profileID, presented); err == nil || !strings.Contains(err.Error(), "since it was shown") {
			t.Fatalf("accepted %q although the server now presents another: %v", presented, err)
		}
	}
	if pinned := f.connectionView(f.profileID).Profile.PinnedCert; pinned != "c0ffeesrvA" {
		t.Fatalf("a refused acceptance must change nothing: %q", pinned)
	}
}

// Accepting a certificate accepts no database: a replaced server still
// reports every identity as changed.
func TestAcceptedCertificateAcceptsNoDatabase(t *testing.T) {
	f := newFixture(t, writable)
	replacement := f.server("replacement")
	replacement.AddDB("Billing", "99990000-0000-0000-0000-000000000009", "2026-12-16T09:00:00.000")
	f.adapter.Route("127.0.0.1", f.port(f.profileID), replacement)

	f.acceptCertificate(f.profileID, f.connect(f.profileID))
	f.connect(f.profileID)

	if database := f.databaseView(f.profileID, f.billingID); database.Identity != api.Changed || database.Read.Allow {
		t.Fatalf("a replaced server must report changed identity: %+v", database)
	}
}

// A certificate that changes while connected ends the connection, as if the
// server had been refused when connecting.
func TestCertificateChangedWhileConnected(t *testing.T) {
	f := newFixture(t, writable)
	f.catalog.SetCert("deadbeef")

	view := f.refresh(f.profileID)

	if view.Transport != api.CertificateRefused || view.CertificateChange == nil || view.CertificateChange.Presented != "deadbeef" {
		t.Fatalf("want a refused certificate: %s %+v", view.Transport, view.CertificateChange)
	}
	if f.databaseView(f.profileID, f.billingID).Read.Allow {
		t.Fatal("nothing may be read on it")
	}
}

func pinEntries(t *testing.T, e *harness) []config.LogEntry {
	t.Helper()
	e.core.wg.Wait()
	store, err := config.Open(e.configDir)
	if err != nil {
		t.Fatal(err)
	}
	log, err := store.Log()
	if err != nil {
		t.Fatal(err)
	}
	var entries []config.LogEntry
	for _, entry := range log {
		if entry.Action == config.ActionPinCert {
			entries = append(entries, entry)
		}
	}
	return entries
}

// Choosing another TLS policy forgets the remembered certificate: it has no
// meaning there. Choosing to remember again starts with the next one seen.
func TestChangingTheTLSPolicyForgetsTheCertificate(t *testing.T) {
	for _, policy := range []m.TLSPolicy{m.TLSTrustAnyway, m.TLSVerify} {
		f := newFixture(t, writable)
		settings := f.connectionView(f.profileID).Profile
		if settings.PinnedCert == "" {
			t.Fatal("the fixture's certificate must be remembered")
		}
		settings.TLSPolicy = policy

		saved, err := f.core.SaveConnection(f.ctx, api.ProfileInput{Profile: settings})

		if err != nil || saved.Profile.PinnedCert != "" {
			t.Fatalf("%s: the certificate is still remembered: %q, %v", policy, saved.Profile.PinnedCert, err)
		}
		f.connect(f.profileID) // fails the test unless it connects
	}
}
