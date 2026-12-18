package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"troth/internal/model"
)

func TestMissingFileIsNotCreated(t *testing.T) {
	path := filepathFor(t, "missing.db")
	_, err := New(testOptions()).Open(context.Background(), profileFor(path), "")
	wantKind(t, err, model.ErrUnreachable)
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("the file was created: %v", statErr)
	}

	// A file deleted after the connection opened is not made again either.
	path = newFile(t, "gone.db", "CREATE TABLE t(a)")
	c := openConn(t, path)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	_, _, err = c.Names(testContext(t), refOf(c))
	wantKind(t, err, model.ErrUnreachable)
	_, err = c.OpenQuery(testContext(t), refOf(c), model.QueryOptions{})
	wantKind(t, err, model.ErrUnreachable)
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("the file was created again: %v", statErr)
	}
}

func TestProfilesThatNameNoFile(t *testing.T) {
	folder := t.TempDir()
	for name, profile := range map[string]model.Profile{
		"relative": {Engine: model.EngineSQLite, File: "some.db"},
		"empty":    {Engine: model.EngineSQLite},
		"memory":   {Engine: model.EngineSQLite, File: ":memory:"},
		"engine":   {Engine: model.EngineSQLServer, File: filepath.Join(folder, "x.db")},
	} {
		_, err := New(testOptions()).Open(context.Background(), profile, "")
		if err == nil {
			t.Fatalf("%s: opened", name)
		}
	}
	_, err := New(testOptions()).Open(context.Background(), profileFor(folder), "")
	wantKind(t, err, model.ErrUnreachable)
}

func TestFileThatIsNotADatabase(t *testing.T) {
	path := filepathFor(t, "notes.db")
	if err := os.WriteFile(path, []byte(strings.Repeat("these are notes, not a database\n", 64)), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := New(testOptions()).Open(context.Background(), profileFor(path), "")
	wantKind(t, err, model.ErrEngineSilent)
	if !strings.Contains(err.Error(), "not a SQLite database") {
		t.Fatalf("message: %v", err)
	}
}

func TestEmptyFileIsAnEmptyDatabase(t *testing.T) {
	path := filepathFor(t, "empty.db")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	c := openConn(t, path)
	if found := names(t, c); len(found.Objects) != 0 {
		t.Fatalf("objects: %v", objectNames(found))
	}
}

func TestReadOnlyFile(t *testing.T) {
	path := newFile(t, "readonly.db", "CREATE TABLE t(a)", "INSERT INTO t VALUES (1)")
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(path, 0o644) })
	c := openConn(t, path)
	objectNamed(t, names(t, c), "t")

	session, err := c.OpenQuery(testContext(t), refOf(c), model.QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	rights, err := session.Rights(testContext(t))
	if err != nil || rights == nil || len(rights) != 0 {
		t.Fatalf("rights of a read-only file: %v %v", rights, err)
	}
	r := &recorder{}
	if err := runWith(session, testContext(t), model.QueryBatch{Text: "SELECT a FROM t; INSERT INTO t VALUES (2)"}, r); err != nil {
		t.Fatal(err)
	}
	if lines := r.lines(); len(lines) != 3 || !strings.HasPrefix(lines[2], "error") || !strings.Contains(lines[2], "readonly") {
		t.Fatalf("writing a read-only file: %v", lines)
	}
}

func TestRightsOfAWritableFile(t *testing.T) {
	c := openConn(t, newFile(t, "writable.db", "CREATE TABLE t(a)"))
	session, err := c.OpenQuery(testContext(t), refOf(c), model.QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	rights, err := session.Rights(testContext(t))
	if err != nil || len(rights) == 0 {
		t.Fatalf("rights: %v %v", rights, err)
	}
}

// holdFile opens the file on a connection of its own, as another program
// would, and runs statements there, keeping what they lock.
func holdFile(t *testing.T, path string, statements ...string) {
	t.Helper()
	db := openRaw(t, path, "rw", "busy_timeout(0)")
	session, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		session.ExecContext(context.Background(), "ROLLBACK")
		session.Close()
	})
	for _, statement := range statements {
		if _, err := session.ExecContext(context.Background(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

func TestWriterHoldingTheFile(t *testing.T) {
	for _, tc := range []struct {
		name    string
		journal string
		hold    []string
		blocked bool
	}{
		{"rollback journal, BEGIN EXCLUSIVE", "DELETE", []string{"BEGIN EXCLUSIVE", "INSERT INTO t VALUES (2)"}, true},
		{"rollback journal, BEGIN IMMEDIATE", "DELETE", []string{"BEGIN IMMEDIATE", "INSERT INTO t VALUES (2)"}, false},
		{"WAL, BEGIN EXCLUSIVE", "WAL", []string{"BEGIN EXCLUSIVE", "INSERT INTO t VALUES (2)"}, false},
		{"WAL, exclusive locking mode", "WAL", []string{"PRAGMA locking_mode = EXCLUSIVE", "BEGIN EXCLUSIVE", "INSERT INTO t VALUES (2)"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := newFile(t, "held.db", "PRAGMA journal_mode = "+tc.journal, "CREATE TABLE t(a)", "INSERT INTO t VALUES (1)")
			c := openConn(t, path)
			holdFile(t, path, tc.hold...)

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			started := time.Now()
			found, _, err := c.Names(ctx, refOf(c))
			elapsed := time.Since(started)
			if elapsed > 5*time.Second {
				t.Fatalf("the read took %v", elapsed)
			}
			if tc.blocked {
				wantKind(t, err, model.ErrLockTimeout)
				if elapsed < c.opts.LockTimeout/2 {
					t.Fatalf("gave up after %v, before the lock timeout", elapsed)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			objectNamed(t, found, "t")
		})
	}
}

func TestQueryWaitsForALockNoLongerThanItsTimeout(t *testing.T) {
	path := newFile(t, "busy.db", "CREATE TABLE t(a)")
	c := openConn(t, path)
	holdFile(t, path, "BEGIN EXCLUSIVE", "INSERT INTO t VALUES (2)")
	session, err := c.OpenQuery(testContext(t), refOf(c), model.QueryOptions{})
	if err == nil {
		defer session.Close()
		r := &recorder{}
		started := time.Now()
		err = runWith(session, testContext(t), model.QueryBatch{Text: "SELECT * FROM t"}, r)
		if err != nil || time.Since(started) > 5*time.Second {
			t.Fatalf("run: %v after %v", err, time.Since(started))
		}
		if lines := r.lines(); len(lines) != 1 || !strings.Contains(lines[0], "locked") {
			t.Fatalf("lines: %v", lines)
		}
		return
	}
	wantKind(t, err, model.ErrLockTimeout)
}

func TestSchemaChangeDuringARead(t *testing.T) {
	for _, journal := range []string{"DELETE", "WAL"} {
		t.Run(journal, func(t *testing.T) {
			path := newFile(t, "changing.db", "PRAGMA journal_mode = "+journal, "CREATE TABLE t(a)")
			c := openConn(t, path)
			writer := openRaw(t, path, "rw", "busy_timeout(0)")
			var changeErr error
			changed := false
			c.hook = func(point hookPoint) {
				if point == hookObjectRead && !changed {
					changed = true
					_, changeErr = writer.Exec("CREATE TABLE added(b); ALTER TABLE t ADD COLUMN c")
				}
			}
			found, _, err := c.Names(testContext(t), refOf(c))
			c.hook = nil
			if !changed {
				t.Fatal("the hook did not run")
			}
			if err == nil {
				// The read saw one state: the one before the change.
				for _, object := range found.Objects {
					if object.Name == "added" {
						t.Fatalf("a table made during the read was seen: %v", objectNames(found))
					}
				}
				if columns := found.Outlines[objectNamed(t, found, "t").Key].Columns; len(columns) != 1 {
					t.Fatalf("a column added during the read was seen: %+v", columns)
				}
			}
			if journal == "DELETE" && changeErr == nil {
				t.Fatal("a writer committed past the read's shared lock")
			}
			if journal == "WAL" && changeErr != nil {
				t.Fatalf("a WAL writer could not commit: %v", changeErr)
			}
			after := names(t, c)
			if journal == "WAL" {
				objectNamed(t, after, "added")
			}
		})
	}
}

func TestReplacedFileIsAnotherDatabase(t *testing.T) {
	path := newFile(t, "replaced.db", "CREATE TABLE t(a)")
	copyPath := newFile(t, "copy.db", "CREATE TABLE t(a)")
	c := openConn(t, path)
	before, err := c.Probe(testContext(t), refOf(c))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	after, err := c.Probe(testContext(t), refOf(c))
	if err != nil {
		t.Fatal(err)
	}
	if before.Evidence.CreateDate == after.Evidence.CreateDate {
		t.Skipf("this file system gave the new file the old one's identity (%s); nothing to tell apart", after.Evidence.CreateDate)
	}
	if before.Evidence.Name != after.Evidence.Name || !slices.Contains([]string{"ONLINE"}, after.Evidence.State) {
		t.Fatalf("evidence: %+v", after.Evidence)
	}
}
