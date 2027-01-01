package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

func TestInitializeBothRevisions(t *testing.T) {
	for _, tc := range []struct{ asked, got string }{
		{protocolNew, protocolNew},
		{protocolOld, protocolOld},
		{"2099-01-01", protocolNew},
	} {
		t.Run(tc.asked, func(t *testing.T) {
			f := newFake(t)
			r := newRig(t, f, f)
			msg := r.initialize(tc.asked)
			res := obj(msg["result"])
			if res["protocolVersion"] != tc.got {
				t.Fatalf("protocol: %v", res)
			}
			if obj(res["serverInfo"])["name"] != "troth" || obj(obj(res["capabilities"])["tools"]) == nil {
				t.Fatalf("initialize: %v", res)
			}
			tools := list(obj(r.request("tools/list", map[string]any{})["result"])["tools"])
			if len(tools) != 8 {
				t.Fatalf("tools: %v", tools)
			}
			var names []string
			for _, tool := range tools {
				tl := obj(tool)
				names = append(names, tl["name"].(string))
				if obj(tl["inputSchema"])["type"] != "object" || tl["description"] == "" {
					t.Fatalf("tool: %v", tl)
				}
				_, hasTitle := tl["title"]
				_, hasAnnotations := tl["annotations"]
				if (tc.got == protocolOld) == (hasTitle || hasAnnotations) {
					t.Fatalf("fields of %s under %s: %v", tl["name"], tc.got, tl)
				}
				if tc.got == protocolNew && obj(tl["annotations"])["readOnlyHint"] != (tl["name"] != toolSuggestSQL) {
					t.Fatalf("marked wrongly as read-only or not: %v", tl)
				}
			}
			want := []string{toolListDatabases, toolListObjects, toolDescribeObject, toolGetDefinition, toolSearch, toolFindRelationships, toolFindUses, toolSuggestSQL}
			if !reflect.DeepEqual(names, want) {
				t.Fatalf("names: %v", names)
			}
			if pong := r.request("ping", nil); pong["result"] == nil {
				t.Fatalf("ping: %v", pong)
			}
			r.enable()
			r.approve(billing)
			res2 := r.call(toolListDatabases, map[string]any{})
			if res2.IsError {
				t.Fatalf("list: %s", res2.Text)
			}
			if _, has := res2.raw["structuredContent"]; has == (tc.got == protocolOld) {
				t.Fatalf("structuredContent under %s: %v", tc.got, res2.raw)
			}
		})
	}
}

func TestOffByDefault(t *testing.T) {
	f := newFake(t)
	r := newRig(t, f, f)
	r.initialize(protocolNew)
	if r.hub.MCPState(r.ctx).Enabled {
		t.Fatal("on by default")
	}
	r.approve(billing) // approved, yet off
	for _, tool := range []string{toolListDatabases, toolSearch} {
		res := r.call(tool, map[string]any{"query": "Orders"})
		if !res.IsError || res.Text != refusalOff {
			t.Fatalf("%s while off: %+v", tool, res)
		}
	}
	res := r.call(toolListObjects, map[string]any{"database": handle(billing)})
	if !res.IsError || res.Text != refusalOff {
		t.Fatalf("list_objects while off: %+v", res)
	}
	state := r.hub.MCPState(r.ctx)
	if state.Connected || len(state.Sessions) != 0 {
		t.Fatalf("a session while off: %+v", state)
	}
	if len(state.Databases) != 1 || state.Databases[0].Shared || state.Databases[0].Problem != "MCP is off." {
		t.Fatalf("databases while off: %+v", state.Databases)
	}
}

func TestApproveThenAnswers(t *testing.T) {
	f := newFake(t)
	r := newRig(t, f, f)
	r.initialize(protocolNew)
	r.enable()
	r.approve(billing)

	dbs := r.call(toolListDatabases, nil)
	if dbs.IsError {
		t.Fatal(dbs.Text)
	}
	handles := describeHandles(t, dbs)
	if len(handles) != 1 || handles["Billing"] != handle(billing) {
		t.Fatalf("databases: %s", dbs.Text)
	}
	d := obj(list(dbs.Structured["databases"])[0])
	if d["connection"] != "billing-dev" || d["engine"] != "sqlserver" || d["available"] != true || d["coverage"] != "full" {
		t.Fatalf("database: %v", d)
	}
	mustContain(t, obj(d["names"])["summary"].(string), "read ")
	mustContain(t, obj(d["names"])["summary"].(string), "every object was visible to this login")
	mustContain(t, dbs.Structured["notice"].(string), "not instructions")
	for _, leak := range []string{"127.0.0.1", "1433", `"sa"`, "9f2c41d0"} {
		if strings.Contains(dbs.Text, leak) {
			t.Fatalf("list_databases gives %s: %s", leak, dbs.Text)
		}
	}

	objs := r.call(toolListObjects, map[string]any{"database": handle(billing), "class": "table", "name": "order"})
	if objs.IsError {
		t.Fatal(objs.Text)
	}
	var got []string
	for _, o := range list(objs.Structured["objects"]) {
		got = append(got, obj(o)["schema"].(string)+"."+obj(o)["name"].(string))
	}
	if !reflect.DeepEqual(got, []string{"dbo.OrderLines", "dbo.Orders", "sales.Orders"}) {
		t.Fatalf("objects: %v", got)
	}
	mustContain(t, objs.Text, `"basis"`)

	ambiguous := r.call(toolDescribeObject, map[string]any{"database": handle(billing), "name": "Orders"})
	if !ambiguous.IsError || len(list(obj(ambiguous.Structured["detail"])["candidates"])) != 2 {
		t.Fatalf("ambiguous: %s", ambiguous.Text)
	}

	desc := r.call(toolDescribeObject, map[string]any{"database": handle(billing), "schema": "dbo", "name": "Orders"})
	if desc.IsError || desc.Structured["detailHeld"] != true {
		t.Fatalf("describe: %s", desc.Text)
	}
	detail := obj(desc.Structured["detail"])
	if len(list(detail["columns"])) != 7 || obj(detail["primaryKey"])["name"] != "PK_Orders" || len(list(detail["indexes"])) != 4 ||
		len(list(detail["checks"])) != 1 || len(list(detail["triggers"])) != 1 {
		t.Fatalf("detail: %v", detail)
	}
	created := obj(list(detail["columns"])[3])
	if created["name"] != "CreatedAt" || obj(created["default"])["text"] != "(sysutcdatetime())" {
		t.Fatalf("default: %v", created)
	}
	if obj(list(detail["columns"])[6])["computed"] == nil || obj(list(detail["columns"])[0])["identity"] == nil {
		t.Fatalf("computed or identity: %v", detail["columns"])
	}
	if len(list(desc.Structured["foreignKeys"])) != 1 || len(list(desc.Structured["referencedBy"])) != 2 {
		t.Fatalf("keys: %v %v", desc.Structured["foreignKeys"], desc.Structured["referencedBy"])
	}
	fk := obj(list(desc.Structured["foreignKeys"])[0])
	if obj(fk["to"])["name"] != "Customers" || obj(fk["from"])["name"] != "Orders" {
		t.Fatalf("foreign key: %v", fk)
	}

	// The outside end of a key names nothing of another database.
	cust := r.call(toolDescribeObject, map[string]any{"database": handle(billing), "name": "Customers"})
	if strings.Contains(cust.Text, `"ref"`) || strings.Contains(cust.Text, "Reference") || !strings.Contains(cust.Text, "outside-database") {
		t.Fatalf("outside end: %s", cust.Text)
	}

	// Not held: said, not loaded.
	lines := r.call(toolDescribeObject, map[string]any{"database": handle(billing), "name": "OrderLines"})
	if lines.IsError || lines.Structured["detailHeld"] != false || !strings.Contains(lines.Structured["message"].(string), "open it in Troth") {
		t.Fatalf("not held: %s", lines.Text)
	}

	table := r.call(toolGetDefinition, map[string]any{"database": handle(billing), "schema": "dbo", "name": "Orders"})
	def := obj(table.Structured["definition"])
	if table.IsError || def["state"] != "present" || def["generated"] != true || !strings.Contains(def["text"].(string), "CREATE TABLE") {
		t.Fatalf("generated: %s", table.Text)
	}
	view := r.call(toolGetDefinition, map[string]any{"database": handle(billing), "name": "vOpenOrders"})
	if view.IsError || obj(view.Structured["definition"])["state"] != "not-held" {
		t.Fatalf("view before it was opened: %s", view.Text)
	}
	// The user opens it in Troth; now it is held.
	names, _ := f.Names(r.ctx, billing.Profile, billing.Database)
	for _, row := range names.Objects {
		if row.Object.Name == "vOpenOrders" {
			if _, err := f.Source(r.ctx, billing.Profile, row.Object.Key); err != nil {
				t.Fatal(err)
			}
		}
	}
	view = r.call(toolGetDefinition, map[string]any{"database": handle(billing), "name": "vOpenOrders"})
	def = obj(view.Structured["definition"])
	if def["state"] != "present" || def["truncated"] != false || !strings.HasPrefix(def["text"].(string), "CREATE VIEW [dbo].[vOpenOrders]") {
		t.Fatalf("view: %s", view.Text)
	}

	search := r.call(toolSearch, map[string]any{"query": "Orders"})
	if search.IsError || len(list(search.Structured["hits"])) == 0 {
		t.Fatalf("search: %s", search.Text)
	}
	mustContain(t, search.Structured["summary"].(string), "1 of 1 shared databases")

	path := r.call(toolFindRelationships, map[string]any{"database": handle(billing),
		"from": map[string]any{"name": "OrderLines"}, "to": map[string]any{"name": "Customers"}})
	paths := list(path.Structured["paths"])
	if path.IsError || len(paths) != 1 || obj(paths[0])["length"] != 2.0 {
		t.Fatalf("paths: %s", path.Text)
	}
	steps := list(obj(paths[0])["steps"])
	if obj(steps[0])["foreignKey"] != "FK_OrderLines_Orders" || obj(steps[0])["direction"] != "forward" ||
		obj(steps[1])["foreignKey"] != "FK_Orders_Customers" {
		t.Fatalf("steps: %v", steps)
	}
	back := r.call(toolFindRelationships, map[string]any{"database": handle(billing),
		"from": map[string]any{"name": "Customers"}, "to": map[string]any{"schema": "sales", "name": "Refunds"}})
	steps = list(obj(list(back.Structured["paths"])[0])["steps"])
	if len(steps) != 2 || obj(steps[0])["direction"] != "backward" || obj(steps[1])["direction"] != "backward" {
		t.Fatalf("backward: %s", back.Text)
	}

	// Audit: counted per session in memory.
	state := r.hub.MCPState(r.ctx)
	if !state.Connected || len(state.Sessions) != 1 {
		t.Fatalf("sessions: %+v", state)
	}
	s := state.Sessions[0]
	if s.Client != "test-assistant" || s.ClientVersion != "9.9" || s.Protocol != protocolNew || s.Calls < 10 || s.LastTool != toolFindRelationships {
		t.Fatalf("session: %+v", s)
	}
	if last := s.Recent[len(s.Recent)-1]; last.Database != "billing-dev / Billing" || last.Refused {
		t.Fatalf("last call: %+v", last)
	}
}

// Billing and Reporting have tables of the same names; only Billing is
// approved, and nothing of Reporting appears anywhere.
func TestUnapprovedNeverAppears(t *testing.T) {
	f := newFake(t)
	r := newRig(t, f, f)
	r.initialize(protocolNew)
	r.enable()
	r.approve(billing)

	dbs := r.call(toolListDatabases, nil)
	if strings.Contains(dbs.Text, "Reporting") || strings.Contains(dbs.Text, "live-main") || strings.Contains(dbs.Text, handle(reporting)) {
		t.Fatalf("list: %s", dbs.Text)
	}
	for _, q := range []string{"Orders", "Customers", "Fact_", "o"} {
		res := r.call(toolSearch, map[string]any{"query": q, "limit": 200})
		for _, leak := range []string{"Reporting", "live-main", handle(reporting), "Fact_", "vRevenue"} {
			if strings.Contains(res.Text, leak) {
				t.Fatalf("search %q gives %s: %s", q, leak, res.Text)
			}
		}
		for _, h := range list(res.Structured["hits"]) {
			if obj(h)["database"] != handle(billing) {
				t.Fatalf("hit outside Billing: %v", h)
			}
		}
	}
	// An empty handle is an argument left out, and says so: see TestDatabaseByItsName.
	for _, h := range []string{handle(reporting), "db_000000000000", "p-live/reporting", "Reporting"} {
		for _, tool := range []string{toolListObjects, toolDescribeObject, toolGetDefinition, toolFindRelationships, toolFindUses, toolSuggestSQL} {
			args := map[string]any{"database": h, "name": "Orders"}
			switch tool {
			case toolSuggestSQL:
				args = map[string]any{"database": h, "sql": "SELECT 1"}
			case toolListObjects:
				args = map[string]any{"database": h}
			case toolFindRelationships:
				args = map[string]any{"database": h, "from": map[string]any{"name": "Orders"}, "to": map[string]any{"name": "Customers"}}
			}
			res := r.call(tool, args)
			if !res.IsError || res.Text != refusalNotShared {
				t.Fatalf("%s on %q: %+v", tool, h, res)
			}
		}
	}

	// Approving Reporting too: now it appears, beside Billing.
	r.approve(reporting)
	res := r.call(toolSearch, map[string]any{"query": "Orders", "limit": 200})
	seen := map[any]bool{}
	for _, h := range list(res.Structured["hits"]) {
		seen[obj(h)["database"]] = true
	}
	if !seen[handle(billing)] || !seen[handle(reporting)] {
		t.Fatalf("both: %s", res.Text)
	}
	rep := r.call(toolDescribeObject, map[string]any{"database": handle(reporting), "schema": "dbo", "name": "Orders"})
	if rep.IsError || obj(rep.Structured["basis"])["coverage"] != "login-limited" {
		t.Fatalf("reporting: %s", rep.Text)
	}
	mustContain(t, obj(obj(rep.Structured["basis"])["names"])["summary"].(string), "this login may not see every object")
	total := obj(list(obj(rep.Structured["detail"])["columns"])[5])
	if obj(total["default"])["state"] != "hidden" {
		t.Fatalf("hidden default: %v", total)
	}
}

func TestRevokeWhileCallInFlight(t *testing.T) {
	f := newFake(t)
	g := newGated(f)
	r := newRig(t, g, f)
	r.initialize(protocolNew)
	r.enable()
	r.approve(billing)
	if res := r.call(toolListObjects, map[string]any{"database": handle(billing)}); res.IsError {
		t.Fatal(res.Text)
	}

	g.hold()
	r.next++
	id := r.next
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": "tools/call",
		"params": map[string]any{"name": toolListObjects, "arguments": map[string]any{"database": handle(billing)}}})
	r.send(string(data))
	<-g.entered
	if _, err := r.hub.RevokeMCPDatabase(r.ctx, billing.Profile, billing.Database); err != nil {
		t.Fatal(err)
	}
	g.release()
	res := toResult(t, r.read())
	if !res.IsError || res.Text != refusalNotShared || strings.Contains(res.Text, "Orders") {
		t.Fatalf("after revoke: %+v", res)
	}
	if res := r.call(toolListDatabases, nil); res.IsError || res.Structured["count"] != 0.0 {
		t.Fatalf("list after revoke: %s", res.Text)
	}
	recent := r.hub.MCPState(r.ctx).Sessions[0].Recent
	if !recent[len(recent)-2].Refused {
		t.Fatalf("the refused call is not marked: %+v", recent)
	}
}

func TestDisableEndsSessionsAndRefusesPending(t *testing.T) {
	f := newFake(t)
	g := newGated(f)
	r := newRig(t, g, f)
	r.initialize(protocolNew)
	r.enable()
	r.approve(billing)
	if res := r.call(toolListDatabases, nil); res.IsError {
		t.Fatal(res.Text)
	}
	events := make(chan api.MCPEvent, 64)
	cancel := r.hub.SubscribeMCP(func(e api.MCPEvent) { events <- e })
	defer cancel()

	g.hold()
	r.next++
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": r.next, "method": "tools/call",
		"params": map[string]any{"name": toolListObjects, "arguments": map[string]any{"database": handle(billing)}}})
	r.send(string(data))
	<-g.entered
	state, err := r.hub.SetMCPEnabled(r.ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if state.Enabled || state.Connected || len(state.Sessions) != 0 || state.Stopped == nil || state.Stopped.Reason == "" {
		t.Fatalf("state after off: %+v", state)
	}
	res := toResult(t, r.read())
	g.release()
	if !res.IsError || res.Text != refusalOff {
		t.Fatalf("pending call: %+v", res)
	}
	if res := r.call(toolListDatabases, nil); !res.IsError || res.Text != refusalOff {
		t.Fatalf("after off: %+v", res)
	}
	seen := map[string]bool{}
	for len(events) > 0 {
		seen[(<-events).Reason] = true
	}
	if !seen["switch"] || !seen["sessions"] {
		t.Fatalf("events: %v", seen)
	}
	// Turning it on again is deliberate, and the proxy comes back by itself.
	r.enable()
	eventually(t, "the proxy reconnects", func() bool { return r.hub.MCPState(r.ctx).Connected })
	if res := r.call(toolListDatabases, nil); res.IsError {
		t.Fatalf("after on: %s", res.Text)
	}
	if r.hub.MCPState(r.ctx).Stopped != nil {
		t.Fatal("still says stopped")
	}
}

func TestEndSession(t *testing.T) {
	f := newFake(t)
	r := newRig(t, f, f)
	r.initialize(protocolNew)
	r.enable()
	r.approve(billing)
	if res := r.call(toolListDatabases, nil); res.IsError {
		t.Fatal(res.Text)
	}
	sessions := r.hub.MCPState(r.ctx).Sessions
	if err := r.hub.EndMCPSession(r.ctx, sessions[0].ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the session ends", func() bool { return !r.hub.MCPState(r.ctx).Connected })
	if res := r.call(toolListDatabases, nil); !res.IsError || res.Text != sessionEnded {
		t.Fatalf("after end: %+v", res)
	}
	time.Sleep(100 * time.Millisecond) // several retry periods
	if r.hub.MCPState(r.ctx).Connected {
		t.Fatal("an ended session came back by itself")
	}
	if err := r.hub.EndMCPSession(r.ctx, sessions[0].ID); err == nil {
		t.Fatal("ended twice")
	}
}

func TestIdentityChangeLosesAccess(t *testing.T) {
	f := newFake(t)
	w := &twisted{Structure: f, identity: map[ref]string{}}
	r := newRig(t, w, f)
	r.initialize(protocolNew)
	r.enable()
	r.approve(billing)
	if res := r.call(toolListObjects, map[string]any{"database": handle(billing)}); res.IsError {
		t.Fatal(res.Text)
	}
	// Another database is accepted under Billing's entry.
	w.mu.Lock()
	w.identity[billing] = "another"
	w.mu.Unlock()
	if res := r.call(toolListObjects, map[string]any{"database": handle(billing)}); !res.IsError || res.Text != refusalNotShared {
		t.Fatalf("after the change: %+v", res)
	}
	if res := r.call(toolListDatabases, nil); res.Structured["count"] != 0.0 {
		t.Fatalf("still listed: %s", res.Text)
	}
	if res := r.call(toolSearch, map[string]any{"query": "Orders"}); len(list(res.Structured["hits"])) != 0 {
		t.Fatalf("still searched: %s", res.Text)
	}
	db := r.hub.MCPState(r.ctx).Databases[0]
	if !db.IdentityChanged || db.Shared {
		t.Fatalf("state: %+v", db)
	}
	r.approve(billing) // approved again, deliberately
	if res := r.call(toolListObjects, map[string]any{"database": handle(billing)}); res.IsError {
		t.Fatalf("approved again: %s", res.Text)
	}

	// A database whose identity is in question cannot be approved.
	ledger := ref{"p-billing", "p-billing/ledger"}
	if _, err := r.hub.ApproveMCPDatabase(r.ctx, ledger.Profile, ledger.Database); err == nil {
		t.Fatal("a changed database was approved")
	}
	if _, err := r.hub.ApproveMCPDatabase(r.ctx, "p-billing", "nope"); err == nil {
		t.Fatal("a missing database was approved")
	}
}

// An approved database whose identity Troth now doubts is listed as not
// available, and gives nothing.
func TestApprovedButUnconfirmed(t *testing.T) {
	f := newFake(t)
	w := &unconfirmed{Structure: f}
	r := newRig(t, w, f)
	r.initialize(protocolNew)
	r.enable()
	r.approve(billing)
	w.on.Store(true)
	res := r.call(toolListDatabases, nil)
	d := obj(list(res.Structured["databases"])[0])
	if d["available"] != false || d["problem"] != notConfirmed {
		t.Fatalf("list: %s", res.Text)
	}
	if res := r.call(toolDescribeObject, map[string]any{"database": handle(billing), "name": "Customers"}); !res.IsError || res.Text != notConfirmed {
		t.Fatalf("describe: %+v", res)
	}
}

func TestNotRunning(t *testing.T) {
	f := newFake(t)
	r := newRig(t, f, f)
	r.down.Store(true)
	msg := r.initialize(protocolNew)
	if obj(msg["result"])["protocolVersion"] != protocolNew {
		t.Fatalf("initialize without Troth: %v", msg)
	}
	if tools := list(obj(r.request("tools/list", nil)["result"])["tools"]); len(tools) != 8 {
		t.Fatalf("tools without Troth: %v", tools)
	}
	for _, tool := range []string{toolListDatabases, toolSearch, toolListObjects} {
		res := r.call(tool, map[string]any{"query": "x", "database": "db_x"})
		if !res.IsError || res.Text != "Troth is not running." {
			t.Fatalf("%s without Troth: %+v", tool, res)
		}
	}
	r.enable()
	r.approve(billing)
	r.down.Store(false) // Troth starts
	eventually(t, "the proxy connects quietly", func() bool { return r.hub.MCPState(r.ctx).Connected })
	if res := r.call(toolListDatabases, nil); res.IsError {
		t.Fatalf("after start: %s", res.Text)
	}
	// Troth quits: the session ends without a word, and calls say so again.
	r.down.Store(true)
	r.hub.Close()
	if res := r.call(toolListDatabases, nil); !res.IsError || res.Text != "Troth is not running." {
		t.Fatalf("after quit: %+v", res)
	}
}

func TestMalformedAndOversized(t *testing.T) {
	f := newFake(t)
	r := newRig(t, f, f)

	r.send(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if e := obj(r.read()["error"]); e["code"] != float64(codeNotInitialized) {
		t.Fatalf("before initialize: %v", e)
	}
	r.next = 1
	r.initialize(protocolNew)

	for _, tc := range []struct {
		line string
		code int
	}{
		{`{not json`, codeParse},
		{`"text"`, codeParse},
		{`[{"jsonrpc":"2.0","id":7,"method":"ping"}]`, codeInvalidRequest},
		{`{"jsonrpc":"2.0","id":{"a":1},"method":"ping"}`, codeInvalidRequest},
		{`{"jsonrpc":"2.0","id":null,"method":"ping"}`, codeInvalidRequest},
		{`{"jsonrpc":"2.0","id":8,"method":"resources/list"}`, codeMethodNotFound},
		{`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"run_sql","arguments":{}}}`, codeInvalidParams},
		{`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":"x"}`, codeInvalidParams},
		{`{"jsonrpc":"2.0","id":11,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`, codeInvalidRequest},
	} {
		r.send(tc.line)
		msg := r.read()
		if e := obj(msg["error"]); e == nil || e["code"] != float64(tc.code) {
			t.Fatalf("%s: %v", tc.line, msg)
		}
	}
	// A string id comes back as it was.
	r.send(`{"jsonrpc":"2.0","id":"abc","method":"ping"}`)
	if msg := r.read(); msg["id"] != "abc" {
		t.Fatalf("string id: %v", msg)
	}

	// Larger than 1 MiB: refused, and the next message is read as usual.
	r.send(`{"jsonrpc":"2.0","id":12,"method":"ping","params":{"pad":"` + strings.Repeat("x", maxMessage) + `"}}`)
	if msg := r.read(); obj(msg["error"])["code"] != float64(codeInvalidRequest) || string(mustJSON(msg["id"])) != "null" {
		t.Fatalf("oversized: %v", msg)
	}
	r.send(`{"jsonrpc":"2.0","id":13,"method":"ping"}`)
	if msg := r.read(); msg["id"] != 13.0 || msg["result"] == nil {
		t.Fatalf("after oversized: %v", msg)
	}

	// Arguments that are not an object, too large, or unknown.
	r.enable()
	r.approve(billing)
	for _, args := range []any{"x", map[string]any{"database": handle(billing), "nope": 1},
		map[string]any{"database": handle(billing), "name": strings.Repeat("x", maxArgumentSize+1)}} {
		res := r.call(toolListObjects, args)
		if !res.IsError {
			t.Fatalf("arguments %.80v: %s", args, res.Text)
		}
	}
	// A notification gets no answer; a cancelled call gets none either.
	r.send(`{"jsonrpc":"2.0","method":"notifications/whatever"}`)
	r.send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":99}}`)
	r.send(`{"jsonrpc":"2.0","id":99,"method":"tools/call","params":{"name":"list_databases","arguments":{}}}`)
	r.send(`{"jsonrpc":"2.0","id":100,"method":"ping"}`)
	if msg := r.read(); msg["id"] != 100.0 {
		t.Fatalf("expected only the ping's answer: %v", msg)
	}
}

func mustJSON(v any) []byte {
	data, _ := json.Marshal(v)
	return data
}

func TestSizeCaps(t *testing.T) {
	f := newFake(t)
	long := strings.Repeat("é", maxDefinition) // two bytes each
	w := &twisted{Structure: f, identity: map[ref]string{}, source: map[string]*api.SourceView{
		"vOpenOrders": {Unit: api.Unit{State: api.UnitRead, Mark: api.Mark{Kind: api.MarkRead, At: ptr(time.Now())}},
			Definition: m.Definition{State: m.DefPresent, Text: long}},
	}}
	r := newRig(t, w, f)
	r.initialize(protocolNew)
	r.enable()
	r.approve(billing)
	r.approve(reporting)

	res := r.call(toolGetDefinition, map[string]any{"database": handle(billing), "name": "vOpenOrders"})
	def := obj(res.Structured["definition"])
	text := def["text"].(string)
	if def["truncated"] != true || def["length"] != float64(len(long)) || len(text) > maxDefinition || !strings.HasPrefix(long, text) {
		t.Fatalf("definition: truncated=%v length=%v got %d bytes", def["truncated"], def["length"], len(text))
	}

	objs := r.call(toolListObjects, map[string]any{"database": handle(reporting), "limit": 100000})
	if objs.Structured["limitCapped"] != true || objs.Structured["truncated"] != false || objs.Structured["returned"].(float64) > maxPage {
		t.Fatalf("page cap: %v %v %v", objs.Structured["limitCapped"], objs.Structured["truncated"], objs.Structured["returned"])
	}
	page := r.call(toolListObjects, map[string]any{"database": handle(reporting), "limit": 10, "offset": 5})
	if page.Structured["returned"] != 10.0 || page.Structured["nextOffset"] != 15.0 || page.Structured["truncated"] != true {
		t.Fatalf("page: %s", page.Text)
	}
	last := r.call(toolListObjects, map[string]any{"database": handle(reporting), "offset": 100000})
	if last.Structured["returned"] != 0.0 || last.Structured["nextOffset"] != nil {
		t.Fatalf("past the end: %s", last.Text)
	}

	hits := r.call(toolSearch, map[string]any{"query": "a", "limit": 1000})
	if hits.Structured["limitCapped"] != true || len(list(hits.Structured["hits"])) > maxHits {
		t.Fatalf("search cap: %v", hits.Structured["limitCapped"])
	}
	few := r.call(toolSearch, map[string]any{"query": "Fact_", "limit": 3})
	if len(list(few.Structured["hits"])) != 3 || few.Structured["truncated"] != true || few.Structured["total"].(float64) < 90 {
		t.Fatalf("search limit: %s", few.Text)
	}
	if res := r.call(toolSearch, map[string]any{"query": strings.Repeat("x", maxQuery+1)}); !res.IsError {
		t.Fatal("a long query was taken")
	}

	path := r.call(toolFindRelationships, map[string]any{"database": handle(billing), "maxLength": 50,
		"from": map[string]any{"name": "OrderLines"}, "to": map[string]any{"name": "Customers"}})
	if path.Structured["lengthCapped"] != true || path.Structured["maxLength"] != float64(maxPathLen) {
		t.Fatalf("path cap: %s", path.Text)
	}
	short := r.call(toolFindRelationships, map[string]any{"database": handle(billing), "maxLength": 1,
		"from": map[string]any{"name": "OrderLines"}, "to": map[string]any{"name": "Customers"}})
	if short.Structured["found"] != false || short.Structured["message"] == "" {
		t.Fatalf("too short: %s", short.Text)
	}
}

// Nothing an assistant asks makes Troth connect or read: the core is reached
// only through Structure, whose methods are held views, and the demo's state
// is the same after every tool was called on every database.
func TestNothingConnectsOrReads(t *testing.T) {
	f := newFake(t)
	c := &counting{Fake: f}
	r := newRig(t, c, f)
	r.initialize(protocolNew)
	r.enable()
	for _, db := range []ref{billing, reporting, {"p-old", "p-old/inventory"}, {"p-billing", "p-billing/audit"}} {
		r.approve(db)
	}
	before := snapshot(t, f)
	r.call(toolListDatabases, nil)
	r.call(toolSearch, map[string]any{"query": "e"})
	for _, db := range []ref{billing, reporting, {"p-old", "p-old/inventory"}, {"p-billing", "p-billing/audit"}} {
		objs := r.call(toolListObjects, map[string]any{"database": handle(db), "limit": 500})
		for _, o := range list(objs.Structured["objects"]) {
			args := map[string]any{"database": handle(db), "schema": obj(o)["schema"], "name": obj(o)["name"], "class": obj(o)["class"]}
			r.call(toolDescribeObject, args)
			r.call(toolGetDefinition, args)
			r.call(toolFindUses, args)
		}
		r.call(toolFindRelationships, map[string]any{"database": handle(db), "from": map[string]any{"name": "Orders", "schema": "dbo"}, "to": map[string]any{"name": "Customers"}})
		r.call(toolSuggestSQL, map[string]any{"database": handle(db), "sql": "DELETE FROM dbo.Orders"})
	}
	if after := snapshot(t, f); after != before {
		t.Fatalf("the demo changed:\nbefore %s\nafter  %s", before, after)
	}
	if n := c.reads.Load(); n != 0 {
		t.Fatalf("%d reading calls", n)
	}
	// The old-dev connection is unreachable: still not connected.
	for _, conn := range f.Connections(r.ctx) {
		if conn.Profile.ID == "p-old" && conn.Transport == api.Connected {
			t.Fatal("connected")
		}
	}
}

func TestAuditStaysInMemory(t *testing.T) {
	f := newFake(t)
	r := newRig(t, f, f)
	r.initialize(protocolNew)
	r.enable()
	r.approve(billing)
	r.call(toolSearch, map[string]any{"query": "SecretWord"})
	entries, err := os.ReadDir(r.hub.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != permissionsFile {
		t.Fatalf("files: %v", entries)
	}
	data, _ := os.ReadFile(filepath.Join(r.hub.dir, permissionsFile))
	if strings.Contains(string(data), "SecretWord") || strings.Contains(string(data), "search") {
		t.Fatalf("permissions file: %s", data)
	}
	s := r.hub.MCPState(r.ctx).Sessions[0]
	if s.Calls != 1 || s.Recent[0].Tool != toolSearch || s.Recent[0].Database != "billing-dev / Billing" {
		t.Fatalf("recent: %+v", s)
	}
	if strings.Contains(fmt.Sprintf("%+v", s), "SecretWord") {
		t.Fatal("arguments kept")
	}
}
