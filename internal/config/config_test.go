package config

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	m "troth/internal/model"
)

func testProfile(profileID m.ProfileID) m.Profile {
	return m.Profile{ID: profileID, Label: "billing-dev", Colour: "blue", Glyph: "bB", Engine: "sqlserver", Host: "127.0.0.1", Port: 1433, TLSPolicy: m.TLSPinFirstUse, User: "sa"}
}

func testDatabase(profile m.ProfileID, db m.DatabaseID, revision int, guid string) KnownDatabase {
	g := guid
	return KnownDatabase{Profile: profile, DB: db, Revision: revision, Evidence: m.DatabaseEvidence{Name: "Billing", GUID: &g, CreateDate: "2026-12-01T00:00:00.000"},
		Access: m.AccessWritable, Principal: "sa", Since: time.Unix(100, 0).UTC()}
}

func openStore(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestNamedProfileVisibilityMigration(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	p := testProfile("named")
	p.OnlyLoadNamed = true
	for _, visible := range []bool{true, false} {
		p.ShowUnselected = visible
		if err := store.Commit(Change{Profile: &p}); err != nil {
			t.Fatal(err)
		}
		got, _ := openStore(t, dir).Profile(p.ID)
		if got.ShowUnselected != visible {
			t.Fatalf("visibility changed after restart: %+v", got)
		}
	}
	path := filepath.Join(dir, stateFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	legacy := regexp.MustCompile(`,\s*"showUnselected"\s*:\s*false`).ReplaceAllString(string(data), "")
	if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	got, _ := openStore(t, dir).Profile(p.ID)
	if !got.ShowUnselected || !got.OnlyLoadNamed {
		t.Fatalf("legacy profile lost visible databases: %+v", got)
	}
}

func TestProfilesAndDatabasesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	profile := testProfile("p1")
	if err := store.Commit(Change{Profile: &profile, Databases: []KnownDatabase{testDatabase("p1", "d1", 1, "6f1d")}}); err != nil {
		t.Fatal(err)
	}

	reopened := openStore(t, dir)

	if got, ok := reopened.Profile("p1"); !ok || got.Label != "billing-dev" {
		t.Fatalf("profile not kept: %+v", got)
	}
	databases := reopened.Databases("p1")
	if len(databases) != 1 || *databases[0].Evidence.GUID != "6f1d" || databases[0].Revision != 1 {
		t.Fatalf("database not kept: %+v", databases)
	}
}

// Finding 10: profile and databases commit together, or not at all.
func TestProfileAndDatabasesCommitTogether(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	profile := testProfile("p1")
	if err := store.PutProfile(profile); err != nil {
		t.Fatal(err)
	}
	profile.Principal = "sa"
	profile.PinnedCert = "c0ffee"
	store.failNextWrite = errors.New("disk full")

	err := store.Commit(Change{Profile: &profile, Databases: []KnownDatabase{testDatabase("p1", "d1", 1, "g")}})

	if err == nil {
		t.Fatal("the failed write must be reported")
	}
	for _, s := range []*Store{store, openStore(t, dir)} {
		got, _ := s.Profile("p1")
		if got.PinnedCert != "" || len(s.Databases("p1")) != 0 {
			t.Fatalf("a failed commit left part of the change: %+v %+v", got, s.Databases("p1"))
		}
	}
}

func TestDeleteProfileIsOneWrite(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	profile := testProfile("p1")
	store.Commit(Change{Profile: &profile, Databases: []KnownDatabase{testDatabase("p1", "d1", 1, "g")}})
	store.failNextWrite = errors.New("disk full")

	if _, err := store.DeleteProfile("p1"); err == nil {
		t.Fatal("the failed write must be reported")
	}

	reopened := openStore(t, dir)
	if _, ok := reopened.Profile("p1"); !ok || len(reopened.Databases("p1")) != 1 {
		t.Fatal("a failed delete must leave profile and databases together")
	}
	removed, err := store.DeleteProfile("p1")
	if err != nil || len(removed) != 1 {
		t.Fatalf("delete: %v %v", err, removed)
	}
	reopened = openStore(t, dir)
	if _, ok := reopened.Profile("p1"); ok || len(reopened.Databases("p1")) != 0 {
		t.Fatal("profile and databases must go together")
	}
}

// Finding 11: an incomplete last log line is moved aside and reported, not fatal.
func TestTornLastLogLineIsKeptAside(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	if err := store.AppendLog(LogEntry{Profile: "p", DB: "d", Action: ActionRemember, Revision: 1}); err != nil {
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

	if err := store.AppendLog(LogEntry{Profile: "p", DB: "d", Action: ActionRemember, Revision: 1}); err != nil {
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

// Finding 39: databases are validated completely, on load and on write.
func TestDatabasesValidatedOnWriteAndLoad(t *testing.T) {
	store := openStore(t, t.TempDir())
	profile := testProfile("p1")
	store.PutProfile(profile)
	bad := []KnownDatabase{
		testDatabase("nobody", "d1", 1, "g"),
		func() KnownDatabase {
			database := testDatabase("p1", "d1", 1, "g")
			database.Evidence.CreateDate = ""
			return database
		}(),
		func() KnownDatabase { database := testDatabase("p1", "d1", 1, ""); return database }(),
		func() KnownDatabase {
			database := testDatabase("p1", "d1", 1, "g")
			database.Access = "prod"
			return database
		}(),
		func() KnownDatabase {
			database := testDatabase("p1", "d1", 1, "g")
			database.Principal = ""
			return database
		}(),
		testDatabase("p1", "d1", 2, "g"),
	}
	for i, database := range bad {
		if err := store.Commit(Change{Databases: []KnownDatabase{database}}); err == nil {
			t.Errorf("case %d: an invalid database was accepted", i)
		}
	}
	if err := store.Commit(Change{Databases: []KnownDatabase{testDatabase("p1", "d1", 1, "g"), testDatabase("p1", "d1", 1, "g")}}); err == nil {
		t.Error("a database twice in one change was accepted")
	}
	if err := store.Commit(Change{Databases: []KnownDatabase{testDatabase("p1", "d1", 1, "g")}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Commit(Change{Databases: []KnownDatabase{testDatabase("p1", "d1", 3, "g")}}); err == nil {
		t.Error("a revision that skips one was accepted")
	}

	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, stateFile), []byte(`{"version":1,"profiles":[],"approvals":[{"profile":"p","db":"d","revision":1,"evidence":{"name":"","guid":null,"createDate":"","state":"","serverName":""},"environment":"dev","principal":"sa","approvedAt":"2026-01-01T00:00:00Z"}]}`), 0o600)
	var corrupt *CorruptError
	if _, err := Open(dir); !errors.As(err, &corrupt) {
		t.Fatalf("an invalid stored database must be reported: %v", err)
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
