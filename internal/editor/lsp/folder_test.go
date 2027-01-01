package lsp

import (
	"testing"

	"troth/internal/api"
	"troth/internal/editor/scope"
)

func (c *testClient) folderStatus(rootURI string) StatusResult {
	c.t.Helper()
	var st StatusResult
	c.result("troth/status", statusParams{RootURI: rootURI}, &st)
	return st
}

// An editor can show its folders with no file open: each has the state and
// the database that its files get.
func TestStatusOfAFolder(t *testing.T) {
	stub := shopStub()
	srv := newTestServer(t, stub, false)
	c := connectClient(t, srv, Origin{})
	c.initialize([]string{shopRoot}, nil)
	c.rules(shopRoot, nil)

	if st := c.folderStatus(shopRoot); st.State != StateUnbound || st.Action != "bind-folder" || st.RootLabel != "/work/shop" {
		t.Fatalf("before approval: %+v", st)
	}
	if len(srv.EditorRequests(t.Context())) != 0 {
		t.Fatal("showing a folder asked for its approval")
	}
	bind(t, srv, c, shopRoot, billing)
	st := c.folderStatus(shopRoot)
	if st.State != StateBound || st.Target == nil || st.Target.DatabaseName != "Billing" || st.Catalog == nil || st.Catalog.Freshness != "current" || st.File != "" {
		t.Fatalf("approved: %+v", st)
	}
	stub.change("b1", func(db *stubDB) { db.old = "The names in Billing may have changed." })
	if st := c.folderStatus(shopRoot); st.Catalog == nil || st.Catalog.Freshness != "stale" {
		t.Fatalf("with old names: %+v", st.Catalog)
	}
	stub.mu.Lock()
	stub.problem = "Local SQL is not connected."
	stub.mu.Unlock()
	if st := c.folderStatus(shopRoot); st.State != StateUnavailable || st.Target == nil || st.Target.DatabaseName != "Billing" {
		t.Fatalf("not connected: %+v", st)
	}
	if st := c.folderStatus("file:///work/other"); st.State != StateNoRoot {
		t.Fatalf("a folder the editor has not opened: %+v", st)
	}
}

// The choice for the whole folder counts; one for a part of it or for a
// file, and a rule, do not speak for the folder.
func TestStatusOfAFolderWithChoices(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	c := boundClient(t, srv, billing, nil)
	archive := api.EditorTarget{Profile: "p1", Database: "a1"}
	give := func(path string, folder bool) {
		t.Helper()
		if _, err := srv.SetEditorPaths(t.Context(), "local:/work/shop", []api.EditorPath{{Path: path, Folder: folder}}, &archive); err != nil {
			t.Fatal(err)
		}
	}
	give("reports", true)
	give("any", false)
	if st := c.folderStatus(shopRoot); st.Target == nil || st.Target.DatabaseName != "Billing" {
		t.Fatalf("with choices inside the folder: %+v", st.Target)
	}
	give(scope.WholeRoot, true)
	if st := c.folderStatus(shopRoot); st.Target == nil || st.Target.DatabaseName != "Archive" {
		t.Fatalf("with a choice for the whole folder: %+v", st.Target)
	}
	var why ExplainResult
	c.result("troth/explainTarget", statusParams{RootURI: shopRoot}, &why)
	if why.State != StateBound || len(why.Candidates) == 0 || !why.Candidates[0].Won || why.Candidates[0].Target.DatabaseName != "Archive" ||
		why.Rules == nil || !why.Rules.Missing || !why.Rules.Reviewed {
		t.Fatalf("explained: %+v, rules %+v", why, why.Rules)
	}
}

// Opening Troth for a folder brings its window forward and asks for no approval.
func TestOpenTrothForAFolder(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	c := connectClient(t, srv, Origin{})
	c.initialize([]string{shopRoot}, nil)
	open := func() bool {
		var answer map[string]bool
		c.result("troth/openInTroth", openParams{RootURI: shopRoot}, &answer)
		return answer["delivered"]
	}
	if open() {
		t.Error("delivered with no window there")
	}
	var shown []api.EditorOpen
	defer srv.OnEditorOpen(func(o api.EditorOpen) bool { shown = append(shown, o); return true })()
	if !open() || len(shown) != 1 || shown[0].Kind != api.EditorOpenRequest || shown[0].Root != "local:/work/shop" {
		t.Errorf("shown: %+v", shown)
	}
	if len(srv.EditorRequests(t.Context())) != 0 {
		t.Error("opening Troth asked for approval")
	}
}
