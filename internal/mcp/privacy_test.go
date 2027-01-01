package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"troth/internal/api"
	"troth/internal/fakecore"
	m "troth/internal/model"
)

// planted is a structure whose held views carry what an assistant must never
// be told: reasons that name another database or quote a server, and a
// connection labelled with its host.
type planted struct {
	*fakecore.Fake
	unconfirmed ref // reported as not confirmed, with a reason of the core's own
	label       string
	naming      string // the assistant name the core would give, or ""
}

const (
	secretReason = `a session opened in "Sales" reported "Sales_restore"; server said: Login failed for user 'sa' on prod-sql01`
	plantedHost  = "prod-sql01.corp.example"
)

func (p planted) MCPDatabases() []api.MCPHeld {
	helds := p.Fake.MCPDatabases()
	for i := range helds {
		h := &helds[i]
		h.Names.Mark.Kind = api.MarkStale
		h.Names.Mark.Reasons = []string{secretReason}
		h.Connection, h.AssistantConnection = p.label, p.naming
		if (ref{h.Profile, h.Database}) == p.unconfirmed {
			h.Known, h.Problem = false, secretReason
		}
	}
	return helds
}

func (p planted) Object(ctx context.Context, id m.ProfileID, key m.ObjectKey) (api.ObjectView, error) {
	view, err := p.Fake.Object(ctx, id, key)
	view.Unit.Mark.Kind = api.MarkStale
	view.Unit.Mark.Reasons = []string{secretReason}
	return view, err
}

// answerAll asks every tool that reports freshness, and returns all it said.
func answerAll(t *testing.T, st Structure) string {
	t.Helper()
	helds := st.MCPDatabases()
	var approvals []approval
	for _, r := range []ref{billing, reporting} {
		held := indexHeld(helds)[r]
		approvals = append(approvals, approval{Profile: r.Profile, Database: r.Database, Identity: held.Identity})
	}
	sc := newScope(approvals, helds)
	if len(sc.entries) != 2 {
		t.Fatalf("scope: %d entries", len(sc.entries))
	}
	var said strings.Builder
	for _, call := range []struct{ tool, args string }{
		{toolListDatabases, `{}`},
		{toolSearch, `{"query":"Orders"}`},
		{toolDescribeObject, `{"database":"` + handle(billing) + `","schema":"dbo","name":"Orders"}`},
		{toolDescribeObject, `{"database":"` + handle(reporting) + `","schema":"dbo","name":"Orders"}`},
		{toolDescribeObject, `{"database":"` + handle(billing) + `","names":["dbo.Orders","Customers"]}`},
		{toolGetDefinition, `{"database":"` + handle(billing) + `","names":["dbo.Orders","Customers"]}`},
		{toolFindUses, `{"database":"` + handle(billing) + `","schema":"dbo","name":"Orders"}`},
		{toolFindUses, `{"database":"` + handle(reporting) + `","schema":"dbo","name":"Orders"}`},
	} {
		out := answer(context.Background(), st, sc, call.tool, json.RawMessage(call.args))
		data, _ := json.Marshal(out.result)
		said.Write(data)
	}
	return said.String()
}

// S3: the core's reasons for a state can name another database, one that is
// not shared, or quote a server. An assistant gets fixed words by state
// instead, and nothing at all about a database Troth cannot confirm.
func TestNotesAreFixedWords(t *testing.T) {
	said := answerAll(t, planted{Fake: newFake(t), unconfirmed: reporting, label: "billing-dev", naming: "billing-dev"})
	for _, secret := range []string{"Sales_restore", "Login failed", "prod-sql01"} {
		if strings.Contains(said, secret) {
			t.Errorf("an assistant was told %q: %s", secret, said)
		}
	}
	if !strings.Contains(said, stateNotes["stale"]) || !strings.Contains(said, notConfirmed) {
		t.Errorf("the fixed words are missing: %s", said)
	}
}

// S4: a connection saved without a label is named after its host. An
// assistant is never told the host or a file, only the tag or a made-up name.
func TestAssistantsAreNotToldHosts(t *testing.T) {
	// The core names a connection for assistants without its host or file.
	for _, c := range []struct {
		profile m.Profile
		want    string
	}{
		{m.Profile{ID: "p1", Label: "billing-dev", Host: "127.0.0.1"}, "billing-dev"},
		{m.Profile{ID: "p1", Label: plantedHost, Host: plantedHost, Tag: "live"}, "live"},
		{m.Profile{ID: "p1", Label: "PROD-SQL01.corp.example:1433", Host: plantedHost, Tag: plantedHost}, ""},
		{m.Profile{ID: "p1", Label: "shop", Host: "10.0.0.5", TLSName: "shop"}, ""},
		{m.Profile{ID: "p1", Label: `C:\data\shop.db`, File: `C:\data\shop.db`}, ""},
		{m.Profile{ID: "p1", Label: "shop.db", File: "/home/me/shop.db", Tag: "shop"}, "shop"},
		{m.Profile{ID: "p1", Host: plantedHost}, ""},
	} {
		got := api.MCPConnectionName(c.profile)
		if c.want == "" {
			c.want = api.MCPConnectionName(m.Profile{ID: "p1"})
			if !strings.HasPrefix(c.want, "connection ") {
				t.Fatalf("made-up name: %q", c.want)
			}
		}
		if got != c.want {
			t.Errorf("%+v is named %q, want %q", c.profile, got, c.want)
		}
	}
	// The demo core gives that name to the hub.
	for _, held := range newFake(t).MCPDatabases() {
		if held.AssistantConnection == "" {
			t.Fatalf("%s has no name for assistants", held.Connection)
		}
	}
	// The answers use only it; without one, a made-up name, never the label.
	said := answerAll(t, planted{Fake: newFake(t), label: plantedHost})
	if strings.Contains(said, "prod-sql01") {
		t.Errorf("an assistant was told the host: %s", said)
	}
	if !strings.Contains(said, `"connection":"connection `) {
		t.Errorf("no made-up connection name: %s", said)
	}
}

// A list of names tells no more of a database that is not shared than one name
// does: what only Reporting has is answered like a name nobody has.
func TestAListHintsAtNothingUnshared(t *testing.T) {
	a := newAsker(t, newFake(t), billing)
	for _, pair := range []struct{ there, nowhere string }{
		{"vRevenue", "vQevenue"}, // only Reporting has the first, no database has the second
		{"Reporting.dbo.Orders", "Nowhere.dbo.Orders"},
		{"[Reporting]..[vRevenue]", "[Nowhere]..[vQevenue]"},
	} {
		for _, tool := range []string{toolDescribeObject, toolGetDefinition} {
			text, body, _ := a.ask(tool, map[string]any{"database": handle(billing), "names": []string{"Customers", pair.there, pair.nowhere}})
			entries := list(body["objects"])
			if len(entries) != 3 {
				t.Fatalf("%s: %s", tool, text)
			}
			there, _ := json.Marshal(entries[1])
			nowhere, _ := json.Marshal(entries[2])
			if got := strings.ReplaceAll(string(there), pair.there, pair.nowhere); got != string(nowhere) {
				t.Errorf("%s: %s is answered %s, and %s is answered %s", tool, pair.there, there, pair.nowhere, nowhere)
			}
		}
	}
	// The whole call is refused alike for a database that is not shared and one that is not there.
	for _, tool := range []string{toolDescribeObject, toolGetDefinition} {
		for _, database := range []string{"Reporting", handle(reporting), "Nowhere"} {
			if text, _, _ := a.ask(tool, map[string]any{"database": database, "names": []string{"Orders", "vRevenue"}}); text != refusalNotShared {
				t.Errorf("%s in %s: %s", tool, database, text)
			}
		}
	}
}

// keyFromOutside gives every object a foreign key from another database that
// points at it, as MySQL allows.
type keyFromOutside struct{ *twisted }

func (k keyFromOutside) Object(ctx context.Context, id m.ProfileID, key m.ObjectKey) (api.ObjectView, error) {
	view, err := k.twisted.Object(ctx, id, key)
	view.ReferencedBy = append(view.ReferencedBy, m.Edge{Name: "FK_shared",
		From: m.EdgeEnd{State: m.EndOutsideScope, Database: "Payroll", Name: "Salaries", Columns: []string{"OrderId"}},
		To:   m.EdgeEnd{State: m.EndResolved, Key: key, Columns: []string{"Id"}}})
	return view, err
}

// What uses an object is looked for in its own database alone, and nothing is
// said of another one that a key or a definition leads to.
func TestUsesTellNothingOfOtherDatabases(t *testing.T) {
	texts := map[string]string{
		"vRevenue":      "CREATE VIEW dbo.vRevenue AS SELECT 1 AS One FROM dbo.Orders", // in Reporting, not shared
		"vOpenOrders":   "CREATE VIEW dbo.vOpenOrders AS SELECT 1 AS One FROM Reporting.dbo.Orders",
		"fn_OrderTotal": "CREATE FUNCTION dbo.fn_OrderTotal() RETURNS int AS BEGIN RETURN 'secret text' + (SELECT 1 FROM dbo.Orders) END",
	}
	a := newAsker(t, keyFromOutside{withDefinitions(newFake(t), texts)}, billing)
	text, body, isError := a.ask(toolFindUses, map[string]any{"database": handle(billing), "name": "dbo.Orders"})
	definitions := list(body["definitions"])
	if isError || len(definitions) != 1 || obj(definitions[0])["name"] != "fn_OrderTotal" || !strings.Contains(text, "outside-database") {
		t.Fatalf("uses in Billing: %s", text)
	}
	for _, secret := range []string{"Reporting", "vRevenue", "Payroll", "Salaries", "secret text"} {
		if strings.Contains(text, secret) {
			t.Errorf("an assistant was told %q: %s", secret, text)
		}
	}
	for _, database := range []string{"Reporting", handle(reporting), "Nowhere"} {
		if text, _, _ := a.ask(toolFindUses, map[string]any{"database": database, "name": "Orders"}); text != refusalNotShared {
			t.Errorf("uses in %s: %s", database, text)
		}
	}
}

// Revoking an approval returns only when no answer that passed its last
// check before the revoke is still being written: after it, nothing of that
// database reaches the assistant.
func TestRevokeWaitsForAnswersBeingWritten(t *testing.T) {
	ctx := context.Background()
	hub := NewHub(Config{Structure: newFake(t)})
	t.Cleanup(hub.Close)
	if _, err := hub.SetMCPEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.ApproveMCPDatabase(ctx, billing.Profile, billing.Database); err != nil {
		t.Fatal(err)
	}
	program, assistant := net.Pipe()
	t.Cleanup(func() { assistant.Close() })
	go HandleConn(program, hub, "test")
	lines := bufio.NewReader(assistant)
	out := &lineWriter{w: assistant}
	if err := out.write(ClientHello{Troth: linkMagic, Versions: linkVersions, Client: "slow"}); err != nil {
		t.Fatal(err)
	}
	if _, err := lines.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	if err := out.write(linkRequest{ID: 1, Tool: toolListDatabases, Arguments: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // the answer is checked and waits to be read

	revoked := make(chan struct{})
	go func() {
		_, _ = hub.RevokeMCPDatabase(ctx, billing.Profile, billing.Database)
		close(revoked)
	}()
	select {
	case <-revoked:
		t.Fatal("the revoke returned while an answer was still being written")
	case <-time.After(300 * time.Millisecond):
	}
	if line, err := lines.ReadString('\n'); err != nil || !strings.Contains(line, `"id":1`) {
		t.Fatalf("the answer: %q, %v", line, err)
	}
	select {
	case <-revoked:
	case <-time.After(2 * time.Second):
		t.Fatal("the revoke did not return once the answer was written")
	}
}

// A clipped client name stays valid text.
func TestClipKeepsCharactersWhole(t *testing.T) {
	if got := clip("ab€", 3); got != "ab" || !utf8.ValidString(got) {
		t.Fatalf("clip: %q", got)
	}
}

// A database that is not shared is answered alike whether it is there or not,
// also by suggest_sql, and nothing waits for it.
func TestASuggestionHintsAtNothingUnshared(t *testing.T) {
	r := connected(t, newFake(t))
	for _, database := range []string{"Reporting", handle(reporting), "live-main / Reporting", "Nowhere", "db_000000000000"} {
		res := r.call(toolSuggestSQL, map[string]any{"database": database, "sql": "SELECT 1"})
		if !res.IsError || res.Text != refusalNotShared {
			t.Errorf("%s: %s", database, res.Text)
		}
	}
	if waiting := r.waiting(); len(waiting) != 0 {
		t.Fatalf("waiting: %+v", waiting)
	}
}

// A suggestion is text for the user alone: it makes Troth neither connect nor
// read, and is written nowhere.
func TestASuggestionTouchesNoServerAndNoFile(t *testing.T) {
	f := newFake(t)
	c := &counting{Fake: f}
	r := newRig(t, c, f)
	r.initialize(protocolNew)
	r.enable()
	r.approve(billing)
	before := snapshot(t, f)
	r.suggest(billing, "DROP TABLE dbo.Orders -- SecretWord")
	if _, err := r.hub.TakeMCPSuggestion(r.ctx, r.waiting()[0].ID); err != nil {
		t.Fatal(err)
	}
	if after := snapshot(t, f); after != before || c.reads.Load() != 0 {
		t.Fatalf("%d reading calls; before %s\nafter %s", c.reads.Load(), before, after)
	}
	if queries := f.Queries(r.ctx); len(queries) != 0 {
		t.Fatalf("queries: %+v", queries)
	}
	entries, err := os.ReadDir(r.hub.dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != permissionsFile {
		t.Fatalf("files: %v, %v", entries, err)
	}
}

// What one assistant suggests, no other is told: not by any tool, and not by
// the refusal once the list is full.
func TestSuggestionsAreNotToldToOtherAssistants(t *testing.T) {
	first := connected(t, newFake(t))
	for range mostSuggestions {
		res := first.call(toolSuggestSQL, map[string]any{"database": handle(billing),
			"sql": "SELECT 'SecretWord'", "title": "SecretWord", "why": "SecretWord"})
		if res.IsError {
			t.Fatal(res.Text)
		}
	}
	program, assistant := net.Pipe()
	t.Cleanup(func() { assistant.Close() })
	go HandleConn(program, first.hub, "test")
	lines := newLineReader(assistant, maxAnswerLine)
	if _, err := clientHandshake(assistant, lines, ClientHello{Troth: linkMagic, Versions: linkVersions, Client: "second"}); err != nil {
		t.Fatal(err)
	}
	out := &lineWriter{w: assistant}
	for i, tool := range Tools {
		args, _ := json.Marshal(map[string]any{"database": handle(billing), "sql": "SELECT 1"})
		switch tool.Name {
		case toolListDatabases:
			args = []byte(`{}`)
		case toolSearch:
			args = []byte(`{"query":"Secret"}`)
		case toolListObjects:
			args, _ = json.Marshal(map[string]any{"database": handle(billing), "name": "Secret"})
		}
		if err := out.write(linkRequest{ID: uint64(i + 1), Tool: tool.Name, Arguments: args}); err != nil {
			t.Fatal(err)
		}
		answer, err := lines.next()
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"SecretWord", "test-assistant"} {
			if strings.Contains(string(answer), secret) {
				t.Errorf("%s told another assistant %q: %s", tool.Name, secret, answer)
			}
		}
		if tool.Name == toolSuggestSQL && !strings.Contains(string(answer), refusalSuggestionsFull) {
			t.Errorf("the full list: %s", answer)
		}
	}
}
