package shell

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"troth/internal/api"
	"troth/internal/fakecore"
	m "troth/internal/model"
)

// Tests here drive the bridge the way the window does: a method name and JSON
// arguments in, a JSON reply out. Each test reads as set up, act, expect.

// newTestBridge returns a bridge over the demo core with its delays turned off.
func newTestBridge(t *testing.T) (*Bridge, *fakecore.Fake) {
	fake := fakecore.New()
	fake.Delay = 0
	bridge := NewBridge(fake, Info{Demo: true})
	t.Cleanup(bridge.Close)
	return bridge, fake
}

// call invokes one method and decodes the reply as the window would.
func call[T any](t *testing.T, bridge *Bridge, method string, args any) (T, string) {
	t.Helper()
	raw, _ := json.Marshal(args)
	row := bridge.Invoke(context.Background(), method, raw)
	// Round-trip through JSON, as the window does.
	data, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Value T      `json:"value"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out.Value, out.Error
}

// dispatchCase says what one method must make of its arguments.
type dispatchCase struct {
	args  string // what the window sends
	call  string // the one core call it must make, as the recorder writes it
	reply string // text that proves the reply came from that core call
	fails bool   // the core method can return an error
}

// dispatchCases holds one case for every method, with every argument set.
var dispatchCases = map[string]dispatchCase{
	"info":                {args: `null`, reply: `"version":"test"`},
	"checkForUpdate":      {args: `null`, call: "CheckForUpdate()", reply: `"latest":"CheckForUpdate"`, fails: true},
	"openReleasePage":     {args: `null`, call: "OpenReleasePage()", reply: `null`, fails: true},
	"connections":         {args: `null`, call: "Connections()", reply: `"label":"Connections"`},
	"engines":             {args: `null`, call: "Engines()", reply: `"id":"Engines"`},
	"chooseDatabaseFile":  {args: `{"current":"C:/data/shop.db"}`, reply: `"noDialog":true`}, // no dialog without a desktop window
	"saveConnection":      {args: `{"input":{"profile":{"label":"L"},"password":"pw","savePassword":true}}`, call: "SaveConnection(L, pw, true)", reply: `"label":"SaveConnection"`, fails: true},
	"deleteConnection":    {args: `{"profile":"p"}`, call: "DeleteConnection(p)", fails: true},
	"connect":             {args: `{"profile":"p","password":"pw"}`, call: "Connect(p, pw)", reply: `"label":"Connect"`, fails: true},
	"disconnect":          {args: `{"profile":"p"}`, call: "Disconnect(p)", fails: true},
	"refreshServer":       {args: `{"profile":"p"}`, call: "RefreshServer(p)", reply: `"label":"RefreshServer"`, fails: true},
	"acceptCertificate":   {args: `{"profile":"p","presented":"9f2c"}`, call: "AcceptCertificate(p, 9f2c)", reply: `"label":"AcceptCertificate"`, fails: true},
	"acceptDatabases":     {args: `{"profile":"p","items":[{"id":"d","token":"t"}]}`, call: "AcceptDatabases(p, [{d t}])", reply: `"label":"AcceptDatabases"`, fails: true},
	"setDatabaseSettings": {args: `{"profile":"p","database":"d","settings":{"access":"writable","tag":"dev"}}`, call: "SetDatabaseSettings(p, d, {writable dev})", fails: true},
	"names":               {args: `{"profile":"p","database":"d"}`, call: "Names(p, d)", reply: `"name":"Names"`, fails: true},
	"loadNames":           {args: `{"profile":"p","database":"d"}`, call: "LoadNames(p, d)", reply: `"name":"LoadNames"`, fails: true},
	"loadDetails":         {args: `{"profile":"p","database":"d"}`, call: "LoadDetails(p, d)", reply: `"reason":"LoadDetails"`, fails: true},
	"stopLoadingDetails":  {args: `{"profile":"p","database":"d"}`, call: "StopLoadingDetails(p, d)", fails: true},
	"focusGained":         {args: `null`, call: "FocusGained()"},
	"openObject":          {args: `{"profile":"p","key":{"db":"d","class":"table","id":"7"}}`, call: "OpenObject(p, 7)", reply: `"referencedByWording":"OpenObject"`, fails: true},
	"object":              {args: `{"profile":"p","key":{"db":"d","class":"table","id":"7"}}`, call: "Object(p, 7)", reply: `"referencedByWording":"Object"`, fails: true},
	"closeObject":         {args: `{"profile":"p","key":{"db":"d","class":"table","id":"7"}}`, call: "CloseObject(p, 7)"},
	"source":              {args: `{"profile":"p","key":{"db":"d","class":"table","id":"7"}}`, call: "Source(p, 7)", reply: `"text":"Source"`, fails: true},
	"search":              {args: `{"query":"q","limit":10}`, call: "Search(q, 10)", reply: `"coverage":"Search"`},
	"details":             {args: `{"profile":"p","database":"d","key":{"db":"d","class":"table","id":"7"}}`, call: "Details(p, d, 7)", reply: `"title":"Details"`, fails: true},
	"verify":              {args: `{"profile":"p","database":"d"}`, call: "Verify(p, d)", reply: `"id":"Verify"`, fails: true},
	"openQuery":           {args: `{"profile":"p","database":"d"}`, call: "OpenQuery(p, d)", reply: `"databaseName":"OpenQuery"`, fails: true},
	"queries":             {args: `null`, call: "Queries()", reply: `"databaseName":"Queries"`},
	"query":               {args: `{"query":"q"}`, call: "Query(q)", reply: `"databaseName":"Query"`, fails: true},
	"closeQuery":          {args: `{"query":"q","discard":true}`, call: "CloseQuery(q, true)", fails: true},
	"moveQuery":           {args: `{"query":"q","profile":"p","database":"d"}`, call: "MoveQuery(q, p, d)", reply: `"databaseName":"MoveQuery"`, fails: true},
	"runQuery":            {args: `{"query":"q","input":{"text":"SELECT 1","from":1,"to":2,"limit":3}}`, call: "RunQuery(q, SELECT 1, 1, 2, 3)", reply: `"databaseName":"RunQuery"`, fails: true},
	"stopQuery":           {args: `{"query":"q"}`, call: "StopQuery(q)", reply: `"databaseName":"StopQuery"`, fails: true},
	"queryRows":           {args: `{"query":"q","rows":{"run":1,"result":2,"from":3,"count":4}}`, call: "QueryRows(q, 1, 2, 3, 4)", reply: `"length":77`, fails: true},
	"setTransactionMode":  {args: `{"query":"q","mode":"each"}`, call: "SetTransactionMode(q, each)", reply: `"databaseName":"SetTransactionMode"`, fails: true},
	"endTransaction":      {args: `{"query":"q","commit":true}`, call: "EndTransaction(q, true)", reply: `"databaseName":"EndTransaction"`, fails: true},

	"dismissNotice":    {args: `{"query":"q"}`, call: "DismissNotice(q)", reply: `"databaseName":"DismissNotice"`, fails: true},
	"savedQueries":     {args: `null`, call: "SavedQueries()", reply: `"title":"SavedQueries"`, fails: true},
	"saveQueries":      {args: `{"saved":{"off":true,"queries":[{"title":"Q","text":"SELECT 1"}]}}`, call: "SaveQueries(true, SELECT 1)", fails: true},
	"completeQuery":    {args: `{"query":"q","wanted":{"text":"SEL","at":3,"fullNames":true}}`, call: "CompleteQuery(q, SEL, 3, true)", reply: `"expected":"CompleteQuery"`, fails: true},
	"statementRange":   {args: `{"engine":"postgres","text":"SELECT 1","cursor":3}`, reply: `"to":8`},
	"queryParameters":  {args: `{"query":"q","input":{"text":"SELECT :a","from":1,"to":2,"values":{":a":"1"}}}`, call: "QueryParameters(q, SELECT :a, 1, 2, 1)", reply: `"missing":"QueryParameters"`, fails: true},
	"rowActions":       {args: `{"query":"q","row":{"run":1,"result":2,"row":3}}`, call: "RowActions(q, 1, 2, 3)", reply: `"change":"RowActions"`, fails: true},
	"followKey":        {args: `{"query":"q","wanted":{"run":1,"result":2,"row":3,"link":4}}`, call: "FollowKey(q, 1, 2, 3, 4)", reply: `"title":"FollowKey"`, fails: true},
	"editRow":          {args: `{"query":"q","edit":{"run":1,"result":2,"row":3,"kind":"update","values":[{"column":4,"text":"x","null":false}]}}`, call: "EditRow(q, 1, 2, 3, update, [{4 x false}])", reply: `"databaseName":"EditRow"`, fails: true},
	"exportResult":     {args: `{"query":"q","wanted":{"run":1,"result":2,"format":"csv","path":"/x.csv","replace":true,"bom":true,"table":"t"}}`, call: "ExportResult(q, 1, 2, csv, /x.csv, true, true, t)", reply: `"note":"ExportResult"`, fails: true},
	"resultText":       {args: `{"query":"q","wanted":{"run":1,"result":2,"format":"json"}}`, call: "ResultText(q, 1, 2, json)", reply: `"note":"ResultText"`, fails: true},
	"chooseExportFile": {args: `{"format":"csv","name":"Orders"}`, reply: `"noDialog":true`}, // no dialog without a desktop window
	"changeOptions":    {args: `{"profile":"p","database":"d"}`, call: "ChangeOptions(p, d)", reply: `"database":"ChangeOptions"`, fails: true},
	"planChange":       {args: `{"profile":"p","database":"d","change":{"kind":"add-column","table":{"db":"d","class":"table","id":"7"},"addColumn":{"name":"C","type":"int","nullable":true}}}`, call: "PlanChange(p, d, add-column, 7, C int)", reply: `"title":"PlanChange"`, fails: true},
	"runPlan":          {args: `{"plan":"x"}`, call: "RunPlan(x)", reply: `"summary":"RunPlan"`, fails: true},
	"discardPlan":      {args: `{"plan":"x"}`, call: "DiscardPlan(x)", fails: true},
	"closeWindow":      {args: `null`},     // for the window itself: closing_test.go
	"quitProgram":      {args: `null`},     // the same
	"holdWindow":       {args: `null`},     // the same
	"showTraySettings": {args: `null`},     // for the system: nothing is attached here
	"tookEditorOpen":   {args: `{"id":1}`}, // for the bridge itself: recorder_editors_test.go
	"warnings":         {args: `null`, call: "Warnings()", reply: `["Warnings"]`},
}

// Every method the window may call makes exactly its own core call with its
// own arguments, and returns that call's value and error. A method missing
// from the table fails the test, so none can be added without a case.
func TestEveryMethodDispatches(t *testing.T) {
	for name := range methods {
		if _, ok := dispatchCases[name]; !ok {
			t.Errorf("no test case for %s", name)
		}
	}
	for name, want := range dispatchCases {
		for _, fail := range []bool{false, true} {
			// Set up and act: one call against a core that writes calls down.
			core := &recorder{fail: fail}
			bridge := NewBridge(core, Info{Version: "test"})
			bridge.Attach(core.services())
			reply := bridge.Invoke(context.Background(), name, json.RawMessage(want.args))
			bridge.Close()

			// Expect: that core call and no other.
			if got := strings.Join(core.calls, "; "); got != want.call {
				t.Errorf("%s called the core with %q, want %q", name, got, want.call)
			}
			// Expect: the value and the error of that call.
			data, err := json.Marshal(reply.Value)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), want.reply) {
				t.Errorf("%s returned %s, want it to hold %s", name, data, want.reply)
			}
			wantError := ""
			if fail && want.fails {
				wantError = strings.SplitN(want.call, "(", 2)[0] + " refused"
			}
			if reply.Error != wantError {
				t.Errorf("%s returned the error %q, want %q", name, reply.Error, wantError)
			}
		}
	}
}

// The bridge offers a fixed list of methods, and each takes only its own
// arguments, so the window cannot ask for anything else ("Read-only comes
// first", design, decisions in force). Nothing refused reaches the core.
func TestRefusesUnknownMethodsFieldsAndTrailingContent(t *testing.T) {
	refused := []struct{ why, method, args, want string }{
		{"unknown method", "dropDatabase", `null`, "unknown method"},
		{"unknown field", "names", `{"profile":"p","sql":"DROP TABLE x"}`, "Malformed"},
		{"a field of connect", "disconnect", `{"profile":"p","password":"pw"}`, "Malformed"},
		{"a field of names", "refreshServer", `{"profile":"p","database":"d"}`, "Malformed"},
		{"a field of search", "object", `{"profile":"p","key":{"db":"d","class":"table"},"query":"q"}`, "Malformed"},
		{"arguments for a method without any", "connections", `{"profile":"p"}`, "Malformed"},
		{"a field of connect", "acceptCertificate", `{"profile":"p","presented":"9f2c","password":"pw"}`, "Malformed"},
		{"a second value", "names", `{"profile":"p","database":"d"} {"profile":"other"}`, "Malformed"},
		{"trailing text", "disconnect", `{"profile":"p"}]`, "Malformed"},
		{"no object key", "openObject", `{"profile":"p"}`, "missing object key"},
		{"no text", "runQuery", `{"query":"q"}`, "missing query text"},
		{"no text for parameters", "queryParameters", `{"query":"q"}`, "missing query text"},
		{"no change", "editRow", `{"query":"q"}`, "missing change"},
		{"no structure change", "planChange", `{"profile":"p","database":"d"}`, "missing change"},
		{"a field of the path", "resultText", `{"query":"q","wanted":{"run":1},"path":"/x"}`, "Malformed"},
		{"neither commit nor rollback", "endTransaction", `{"query":"q"}`, "missing whether to commit"},
	}
	for _, c := range refused {
		core := &recorder{}
		bridge := NewBridge(core, Info{})
		reply := bridge.Invoke(context.Background(), c.method, json.RawMessage(c.args))
		bridge.Close()
		if !strings.Contains(reply.Error, c.want) {
			t.Errorf("%s: %s %s was answered with %+v", c.why, c.method, c.args, reply)
		}
		if len(core.calls) != 0 {
			t.Errorf("%s: reached the core: %v", c.why, core.calls)
		}
	}
}

// The core's error text reaches the window unchanged.
func TestErrorsAreShownAsGiven(t *testing.T) {
	// Set up: a profile the core refuses because "localhost" is not an address.
	bridge, _ := newTestBridge(t)
	input := api.ProfileInput{Profile: m.Profile{Label: "x", Colour: "cyan", Glyph: "q", Host: "localhost", Port: 1433, User: "sa"}}

	// Act.
	_, message := call[api.ConnectionView](t, bridge, "saveConnection", map[string]any{"input": input})

	// Expect: the core's own words, which name both the problem and the fix.
	if !strings.Contains(message, "127.0.0.1") || !strings.Contains(message, "localhost") {
		t.Fatalf("message: %q", message)
	}
}

// X2 at the bridge: hostile names and definitions reach the window byte for
// byte. Escaping them for display is the window's job and is tested there.
func TestX2HostileValuesPassUnchanged(t *testing.T) {
	// Set up and act: read the names of the hostile demo database.
	bridge, _ := newTestBridge(t)
	names, errText := call[api.NamesView](t, bridge, "names", map[string]any{"profile": "p-billing", "database": "p-billing/hostile"})
	if errText != "" {
		t.Fatal(errText)
	}
	if names.Database.Name != fakecore.Hostile.DBName {
		t.Fatalf("database name changed: %q", names.Database.Name)
	}

	// Expect: every hostile name arrives exactly as the core holds it.
	want := map[string]bool{fakecore.Hostile.RLO: false, fakecore.Hostile.Controls: false, fakecore.Hostile.Nul: false, fakecore.Hostile.Script: false, fakecore.Hostile.C1: false}
	var view m.ObjectKey
	for _, row := range names.Objects {
		if _, ok := want[row.Object.Name]; ok {
			want[row.Object.Name] = true
		}
		if row.Object.Schema == fakecore.Hostile.SchemaMD {
			view = row.Object.Key
		}
	}
	for name, seen := range want {
		if !seen {
			t.Errorf("hostile name %q did not arrive unchanged", name)
		}
	}

	// Expect: the hostile definition arrives unchanged too.
	source, errText := call[api.SourceView](t, bridge, "source", map[string]any{"profile": "p-billing", "key": view})
	if errText != "" || source.Definition.Text != fakecore.Hostile.Definition {
		t.Fatalf("definition changed: %q %q", errText, source.Definition.Text)
	}
}

// A window waiting for events gets one as soon as the core sends it, and a
// window that is ahead of the bridge (after a restart) is told to reload.
func TestEventsLongPoll(t *testing.T) {
	// Set up: a window waiting for events after the current sequence number.
	bridge, fake := newTestBridge(t)
	start := bridge.Events(context.Background(), 0, 10*time.Millisecond)
	done := make(chan EventBatch, 1)
	go func() { done <- bridge.Events(context.Background(), start.Seq, 5*time.Second) }()
	time.Sleep(20 * time.Millisecond)

	// Act: change something in the core.
	if err := fake.SetDatabaseSettings(context.Background(), "p-billing", "p-billing/audit", api.DatabaseSettings{Access: m.AccessReadOnly}); err != nil {
		t.Fatal(err)
	}

	// Expect: the waiting call returns with that event.
	select {
	case batch := <-done:
		if len(batch.Events) == 0 || batch.Events[0].Event.Database != "p-billing/audit" {
			t.Fatalf("batch: %+v", batch)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("event not delivered")
	}

	// Expect: a window that asks from a sequence the bridge never reached resets.
	if got := bridge.Events(context.Background(), 999999, time.Millisecond); !got.Reset {
		t.Fatal("a window ahead of the bridge must be told to reset")
	}
}

// The window's files are served with a strict content policy (no inline
// script, nothing "unsafe"), and the file server accepts only reads.
func TestAssetsHeaders(t *testing.T) {
	dist := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><p>x</p>")}, "assets/app.js": {Data: []byte("1")}}
	handler := Assets(dist)
	for _, path := range []string{"/", "/assets/app.js", "/no/such/page"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != 200 {
			t.Errorf("%s: %d", path, rec.Code)
		}
		csp := rec.Header().Get("Content-Security-Policy")
		if !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe") {
			t.Errorf("%s: CSP %q", path, csp)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: nosniff missing", path)
		}
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST to assets: %d", rec.Code)
	}
}

// D1: saved connections survive a restart. Profiles are kept by the real core
// (internal/config); the shell only passes calls through, and the demo core
// keeps profiles in memory on purpose.
func TestD1ProfilesPersist(t *testing.T) {
	t.Skip("profiles are stored by the real core, not by the shell: D1 stays unproven by these tests and belongs to the core's tests")
}
