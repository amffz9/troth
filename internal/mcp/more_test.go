package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"troth/internal/api"
	"troth/internal/fakecore"
	m "troth/internal/model"
)

// unconfirmed says that Billing's identity is in question.
type unconfirmed struct {
	Structure
	on atomic.Bool
}

func (u *unconfirmed) MCPDatabases() []api.MCPHeld {
	helds := u.Structure.MCPDatabases()
	if u.on.Load() {
		for i, h := range helds {
			if h.Database == billing.Database {
				helds[i].Known, helds[i].Problem = false, "Different database. Nothing is read from it until you accept it."
			}
		}
	}
	return helds
}

// counting is the demo with every call that reads or connects counted.
type counting struct {
	*fakecore.Fake
	reads atomic.Int64
}

func (c *counting) LoadNames(ctx context.Context, id m.ProfileID, db m.DatabaseID) (api.NamesView, error) {
	c.reads.Add(1)
	return c.Fake.LoadNames(ctx, id, db)
}

func (c *counting) OpenObject(ctx context.Context, id m.ProfileID, key m.ObjectKey) (api.ObjectView, error) {
	c.reads.Add(1)
	return c.Fake.OpenObject(ctx, id, key)
}

func (c *counting) Source(ctx context.Context, id m.ProfileID, key m.ObjectKey) (api.SourceView, error) {
	c.reads.Add(1)
	return c.Fake.Source(ctx, id, key)
}

func (c *counting) Connect(ctx context.Context, id m.ProfileID, password string) (api.ConnectionView, error) {
	c.reads.Add(1)
	return c.Fake.Connect(ctx, id, password)
}

func (c *counting) RefreshServer(ctx context.Context, id m.ProfileID) (api.ConnectionView, error) {
	c.reads.Add(1)
	return c.Fake.RefreshServer(ctx, id)
}

func (c *counting) FocusGained(ctx context.Context) {
	c.reads.Add(1)
	c.Fake.FocusGained(ctx)
}

func (c *counting) Verify(ctx context.Context, id m.ProfileID, db m.DatabaseID) (api.VerifyView, error) {
	c.reads.Add(1)
	return c.Fake.Verify(ctx, id, db)
}

// snapshot is everything the demo shows of its connections and names.
func snapshot(t *testing.T, f *fakecore.Fake) string {
	t.Helper()
	ctx := t.Context()
	views := f.Connections(ctx)
	var names []api.NamesView
	for _, conn := range views {
		for _, db := range conn.Databases {
			view, err := f.Names(ctx, conn.Profile.ID, db.ID)
			if err != nil {
				t.Fatal(err)
			}
			names = append(names, view)
		}
	}
	data, err := json.Marshal([]any{views, names})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestPermissionsFile(t *testing.T) {
	dir := t.TempDir()
	f := newFake(t)
	h := NewHub(Config{Structure: f, Dir: dir})
	ctx := t.Context()
	if _, err := h.SetMCPEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, err := h.ApproveMCPDatabase(ctx, billing.Profile, billing.Database); err != nil {
		t.Fatal(err)
	}
	h.Close()
	path := filepath.Join(dir, permissionsFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil || doc["version"] != 1.0 || doc["enabled"] != true || len(doc["databases"].([]any)) != 1 {
		t.Fatalf("file: %s", data)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("mode: %v %v", info.Mode(), err)
		}
	}
	matches, _ := filepath.Glob(filepath.Join(dir, ".tmp-*"))
	if len(matches) != 0 {
		t.Fatalf("temporary files left: %v", matches)
	}

	// Read again at the next start.
	h = NewHub(Config{Structure: f, Dir: dir})
	state := h.MCPState(ctx)
	if !state.Enabled || len(state.Databases) != 1 || !state.Databases[0].Shared || state.Databases[0].Name != "Billing" {
		t.Fatalf("after restart: %+v", state)
	}
	if _, err := h.RevokeMCPDatabase(ctx, billing.Profile, billing.Database); err != nil {
		t.Fatal(err)
	}
	h.Close()
	h = NewHub(Config{Structure: f, Dir: dir})
	if state := h.MCPState(ctx); len(state.Databases) != 0 {
		t.Fatalf("revoked, yet approved: %+v", state)
	}
	h.Close()

	// A file this Troth cannot use: off, left alone, nothing can be changed.
	for _, bad := range []string{`{"version":2,"enabled":true,"databases":[]}`, `{"version":1,"enabled":true,"databases":[],"extra":1}`,
		`not json`, `{"version":1,"enabled":true,"databases":[{"profile":"p","database":"d","identity":""}]}`} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		h = NewHub(Config{Structure: f, Dir: dir})
		state := h.MCPState(ctx)
		if state.Enabled || state.Problem == "" {
			t.Fatalf("%s: %+v", bad, state)
		}
		if _, err := h.SetMCPEnabled(ctx, true); err == nil {
			t.Fatalf("%s: turned on", bad)
		}
		if _, err := h.ApproveMCPDatabase(ctx, billing.Profile, billing.Database); err == nil {
			t.Fatalf("%s: approved", bad)
		}
		if strings.Contains(state.Problem, "databases") {
			t.Fatalf("the problem quotes the file: %s", state.Problem)
		}
		h.Close()
		if now, _ := os.ReadFile(path); string(now) != bad {
			t.Fatal("the file was changed")
		}
	}
}

func TestHandlesAreStableAndOpaque(t *testing.T) {
	a, b := handle(billing), handle(reporting)
	if a == b || a != handle(ref{billing.Profile, billing.Database}) || strings.Contains(a, "billing") || !strings.HasPrefix(a, "db_") {
		t.Fatalf("handles: %s %s", a, b)
	}
}

func TestLineReader(t *testing.T) {
	in := "short\r\n" + strings.Repeat("y", 100) + "\nnext\nlast"
	r := newLineReader(strings.NewReader(in), 10)
	want := []struct {
		line string
		long bool
	}{{"short", false}, {"", true}, {"next", false}, {"last", false}}
	for _, w := range want {
		line, err := r.next()
		if w.long {
			if err != errTooLong {
				t.Fatalf("want too long, got %q %v", line, err)
			}
			continue
		}
		if err != nil || string(line) != w.line {
			t.Fatalf("got %q %v, want %q", line, err, w.line)
		}
	}
	if _, err := r.next(); err == nil {
		t.Fatal("no end")
	}
}

func TestHelloRefusals(t *testing.T) {
	f := newFake(t)
	h := NewHub(Config{Structure: f})
	defer h.Close()
	try := func(hello ClientHello) error {
		a, b := pipe()
		go HandleConn(b, h, "test")
		defer a.Close()
		_, err := clientHandshake(a, newLineReader(a, maxAnswerLine), hello)
		return err
	}
	good := ClientHello{Troth: linkMagic, Versions: linkVersions, Client: "x"}
	var refused *refusedError
	if err := try(good); !asRefused(err, &refused) || refused.code != "off" {
		t.Fatalf("off: %v", err)
	}
	if _, err := h.SetMCPEnabled(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if err := try(ClientHello{Troth: linkMagic, Versions: []int{99}}); !asRefused(err, &refused) || refused.code != "version" {
		t.Fatalf("version: %v", err)
	}
	if err := try(ClientHello{Troth: "editor-link", Versions: []int{1}}); err == nil {
		t.Fatal("an editor hello was taken")
	}
	if err := try(good); err != nil {
		t.Fatalf("good: %v", err)
	}
}

func pipe() (net.Conn, net.Conn) { return net.Pipe() }

func asRefused(err error, target **refusedError) bool { return errors.As(err, target) }
