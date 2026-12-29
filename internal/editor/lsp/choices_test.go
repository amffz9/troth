package lsp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/editor/scope"
	m "troth/internal/model"
)

var archive = api.EditorTarget{Profile: "p1", Database: "a1"}

// menu calls troth/choices or troth/choose; a path that ends in "/" is a folder.
func (c *testClient) menu(method, choice string, paths ...string) ChoicesResult {
	c.t.Helper()
	var res ChoicesResult
	c.result(method, map[string]any{"paths": pathParams(paths), "choice": choice}, &res)
	return res
}

func pathParams(paths []string) []PathParam {
	var out []PathParam
	for _, p := range paths {
		out = append(out, PathParam{URI: strings.TrimSuffix(shopRoot+"/"+p, "/"), Folder: strings.HasSuffix(p, "/") || p == ""})
	}
	return out
}

func (r ChoicesResult) id(t *testing.T, database string) string {
	t.Helper()
	for _, c := range r.Choices {
		if c.Database == database {
			return c.ID
		}
	}
	t.Fatalf("%s is not offered: %+v", database, r.Choices)
	return ""
}

// The menu gives folders and files a database that is approved for the root;
// the nearest folder wins, and clearing goes back to what is above.
func TestChooseForFoldersAndFiles(t *testing.T) {
	ctx := context.Background()
	srv := newTestServer(t, shopStub(), false)
	c := boundClient(t, srv, billing, nil)
	if _, err := srv.SetEditorAlias(ctx, "local:/work/shop", "old", &archive); err != nil {
		t.Fatal(err)
	}
	deep, other := shopRoot+"/reports/a/b.sql", shopRoot+"/src/x.sql"
	deepAt := c.openAt(deep, "sql", "SELECT o.<|> FROM dbo.Orders o", 1, UTF16)
	otherAt := c.openAt(other, "sql", "SELECT o.<|> FROM dbo.Orders o", 1, UTF16)

	menu := c.menu("troth/choices", "", "reports/")
	if menu.State != StateBound || len(menu.Choices) != 2 || !menu.Choices[0].Default || !slices.Equal(menu.Choices[1].Aliases, []string{"old"}) {
		t.Fatalf("menu: %+v", menu)
	}
	if p := menu.Paths[0]; p.Own != "" || p.Applies != "Local SQL / Billing" || p.From != "the default approved in Troth" {
		t.Fatalf("before a choice: %+v", p)
	}
	menu = c.menu("troth/choose", menu.id(t, "Archive"), "reports/")
	if p := menu.Paths[0]; p.Own != menu.id(t, "Archive") || p.Applies != "Local SQL / Archive" || p.From != "its own choice" || p.Without != "Local SQL / Billing" {
		t.Fatalf("after a choice: %+v", p)
	}
	if got := labels(c.complete(deep, deepAt)); !slices.Contains(got, "ArchiveId") {
		t.Fatalf("below the folder: %v", got)
	}
	if got := labels(c.complete(other, otherAt)); !slices.Contains(got, "CustomerId") {
		t.Fatalf("beside the folder: %v", got)
	}
	// The nearer folder wins, and the file says where its database comes from.
	c.menu("troth/choose", menu.id(t, "Billing"), "reports/a/")
	if got := labels(c.complete(deep, deepAt)); !slices.Contains(got, "CustomerId") {
		t.Fatalf("nearest folder: %v", got)
	}
	if p := c.menu("troth/choices", "", "reports/a/b.sql").Paths[0]; p.From != "the folder reports/a" {
		t.Fatalf("a file below: %+v", p)
	}
	var ex ExplainResult
	c.result("troth/explainTarget", map[string]any{"textDocument": TextDocumentIdentifier{URI: deep}}, &ex)
	if len(ex.Candidates) != 3 || ex.Candidates[0].Pattern != "reports/a" || ex.Candidates[1].Target == nil || ex.Candidates[1].Target.DatabaseName != "Archive" {
		t.Fatalf("explanation: %+v", ex.Candidates)
	}
	c.menu("troth/choose", "", "reports/a/", "reports/")
	if g := srv.EditorGrants(ctx)[0]; len(g.Folders) != 0 {
		t.Fatalf("after clearing: %+v", g)
	}
	// The root itself takes a choice that stands in for the default.
	menu = c.menu("troth/choose", menu.id(t, "Archive"), "")
	if p := menu.Paths[0]; p.Path != "." || p.Applies != "Local SQL / Archive" || p.Without != "Local SQL / Billing" {
		t.Fatalf("the root: %+v", p)
	}
}

// A choice from the editor never widens what is approved, nor loses it.
func TestChooseStaysWithinWhatIsApproved(t *testing.T) {
	ctx := context.Background()
	srv := newTestServer(t, shopStub(), false)
	withArchive := api.EditorTarget{Profile: "p1", Database: "b1", Also: []m.DatabaseID{"a1"}}
	c := boundClient(t, srv, withArchive, nil)

	// A further database is not a target of its own.
	menu := c.menu("troth/choices", "", "x.sql")
	if len(menu.Choices) != 1 || !slices.Equal(menu.Choices[0].Also, []string{"Archive"}) {
		t.Fatalf("menu: %+v", menu)
	}
	for _, id := range []string{targetID(archive), targetID(billing), "nonsense"} {
		if e := c.fail("troth/choose", map[string]any{"paths": pathParams([]string{"x.sql"}), "choice": id}); e.Code != CodeRefused {
			t.Errorf("%s: %+v", id, e)
		}
	}
	// Files outside the editor's folders, and several folders at once, are refused.
	if e := c.fail("troth/choose", map[string]any{"paths": []PathParam{{URI: "file:///work/other/x.sql"}}}); e.Code != CodeRefused {
		t.Errorf("outside: %+v", e)
	}

	// The one file was approved for Archive in Troth. When it loses that, the
	// menu still offers it, until the user removes it in Troth.
	if _, err := srv.SetEditorPaths(ctx, "local:/work/shop", []api.EditorPath{{Path: "x.sql"}}, &archive); err != nil {
		t.Fatal(err)
	}
	menu = c.menu("troth/choose", "", "x.sql")
	menu.id(t, "Archive")
	if _, err := srv.SetEditorChoices(ctx, "local:/work/shop", nil); err != nil {
		t.Fatal(err)
	}
	if menu = c.menu("troth/choices", "", "x.sql"); len(menu.Choices) != 1 {
		t.Fatalf("after removing it: %+v", menu.Choices)
	}

	// While changed rules wait for review nothing is listed or changed.
	c.rules(shopRoot, strp("[[rule]]\npath = \"**\"\ntarget = \"x\"\n"))
	if menu = c.menu("troth/choices", "", "x.sql"); menu.State != StateSuspended || len(menu.Choices) != 0 {
		t.Fatalf("while suspended: %+v", menu)
	}
	if e := c.fail("troth/choose", map[string]any{"paths": pathParams([]string{"x.sql"})}); e.Code != CodeRefused {
		t.Errorf("while suspended: %+v", e)
	}
}

// Several paths are asked for, approved and dismissed as one.
func TestRequestBindingForSeveralPaths(t *testing.T) {
	ctx := context.Background()
	srv := newTestServer(t, shopStub(), false)
	c := boundClient(t, srv, billing, nil)
	var res bindingResult
	c.result("troth/requestBinding", map[string]any{"paths": pathParams([]string{"b.sql", "reports/", "b.sql"})}, &res)
	requests := srv.EditorRequests(ctx)
	want := []api.EditorPath{{Path: "reports", Folder: true}, {Path: "b.sql"}}
	if len(requests) != 1 || !slices.Equal(requests[0].Paths, want) || res.Reason != "Choose a database for 2 files and folders in Troth." {
		t.Fatalf("%+v %+v", res, requests)
	}
	grant, err := srv.ApproveEditorRequest(ctx, requests[0].ID, archive, nil)
	if err != nil || grant.Folders["reports"].Database != "a1" || grant.Overrides["b.sql"].Database != "a1" || grant.Target.Database != "b1" {
		t.Fatalf("%+v %v", grant, err)
	}
}

// A personal choice is offered as a rule for the team; nothing changes by it.
func TestShareRule(t *testing.T) {
	c := boundClient(t, newTestServer(t, shopStub(), false), billing, nil)
	old := "[[rule]]\npath = \"src/**\"\ntarget = \"main\"\n"
	var got ShareRuleResult
	reports := PathParam{URI: shopRoot + "/reports", Folder: true}
	c.result("troth/shareRule", shareRuleParams{Path: reports, Alias: "archive", Text: &old}, &got)
	if want := old + "\n[[rule]]\npath = \"reports/**\"\ntarget = \"archive\"\n"; got.Text != want {
		t.Fatalf("%q", got.Text)
	}
	if e := c.fail("troth/shareRule", shareRuleParams{Path: PathParam{URI: "file:///c:/elsewhere/a.sql"}, Alias: "archive"}); e.Code != CodeRefused {
		t.Fatalf("outside: %+v", e)
	}
	if state := c.menu("troth/choices", "", "reports/").State; state != StateBound {
		t.Fatalf("after it: %s", state)
	}
}

// The settings mark choices whose file or folder is gone, and say when they
// could not look. No choice is taken away by it.
func TestMissingEditorPaths(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "reports"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.sql"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	srv := newTestServer(t, shopStub(), false)
	approve := func(root string) string {
		t.Helper()
		id, err := srv.Ask(root, "PhpStorm")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := srv.ApproveEditorRequest(ctx, id, billing, nil); err != nil {
			t.Fatal(err)
		}
		paths := []api.EditorPath{{Path: "reports", Folder: true}, {Path: "old/x", Folder: true}, {Path: "a.sql"}, {Path: "b.sql"}, {Path: ".", Folder: true}}
		if _, err := srv.SetEditorPaths(ctx, root, paths, &archive); err != nil {
			t.Fatal(err)
		}
		return root
	}
	id, _ := scope.FromWindowsPath(filepath.ToSlash(dir))
	root := approve(id.String())
	got, err := srv.MissingEditorPaths(ctx, root)
	if want := []api.EditorPath{{Path: "b.sql"}, {Path: "old/x", Folder: true}}; err != nil || got.Unchecked != "" || !slices.Equal(got.Paths, want) {
		t.Fatalf("%+v %v", got, err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if got, _ := srv.MissingEditorPaths(ctx, root); got.Unchecked != whyRootAway || len(got.Paths) != 0 {
		t.Fatalf("without the folder: %+v", got)
	}
	// A distribution that no editor uses is not started to look.
	if got, _ := srv.MissingEditorPaths(ctx, approve("wsl://Ubuntu/home/me/shop")); got.Unchecked != whyNotStarted {
		t.Fatalf("in WSL: %+v", got)
	}
	if g := srv.grantFor(root); len(g.folders) != 3 || len(g.overrides) != 2 {
		t.Fatalf("choices were taken away: %+v", g)
	}
}

// The settings show which editors have an approved folder open.
func TestGrantsSayWhoIsConnected(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	c := boundClient(t, srv, billing, nil)
	if g := srv.EditorGrants(context.Background())[0]; !slices.Equal(g.Connected, []string{"PhpStorm"}) {
		t.Fatalf("connected: %v", g.Connected)
	}
	told := make(chan struct{}, 8)
	defer srv.SubscribeEditors(func(api.EditorEvent) { told <- struct{}{} })()
	c.notify("exit", nil)
	select {
	case <-told:
	case <-time.After(5 * time.Second):
		t.Fatal("the window was not told that the editor left")
	}
	if g := srv.EditorGrants(context.Background())[0]; len(g.Connected) != 0 {
		t.Fatalf("after it left: %v", g.Connected)
	}
}

// The grants file stays one an older Troth can read until a folder choice is
// made; then the old one is kept beside it.
func TestGrantsFileVersions(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	start := func() *Server {
		srv, err := NewServer(Config{Catalogs: shopStub(), Dir: dir})
		if err != nil {
			t.Fatal(err)
		}
		return srv
	}
	version := func(name string) int {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return 0
		}
		var doc grantsDocument
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		return doc.Version
	}
	srv := start()
	id, err := srv.Ask("local:/work/shop", "Zed")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.ApproveEditorRequest(ctx, id, billing, nil); err != nil {
		t.Fatal(err)
	}
	if version(grantsFile) != 1 || version(grantsFileOne) != 0 {
		t.Fatalf("versions before: %d %d", version(grantsFile), version(grantsFileOne))
	}
	if _, err := srv.SetEditorPaths(ctx, "local:/work/shop", []api.EditorPath{{Path: "reports", Folder: true}}, &archive); err != nil {
		t.Fatal(err)
	}
	if version(grantsFile) != 2 || version(grantsFileOne) != 1 {
		t.Fatalf("versions after: %d %d", version(grantsFile), version(grantsFileOne))
	}
	srv.Close()
	srv = start()
	defer srv.Close()
	if g := srv.EditorGrants(ctx); len(g) != 1 || g[0].Folders["reports"].Database != "a1" {
		t.Fatalf("read again: %+v", g)
	}
}

// If writing fails, no path has changed.
func TestChooseAllOrNone(t *testing.T) {
	dir := t.TempDir()
	stub := shopStub()
	srv, err := NewServer(Config{Catalogs: stub, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	id, _ := srv.Ask("local:/work/shop", "Zed")
	if _, err := srv.ApproveEditorRequest(context.Background(), id, billing, nil); err != nil {
		t.Fatal(err)
	}
	srv.cfg.Dir = filepath.Join(dir, "gone")
	paths := []api.EditorPath{{Path: "a.sql"}, {Path: "b", Folder: true}}
	if _, err := srv.SetEditorPaths(context.Background(), "local:/work/shop", paths, &archive); err == nil {
		t.Fatal("a write into a missing folder worked")
	}
	if g := srv.EditorGrants(context.Background())[0]; len(g.Overrides)+len(g.Folders) != 0 {
		t.Fatalf("changed all the same: %+v", g)
	}
}

// fail makes a request that must be refused, and returns the error.
func (c *testClient) fail(method string, params any) ResponseError {
	c.t.Helper()
	msg := c.call(method, params)
	if msg.Error == nil {
		c.t.Fatalf("%s was not refused: %s", method, msg.Result)
	}
	return *msg.Error
}
