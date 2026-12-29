package lsp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/editor/scope"
	m "troth/internal/model"
)

func TestPendingRequestsBoundedAndExpiring(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	srv, err := NewServer(Config{Catalogs: shopStub(), Now: func() time.Time { mu.Lock(); defer mu.Unlock(); return now }})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	rootN := func(i int) scope.RootIdentity {
		id, ok := scope.ParseRootIdentity(fmt.Sprintf("local:/work/p%d", i))
		if !ok {
			t.Fatal("root")
		}
		return id
	}
	first := srv.ask(rootN(0), "Zed", nil)
	if again := srv.ask(rootN(0), "Zed", nil); again != first {
		t.Fatal("a second ask for the same folder made a second request")
	}
	for i := 1; i <= maxRequests; i++ {
		srv.ask(rootN(i), "Zed", nil)
	}
	reqs := srv.EditorRequests(ctx)
	if len(reqs) != maxRequests || reqs[0].Root == "local:/work/p0" {
		t.Fatalf("not bounded: %d requests, first %s", len(reqs), reqs[0].Root)
	}
	if _, err := srv.ApproveEditorRequest(ctx, first, billing, nil); err == nil {
		t.Fatal("an evicted request was approved")
	}
	mu.Lock()
	now = now.Add(requestLife + time.Second)
	mu.Unlock()
	if reqs := srv.EditorRequests(ctx); len(reqs) != 0 {
		t.Fatalf("expired requests stayed: %d", len(reqs))
	}
	id := srv.ask(rootN(99), "Zed", nil)
	if err := srv.DismissEditorRequest(ctx, id); err != nil || len(srv.EditorRequests(ctx)) != 0 {
		t.Fatalf("dismiss: %v", err)
	}
	// A target Troth does not have is refused.
	id = srv.ask(rootN(98), "Zed", nil)
	if _, err := srv.ApproveEditorRequest(ctx, id, api.EditorTarget{Profile: "p1", Database: "nope"}, nil); err == nil {
		t.Fatal("approved for a database Troth does not have")
	}
}

// The databases of an approved folder change in place: what else is set of it
// stays, and its revision advances, so that answers worked out for the old
// database are dropped.
func TestSetEditorTarget(t *testing.T) {
	ctx := context.Background()
	const root = "local:/work/shop"
	srv := newTestServer(t, shopStub(), false)
	if _, err := srv.SetEditorTarget(ctx, root, billing); err == nil {
		t.Fatal("a folder that is not approved got a database")
	}
	id, _ := scope.ParseRootIdentity(root)
	if _, err := srv.ApproveEditorRequest(ctx, srv.ask(id, "Zed", nil), billing, nil); err != nil {
		t.Fatal(err)
	}
	before, err := srv.SetEditorAlias(ctx, root, "billing", &billing)
	if err != nil {
		t.Fatal(err)
	}
	after, err := srv.SetEditorTarget(ctx, root, api.EditorTarget{Profile: "p1", Database: "a1", Also: []m.DatabaseID{"b1"}})
	if err != nil {
		t.Fatal(err)
	}
	if after.Target.Database != "a1" || len(after.Target.Also) != 1 || after.Aliases["billing"].Database != "b1" ||
		!after.Approved.Equal(before.Approved) || after.Revision <= before.Revision {
		t.Fatalf("changed from %+v to %+v", before, after)
	}
	if _, err := srv.SetEditorTarget(ctx, root, api.EditorTarget{Profile: "p1", Database: "nope"}); err == nil {
		t.Fatal("changed to a database Troth does not have")
	}
}

// Grants are written beside state.json and read back by the next run; events
// tell the window; a damaged file turns the link off and is left alone.
func TestGrantsPersistAndNotify(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	srv, err := NewServer(Config{Catalogs: shopStub(), Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan api.EditorEvent, 10)
	cancel := srv.SubscribeEditors(func(e api.EditorEvent) { events <- e })
	root, _ := scope.ParseRootIdentity("local:/work/shop")
	id := srv.ask(root, "Zed", nil)
	if _, err := srv.ApproveEditorRequest(ctx, id, api.EditorTarget{Profile: "p1", Database: "b1", Also: []m.DatabaseID{"a1"}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.SetEditorAlias(ctx, "local:/work/shop", "billing", &billing); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.SetEditorAlias(ctx, "local:/work/shop", "../bad", &billing); err == nil {
		t.Fatal("a bad alias name was taken")
	}
	select {
	case e := <-events:
		if e.Root != "local:/work/shop" {
			t.Fatalf("event: %+v", e)
		}
	case <-time.After(time.Second):
		t.Fatal("no event")
	}
	cancel()
	srv.Close()
	info, err := os.Stat(filepath.Join(dir, grantsFile))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("grants file mode %v", info.Mode().Perm())
	}

	again, err := NewServer(Config{Catalogs: shopStub(), Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	g := again.EditorGrants(ctx)
	if len(g) != 1 || g[0].Target.Database != "b1" || len(g[0].Target.Also) != 1 || g[0].Aliases["billing"].Database != "b1" || g[0].Client != "Zed" {
		t.Fatalf("read back: %+v", g)
	}
	if err := again.RevokeEditorGrant(ctx, "local:/work/shop"); err != nil {
		t.Fatal(err)
	}
	again.Close()

	if err := os.WriteFile(filepath.Join(dir, grantsFile), []byte(`{"version": 7}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewServer(Config{Catalogs: shopStub(), Dir: dir}); err == nil {
		t.Fatal("a grants file of a newer version was used")
	}
	if data, _ := os.ReadFile(filepath.Join(dir, grantsFile)); string(data) != `{"version": 7}` {
		t.Fatal("the unreadable grants file was changed")
	}
}
