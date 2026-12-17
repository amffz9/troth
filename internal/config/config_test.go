package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	m "troth/internal/model"
)

func testProfile(profileID m.ProfileID) m.Profile {
	return m.Profile{ID: profileID, Label: "billing-dev", Colour: "blue", Glyph: "bB", Engine: "sqlserver", Host: "127.0.0.1", Port: 1433, TLSPolicy: m.TLSPinFirstUse, User: "sa"}
}

func testApproval(profile m.ProfileID, db m.DatabaseID, revision int, guid string) Approval {
	g := guid
	return Approval{Profile: profile, DB: db, Revision: revision, Evidence: m.DatabaseEvidence{Name: "Billing", GUID: &g, CreateDate: "2026-12-01T00:00:00.000"},
		Environment: m.EnvDev, Principal: "sa", ApprovedAt: time.Unix(100, 0).UTC()}
}

func openStore(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestProfilesAndApprovalsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	profile := testProfile("p1")
	if err := store.Commit(Change{Profile: &profile, Approvals: []Approval{testApproval("p1", "d1", 1, "6f1d")}}); err != nil {
		t.Fatal(err)
	}

	reopened := openStore(t, dir)

	if got, ok := reopened.Profile("p1"); !ok || got.Label != "billing-dev" {
		t.Fatalf("profile not kept: %+v", got)
	}
	approvals := reopened.Approvals("p1")
	if len(approvals) != 1 || *approvals[0].Evidence.GUID != "6f1d" || approvals[0].Revision != 1 {
		t.Fatalf("approval not kept: %+v", approvals)
	}
}

// Finding 10: profile and approvals commit together, or not at all.
func TestProfileAndApprovalsCommitTogether(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	profile := testProfile("p1")
	if err := store.PutProfile(profile); err != nil {
		t.Fatal(err)
	}
	profile.Principal = "sa"
	profile.PinnedCert = "c0ffee"
	store.failNextWrite = errors.New("disk full")

	err := store.Commit(Change{Profile: &profile, Approvals: []Approval{testApproval("p1", "d1", 1, "g")}})

	if err == nil {
		t.Fatal("the failed write must be reported")
	}
	for _, s := range []*Store{store, openStore(t, dir)} {
		got, _ := s.Profile("p1")
		if got.PinnedCert != "" || len(s.Approvals("p1")) != 0 {
			t.Fatalf("a failed commit left part of the change: %+v %+v", got, s.Approvals("p1"))
		}
	}
}

func TestDeleteProfileIsOneWrite(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	profile := testProfile("p1")
	store.Commit(Change{Profile: &profile, Approvals: []Approval{testApproval("p1", "d1", 1, "g")}})
	store.failNextWrite = errors.New("disk full")

	if _, err := store.DeleteProfile("p1"); err == nil {
		t.Fatal("the failed write must be reported")
	}

	reopened := openStore(t, dir)
	if _, ok := reopened.Profile("p1"); !ok || len(reopened.Approvals("p1")) != 1 {
		t.Fatal("a failed delete must leave profile and approvals together")
	}
	removed, err := store.DeleteProfile("p1")
	if err != nil || len(removed) != 1 {
		t.Fatalf("delete: %v %v", err, removed)
	}
	reopened = openStore(t, dir)
	if _, ok := reopened.Profile("p1"); ok || len(reopened.Approvals("p1")) != 0 {
		t.Fatal("profile and approvals must go together")
	}
}

// Finding 11: an incomplete last log line is moved aside and reported, not fatal.
func TestTornLastLogLineIsKeptAside(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	if err := store.AppendLog(LogEntry{Profile: "p", DB: "d", Action: ActionApprove, Revision: 1}); err != nil {
		t.Fatal(err)
	}
	file, _ := os.OpenFile(filepath.Join(dir, logFile), os.O_APPEND|os.O_WRONLY, 0o600)
	file.WriteString(`{"profile":"p","db":"d","act`)
	file.Close()

	reopened, err := Open(dir)

	if err != nil {
		t.Fatalf("a torn last line must not stop the store: %v", err)
	}
	if w := reopened.Warnings(); len(w) != 1 || !strings.Contains(w[0], "incomplete line") {
		t.Fatalf("the torn line must be reported: %v", w)
	}
	log, err := reopened.Log()
	if err != nil || len(log) != 1 {
		t.Fatalf("the complete entries stay: %v %+v", err, log)
	}
	aside, _ := filepath.Glob(filepath.Join(dir, tornPrefix+"*"))
	if len(aside) != 1 {
		t.Fatal("the torn line must be kept in a file of its own")
	}
	if b, _ := os.ReadFile(aside[0]); string(b) != `{"profile":"p","db":"d","act` {
		t.Fatalf("aside content: %q", b)
	}
}

// An append that fails half way leaves a piece of a line. The next append must
// not be joined to it: the store could then not be opened any more.
func TestAppendAfterATornLineKeepsTheLogReadable(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	file, _ := os.OpenFile(filepath.Join(dir, logFile), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	file.WriteString(`{"profile":"p","db":"d","act`)
	file.Close()

	if err := store.AppendLog(LogEntry{Profile: "p", DB: "d", Action: ActionApprove, Revision: 1}); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if log, err := reopened.Log(); err != nil || len(log) != 1 {
		t.Errorf("log %+v, error %v", log, err)
	}
}

func TestDamagedMiddleLogLineIsAnError(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, logFile), []byte("{bad}\n{\"action\":\"approve\"}\n"), 0o600)

	_, err := Open(dir)

	var corrupt *CorruptError
	if !errors.As(err, &corrupt) {
		t.Fatalf("want CorruptError, got %v", err)
	}
}

// Finding 38: data after a valid document is corruption.
func TestTrailingDataIsCorrupt(t *testing.T) {
	for _, content := range []string{
		`{"version":1,"profiles":[],"approvals":[]}}`,
		`{"version":1,"profiles":[],"approvals":[]} {"version":1}`,
	} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, stateFile), []byte(content), 0o600)
		var corrupt *CorruptError
		if _, err := Open(dir); !errors.As(err, &corrupt) {
			t.Errorf("%q: want CorruptError, got %v", content, err)
		}
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, logFile), []byte(`{"action":"approve"} {"action":"approve"}`+"\n"), 0o600)
	var corrupt *CorruptError
	if _, err := Open(dir); !errors.As(err, &corrupt) {
		t.Errorf("two values on one log line: want CorruptError, got %v", err)
	}
}

func TestCorruptFilesAreVisibleErrors(t *testing.T) {
	for _, content := range []string{"", "{not json", `{"version":99}`, `{"version":1,"profiles":[{"id":""}]}`} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, stateFile), []byte(content), 0o600)
		var corrupt *CorruptError
		if _, err := Open(dir); !errors.As(err, &corrupt) {
			t.Fatalf("%q: want CorruptError, got %v", content, err)
		}
	}
}

// Finding 41: corruption reports never quote the file's text.
func TestCorruptErrorDoesNotQuoteContent(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, stateFile), []byte(`{"version":1,"profiles":[{"id":"Server=x;Password=Planted-77"`), 0o600)

	_, err := Open(dir)

	if err == nil || strings.Contains(err.Error(), "Planted-77") {
		t.Fatalf("the error must not quote the file: %v", err)
	}
}

// Finding 39: approvals are validated completely, on load and on write.
func TestApprovalsValidatedOnWriteAndLoad(t *testing.T) {
	store := openStore(t, t.TempDir())
	profile := testProfile("p1")
	store.PutProfile(profile)
	bad := []Approval{
		testApproval("nobody", "d1", 1, "g"),
		func() Approval {
			approval := testApproval("p1", "d1", 1, "g")
			approval.Evidence.CreateDate = ""
			return approval
		}(),
		func() Approval { approval := testApproval("p1", "d1", 1, ""); return approval }(),
		func() Approval {
			approval := testApproval("p1", "d1", 1, "g")
			approval.Environment = "prod"
			return approval
		}(),
		func() Approval {
			approval := testApproval("p1", "d1", 1, "g")
			approval.Principal = ""
			return approval
		}(),
		testApproval("p1", "d1", 2, "g"),
	}
	for i, approval := range bad {
		if err := store.Commit(Change{Approvals: []Approval{approval}}); err == nil {
			t.Errorf("case %d: an invalid approval was accepted", i)
		}
	}
	if err := store.Commit(Change{Approvals: []Approval{testApproval("p1", "d1", 1, "g"), testApproval("p1", "d1", 1, "g")}}); err == nil {
		t.Error("a database twice in one change was accepted")
	}
	if err := store.Commit(Change{Approvals: []Approval{testApproval("p1", "d1", 1, "g")}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Commit(Change{Approvals: []Approval{testApproval("p1", "d1", 3, "g")}}); err == nil {
		t.Error("a revision that skips one was accepted")
	}

	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, stateFile), []byte(`{"version":1,"profiles":[],"approvals":[{"profile":"p","db":"d","revision":1,"evidence":{"name":"","guid":null,"createDate":"","state":"","serverName":""},"environment":"dev","principal":"sa","approvedAt":"2026-01-01T00:00:00Z"}]}`), 0o600)
	var corrupt *CorruptError
	if _, err := Open(dir); !errors.As(err, &corrupt) {
		t.Fatalf("an invalid stored approval must be reported: %v", err)
	}
}

func TestNoPasswordStored(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	store.PutProfile(testProfile("p1"))
	store.AppendLog(LogEntry{Profile: "p1", Action: ActionPinCert, NewCertificate: "c0ffee"})
	filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if info == nil || info.IsDir() {
			return nil
		}
		b, _ := os.ReadFile(path)
		if strings.Contains(strings.ToLower(string(b)), "password") {
			t.Fatalf("%s contains a password field", path)
		}
		return nil
	})
}

func TestAtomicWriteLeavesNoTempFiles(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	for i := 0; i < 5; i++ {
		if err := store.PutProfile(testProfile("p")); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Fatalf("temporary file left behind: %s", e.Name())
		}
	}
}
