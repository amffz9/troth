package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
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
