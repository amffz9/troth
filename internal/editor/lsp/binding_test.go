package lsp

import (
	"context"
	"slices"
	"testing"

	"troth/internal/api"
	"troth/internal/fakecore"
)

// troth/requestBinding with a document asks for that file alone. Approving it
// in an unapproved folder approves the folder with the same database, and the
// file keeps it as an override; in an approved folder only the file changes.
func TestRequestBindingForOneFile(t *testing.T) {
	ctx := context.Background()
	srv := newTestServer(t, shopStub(), false)
	c := connectClient(t, srv, Origin{})
	c.initialize([]string{shopRoot}, nil)
	c.rules(shopRoot, nil)
	uri := shopRoot + "/reports/daily.sql"
	pos := c.openAt(uri, "sql", "SELECT o.<|> FROM dbo.Orders o", 1, UTF16)

	var res bindingResult
	c.result("troth/requestBinding", map[string]any{"textDocument": TextDocumentIdentifier{URI: uri}}, &res)
	if res.State != StatePending || res.Request == "" {
		t.Fatalf("file request: %+v", res)
	}
	requests := srv.EditorRequests(ctx)
	if len(requests) != 1 || !slices.Equal(requests[0].Paths, []api.EditorPath{{Path: "reports/daily.sql"}}) || requests[0].Root != "local:/work/shop" {
		t.Fatalf("the request is not about the file: %+v", requests)
	}
	grant, err := srv.ApproveEditorRequest(ctx, api.EditorRequestID(res.Request), api.EditorTarget{Profile: "p1", Database: "a1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if grant.Target.Database != "a1" || grant.Overrides["reports/daily.sql"].Database != "a1" {
		t.Fatalf("grant after a file request: %+v", grant)
	}
	if got := labels(c.complete(uri, pos)); !slices.Contains(got, "ArchiveId") {
		t.Fatalf("names after approval: %v", got)
	}

	// In the approved folder, a second file asks for Billing; the folder
	// default stays Archive.
	other := shopRoot + "/billing/run.sql"
	otherPos := c.openAt(other, "sql", "SELECT o.<|> FROM dbo.Orders o", 1, UTF16)
	c.result("troth/requestBinding", map[string]any{"textDocument": TextDocumentIdentifier{URI: other}}, &res)
	if res.State != StatePending {
		t.Fatalf("file request in an approved folder: %+v", res)
	}
	grant, err = srv.ApproveEditorRequest(ctx, api.EditorRequestID(res.Request), billing, nil)
	if err != nil {
		t.Fatal(err)
	}
	if grant.Target.Database != "a1" || grant.Overrides["billing/run.sql"].Database != "b1" {
		t.Fatalf("grant after the second file: %+v", grant)
	}
	if got := labels(c.complete(other, otherPos)); !slices.Contains(got, "CustomerId") {
		t.Fatalf("names of the overridden file: %v", got)
	}

	// A folder request for an approved folder needs nothing.
	c.result("troth/requestBinding", map[string]any{"rootUri": shopRoot}, &res)
	if res.State != StateBound {
		t.Fatalf("folder request when approved: %+v", res)
	}
}

// troth/disconnectFolder ends the grant at once and drops waiting requests;
// it can name only the editor's own folders.
func TestDisconnectFolderFromEditor(t *testing.T) {
	ctx := context.Background()
	srv := newTestServer(t, shopStub(), false)
	c := boundClient(t, srv, billing, nil)
	uri := shopRoot + "/d.sql"
	pos := c.openAt(uri, "sql", "SELECT o.<|> FROM dbo.Orders o", 1, UTF16)
	if got := labels(c.complete(uri, pos)); !slices.Contains(got, "PlacedAt") {
		t.Fatalf("names before: %v", got)
	}
	var res bindingResult
	c.result("troth/disconnectFolder", map[string]any{"rootUri": "file:///work/other"}, &res)
	if res.State != StateNoRoot || len(srv.EditorGrants(ctx)) != 1 {
		t.Fatalf("another folder was disconnected: %+v", res)
	}
	c.result("troth/disconnectFolder", map[string]any{"textDocument": TextDocumentIdentifier{URI: uri}}, &res)
	if res.State != StateUnbound || res.Root != "local:/work/shop" {
		t.Fatalf("disconnect: %+v", res)
	}
	if len(srv.EditorGrants(ctx)) != 0 {
		t.Fatal("the grant is still there")
	}
	if got := labels(c.complete(uri, pos)); len(got) != 0 {
		t.Fatalf("names after disconnect: %v", got)
	}
	// The completion above asked again; disconnecting drops that request too.
	if len(srv.EditorRequests(ctx)) == 0 {
		t.Fatal("completion in an unbound folder made no request")
	}
	c.result("troth/disconnectFolder", map[string]any{"rootUri": shopRoot}, &res)
	if len(srv.EditorRequests(ctx)) != 0 || res.Reason != "Troth no longer gives names to this folder." {
		t.Fatalf("requests after disconnect: %+v %+v", srv.EditorRequests(ctx), res)
	}
	c.result("troth/disconnectFolder", map[string]any{"rootUri": shopRoot}, &res)
	if res.Reason != "This folder was not approved in Troth." {
		t.Fatalf("disconnect twice: %+v", res)
	}
}

// troth/explainTarget shows which rule would bind a file in a folder that is
// not approved yet, without targets.
func TestExplainTargetForUnboundFolder(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	c := connectClient(t, srv, Origin{})
	c.initialize([]string{shopRoot}, nil)
	c.rules(shopRoot, strp("[[rule]]\npath = \"src/**/*.php\"\ntarget = \"billing\"\n"))
	uri := shopRoot + "/src/Repo/A.php"
	c.open(uri, "php", "<?php $q = 'SELECT 1';", 1)
	var ex ExplainResult
	c.result("troth/explainTarget", map[string]any{"textDocument": TextDocumentIdentifier{URI: uri}}, &ex)
	if ex.State != StateUnbound || len(ex.Candidates) != 1 || ex.Candidates[0].Alias != "billing" || ex.Candidates[0].Line != 1 ||
		ex.Candidates[0].Target != nil || ex.Rules == nil || ex.Rules.Reviewed || ex.Rules.Fingerprint == "" {
		t.Fatalf("explanation of an unbound folder: %+v", ex)
	}
}

// The demo's editor link has a grant with an alias, an override and a rule
// file to review, a folder request and a file request.
func TestSeedDemo(t *testing.T) {
	ctx := context.Background()
	fake := fakecore.NewDemo()
	fake.Delay = 0
	t.Cleanup(func() { fake.Close() })
	demo, ok := fakecore.EditorDemoOf(fake)
	if !ok {
		t.Fatal("the demo has no editor connection")
	}
	srv := newTestServer(t, fake, true)
	if err := srv.SeedDemo(demo.Profile, demo.Billing, demo.Archive); err != nil {
		t.Fatal(err)
	}
	grants := srv.EditorGrants(ctx)
	if len(grants) != 1 || grants[0].RootLabel != `C:\work\billing-site` || grants[0].Aliases["billing"].Database != demo.Billing ||
		grants[0].Overrides["reports/old-orders.sql"].Database != demo.Archive || grants[0].Changed == nil ||
		!slices.Contains(grants[0].Changed.Paths, "archive/**") || !slices.Contains(grants[0].Changed.Aliases, "archive") {
		t.Fatalf("demo grant: %+v", grants)
	}
	requests := srv.EditorRequests(ctx)
	if len(requests) != 2 || requests[0].Client != "PhpStorm" || len(requests[0].Paths) != 0 || requests[1].Paths[0].Path != "monthly/totals.sql" {
		t.Fatalf("demo requests: %+v", requests)
	}
	// Seeding again, as a later start of the demo with the same grants file
	// would, adds nothing.
	if err := srv.SeedDemo(demo.Profile, demo.Billing, demo.Archive); err != nil || len(srv.EditorGrants(ctx)) != 1 || len(srv.EditorRequests(ctx)) != 2 {
		t.Fatalf("seeding twice: %v", err)
	}
}
