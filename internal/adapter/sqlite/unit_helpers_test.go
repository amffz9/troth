package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"troth/internal/model"
)

// newFile makes a database file in a test folder and runs each statement on
// it, one by one.
func newFile(t *testing.T, name string, statements ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	// An empty file is an empty database; SQLite writes the header with the
	// first change.
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	db := openRaw(t, path, "rw")
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("setting up %s: %v", statement, err)
		}
	}
	db.Close() // so that the file is free
	return path
}

// filepathFor is a path in a new test folder, where nothing is yet.
func filepathFor(t *testing.T, name string) string {
	return filepath.Join(t.TempDir(), name)
}

// openRaw opens a file through the driver alone, on one connection, for a
// test to change it or hold it. It is closed when the test ends.
func openRaw(t *testing.T, path, mode string, pragmas ...string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", fileDSN(path, mode, pragmas...))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func testOptions() Options {
	return Options{LockTimeout: 300 * time.Millisecond, QueryLockTimeout: 300 * time.Millisecond, CarefulLockTimeout: 200 * time.Millisecond, CallTimeout: 20 * time.Second}
}

func profileFor(path string) model.Profile {
	return model.Profile{ID: "p1", Engine: model.EngineSQLite, File: path}
}

// openConn opens the adapter's connection to a file.
func openConn(t *testing.T, path string) *conn {
	t.Helper()
	opened, err := New(testOptions()).Open(context.Background(), profileFor(path), "")
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	t.Cleanup(func() { opened.Close() })
	return opened.(*conn)
}

func refOf(c *conn) model.DatabaseRef {
	return model.DatabaseRef{Profile: "p1", ID: "db1", Name: c.name}
}

func testContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func names(t *testing.T, c *conn) model.NamesAndEdges {
	t.Helper()
	found, evidence, err := c.Names(testContext(t), refOf(c))
	if err != nil {
		t.Fatalf("names: %v", err)
	}
	if !evidence.PassesMatched || evidence.Method != model.ReadSnapshot || evidence.Stamp.Coverage != model.CoverageFull || evidence.Stamp.Evidence.CreateDate == "" || evidence.Stamp.Principal == "" {
		t.Fatalf("names evidence incomplete: %+v", evidence)
	}
	checkNamesShape(t, found)
	return found
}

func objectNamed(t *testing.T, found model.NamesAndEdges, name string) model.Object {
	t.Helper()
	for _, object := range found.Objects {
		if object.Name == name {
			return object
		}
	}
	t.Fatalf("no object %q in %v", name, objectNames(found))
	return model.Object{}
}

func objectNames(found model.NamesAndEdges) []string {
	var out []string
	for _, object := range found.Objects {
		out = append(out, string(object.Key.Class)+" "+object.Name)
	}
	return out
}

func detail(t *testing.T, c *conn, class model.Class, name string) model.ObjectDetail {
	t.Helper()
	got, _, err := c.Detail(testContext(t), refOf(c), model.ObjectKey{DB: "db1", Class: class, ID: name, Name: name})
	if err != nil {
		t.Fatalf("detail of %s: %v", name, err)
	}
	checkDetailShape(t, got)
	return got
}

func columnNamed(t *testing.T, d model.ObjectDetail, name string) model.Column {
	t.Helper()
	for _, column := range d.Columns {
		if column.Name == name {
			return column
		}
	}
	t.Fatalf("no column %q in %s", name, d.Object.Name)
	return model.Column{}
}

func indexNamed(t *testing.T, d model.ObjectDetail, name string) model.Index {
	t.Helper()
	for _, index := range d.Indexes {
		if index.Name == name {
			return index
		}
	}
	t.Fatalf("no index %q in %s: %+v", name, d.Object.Name, d.Indexes)
	return model.Index{}
}

func hasLine(lines []string, part string) bool {
	for _, line := range lines {
		if strings.Contains(line, part) {
			return true
		}
	}
	return false
}

func property(d model.ObjectDetail, name string) string {
	for _, p := range d.Properties {
		if p.Name == name {
			return p.Value
		}
	}
	return ""
}

// kindOf is the kind of a *model.Error, or "" for another error.
func kindOf(err error) model.ErrorKind {
	var modelErr *model.Error
	if errors.As(err, &modelErr) {
		return modelErr.Kind
	}
	return ""
}

func wantKind(t *testing.T, err error, kind model.ErrorKind) {
	t.Helper()
	if kindOf(err) != kind {
		t.Fatalf("want a %s error, got %v", kind, err)
	}
}

// recorder keeps what a query session hands over, as lines.
type recorder struct {
	mu     sync.Mutex
	events []string
	rows   int
	stopAt int // Row returns false after this many rows; 0 never
}

func (r *recorder) add(event string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event)
}

func (r *recorder) Columns(columns []model.QueryColumn) {
	var parts []string
	for _, column := range columns {
		part := strings.TrimSpace(column.Name + " " + column.Type)
		if column.Numeric {
			part += " #"
		}
		parts = append(parts, part)
	}
	r.add("columns " + strings.Join(parts, ", "))
}

func (r *recorder) Row(values []model.QueryValue) bool {
	var parts []string
	for _, value := range values {
		if value == nil {
			parts = append(parts, "NULL")
		} else {
			parts = append(parts, *value)
		}
	}
	r.mu.Lock()
	r.rows++
	rows := r.rows
	r.mu.Unlock()
	if rows <= 1000 {
		r.add("row " + strings.Join(parts, " | "))
	}
	return r.stopAt == 0 || rows < r.stopAt
}

func (r *recorder) Affected(rows int64) { r.add(fmt.Sprintf("affected %d", rows)) }

func (r *recorder) Database(name string) { r.add("database " + name) }

func (r *recorder) Message(message model.QueryMessage) {
	kind := "message"
	if message.Error {
		kind = "error"
	}
	r.add(fmt.Sprintf("%s line %d: %s", kind, message.Line, message.Text))
}

func (r *recorder) lines() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.events...)
}

// runWith runs a batch with its parameters.
func runWith(session model.QuerySession, ctx context.Context, batch model.QueryBatch, receive model.QueryReceiver) error {
	return session.(model.ParameterRunner).RunWith(ctx, batch, receive)
}

// checkNamesShape holds a names read to the rules the core checks it by
// (core/validate.go), but for the schema list: SQLite has no schemas, and
// every object's schema is "".
func checkNamesShape(t *testing.T, found model.NamesAndEdges) {
	t.Helper()
	objects := map[model.ObjectKey]model.Object{}
	for _, object := range found.Objects {
		if object.Key.DB != "db1" || object.Key.Class == "" || object.Key.ID == "" || object.Schema != "" {
			t.Fatalf("object key: %+v", object)
		}
		if _, repeated := objects[object.Key]; repeated {
			t.Fatalf("repeated key %+v", object.Key)
		}
		objects[object.Key] = object
	}
	for key := range found.Outlines {
		if _, ok := objects[key]; !ok {
			t.Fatalf("outline of an unlisted object %+v", key)
		}
	}
	edges := map[model.ObjectKey]bool{}
	for _, edge := range found.Edges {
		if edge.Key.DB != "db1" || edge.Key.Class != model.ClassConstraint || edge.Key.ID == "" || edges[edge.Key] {
			t.Fatalf("edge key: %+v", edge.Key)
		}
		edges[edge.Key] = true
		from, ok := objects[edge.From.Key]
		if !ok || edge.From.State != model.EndResolved || edge.From.ObjectID != from.Key.ID || edge.From.Name != from.Name || edge.Key.Parent != edge.From.ObjectID {
			t.Fatalf("edge from: %+v", edge)
		}
		switch edge.To.State {
		case model.EndResolved:
			to, ok := objects[edge.To.Key]
			if !ok || edge.To.ObjectID != to.Key.ID || edge.To.Name != to.Name {
				t.Fatalf("edge to: %+v", edge)
			}
		case model.EndMissing, model.EndUnknown:
			if edge.To.Key != (model.ObjectKey{}) {
				t.Fatalf("an unresolved end with a key: %+v", edge)
			}
		default:
			t.Fatalf("edge end state: %+v", edge)
		}
	}
}

// checkDetailShape holds a detail to the rules of core/validate.go.
func checkDetailShape(t *testing.T, d model.ObjectDetail) {
	t.Helper()
	key := d.Object.Key
	if key.DB != "db1" || key.ID == "" || d.NotShown == nil || d.Properties == nil {
		t.Fatalf("detail object: %+v", d.Object)
	}
	if (key.Class == model.ClassTable || key.Class == model.ClassView) && len(d.Columns) == 0 {
		t.Fatalf("%s has no columns", d.Object.Name)
	}
	child := func(k model.ObjectKey, class model.Class) {
		if k.DB != "db1" || k.Class != class || k.ID == "" || k.Parent != key.ID {
			t.Fatalf("child key %+v of %s", k, key.ID)
		}
	}
	keys := map[model.ObjectKey]bool{}
	seen := func(k model.ObjectKey) {
		if keys[k] {
			t.Fatalf("repeated child key %+v", k)
		}
		keys[k] = true
	}
	valid := func(def model.Definition) bool {
		return def.State == model.DefAbsent || def.State == model.DefPresent || def.State == model.DefHidden
	}
	columns, ordinals := map[string]bool{}, map[int]bool{}
	for _, column := range d.Columns {
		child(column.Key, model.ClassColumn)
		seen(column.Key)
		if column.Name == "" || column.Ordinal < 1 || columns[column.Name] || ordinals[column.Ordinal] || !valid(column.Default) || !valid(column.Computed) {
			t.Fatalf("column: %+v", column)
		}
		columns[column.Name], ordinals[column.Ordinal] = true, true
	}
	for _, index := range d.Indexes {
		child(index.Key, model.ClassIndex)
		seen(index.Key)
		if len(index.Parts) == 0 || !valid(index.Filter) {
			t.Fatalf("index: %+v", index)
		}
		named := map[string]bool{}
		for _, part := range index.Parts {
			switch part.Kind {
			case model.PartColumn:
				if !columns[part.Text] || named[part.Text] {
					t.Fatalf("index %s part %q", index.Name, part.Text)
				}
				named[part.Text] = true
			case model.PartExpression, model.PartNotAccessible:
			default:
				t.Fatalf("index %s part kind %q", index.Name, part.Kind)
			}
		}
	}
	for _, check := range d.Checks {
		child(check.Key, model.ClassConstraint)
		seen(check.Key)
		if !valid(check.Definition) {
			t.Fatalf("check: %+v", check)
		}
	}
	for _, trigger := range d.Triggers {
		child(trigger.Key, model.ClassTrigger)
		seen(trigger.Key)
	}
}
