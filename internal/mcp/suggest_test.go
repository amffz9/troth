package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"troth/internal/api"
)

// connected is an assistant on a hub that is on and shares Billing.
func connected(t *testing.T, st Structure) *rig {
	t.Helper()
	r := newRig(t, st, newFake(t))
	r.initialize(protocolNew)
	r.enable()
	r.approve(billing)
	return r
}

// suggest suggests a text for a shared database, which must be accepted.
func (r *rig) suggest(db ref, sql string) {
	r.t.Helper()
	if res := r.call(toolSuggestSQL, map[string]any{"database": handle(db), "sql": sql}); res.IsError {
		r.t.Fatalf("suggesting %.40q: %s", sql, res.Text)
	}
}

func (r *rig) waiting() []api.MCPSuggestion { return r.hub.MCPState(r.ctx).Suggestions }

func TestASuggestionWaitsUntilItIsTaken(t *testing.T) {
	r := connected(t, newFake(t))
	sql := "SELECT 1;\r\n-- é €\n"
	res := r.call(toolSuggestSQL, map[string]any{"database": "billing", "sql": sql,
		"title": "  Unpaid\norders ", "why": "Shows who owes."})
	if res.IsError || res.Structured["database"] != handle(billing) || res.Structured["message"] != suggestionOffered || len(res.Structured) != 2 {
		t.Fatalf("the answer: %s", res.Text)
	}
	waiting := r.waiting()
	if len(waiting) != 1 {
		t.Fatalf("waiting: %+v", waiting)
	}
	one := waiting[0]
	if one.Profile != billing.Profile || one.Database != billing.Database || one.Assistant != "test-assistant" ||
		one.Title != "Unpaid orders" || one.Why != "Shows who owes." || one.At.IsZero() {
		t.Fatalf("waiting: %+v", one)
	}
	taken, err := r.hub.TakeMCPSuggestion(r.ctx, one.ID)
	if err != nil || taken.SQL != sql || taken.MCPSuggestion != one {
		t.Fatalf("taken: %+v, %v", taken, err)
	}
	if len(r.waiting()) != 0 {
		t.Fatal("it waits still")
	}
	if again, err := r.hub.TakeMCPSuggestion(r.ctx, one.ID); err == nil || again.SQL != "" {
		t.Fatalf("taken twice: %+v", again)
	}
}

func TestSuggestionsThatAreNotTaken(t *testing.T) {
	r := connected(t, newFake(t))
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"sql": "SELECT 1"}, "Give the database"},
		{map[string]any{"database": handle(billing)}, "Give the SQL text"},
		{map[string]any{"database": handle(billing), "sql": " \n"}, "Give the SQL text"},
		{map[string]any{"database": handle(billing), "sql": strings.Repeat("x", maxSuggestedSQL+1)}, "larger than 64 KB"},
		{map[string]any{"database": handle(billing), "sql": strings.Repeat("x", maxSuggestionSize)}, "too large"},
		{map[string]any{"database": handle(billing), "sql": "SELECT 1", "run": true}, "not valid"},
	} {
		if res := r.call(toolSuggestSQL, c.args); !res.IsError || !strings.Contains(res.Text, c.want) {
			t.Errorf("%.80v: %.200s", c.args, res.Text)
		}
	}
	if waiting := r.waiting(); len(waiting) != 0 {
		t.Fatalf("waiting: %+v", waiting)
	}
}

// The longest text arrives whole however JSON writes it, and the session goes on.
func TestTheLongestSuggestion(t *testing.T) {
	r := connected(t, newFake(t))
	longest := strings.Repeat("<", maxSuggestedSQL)
	r.suggest(billing, longest) // the rig's JSON writes each as six bytes
	args := `{"database":"` + handle(billing) + `","sql":"` + longest + `"}`
	r.next++
	r.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"suggest_sql","arguments":%s}}`, r.next, args))
	if res := toResult(t, r.read()); res.IsError {
		t.Fatalf("written as it is: %s", res.Text)
	}
	// As large as the proxy lets through, and longer still once it is passed on.
	r.next++
	most := strings.Repeat("<", maxSuggestionSize-100)
	r.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"suggest_sql","arguments":{"database":"%s","sql":"%s"}}}`, r.next, handle(billing), most))
	if res := toResult(t, r.read()); !res.IsError || !strings.Contains(res.Text, "too large") {
		t.Fatalf("too long: %s", res.Text)
	}
	for _, one := range r.waiting() {
		if taken, err := r.hub.TakeMCPSuggestion(r.ctx, one.ID); err != nil || taken.SQL != longest {
			t.Fatalf("%d bytes arrived, %v", len(taken.SQL), err)
		}
	}
	if len(r.hub.MCPState(r.ctx).Sessions) != 1 {
		t.Fatal("the session ended")
	}
}

func TestOnlySomeSuggestionsWaitAtATime(t *testing.T) {
	r := connected(t, newFake(t))
	for i := range mostSuggestions {
		r.suggest(billing, fmt.Sprintf("SELECT %d", i))
	}
	full := map[string]any{"database": handle(billing), "sql": "SELECT 'one more'"}
	if res := r.call(toolSuggestSQL, full); !res.IsError || res.Text != refusalSuggestionsFull {
		t.Fatalf("one more: %s", res.Text)
	}
	waiting := r.waiting()
	if len(waiting) != mostSuggestions {
		t.Fatalf("%d wait", len(waiting))
	}
	// Dismissing makes room, and takes only those named.
	state := r.hub.DismissMCPSuggestions(r.ctx, []api.MCPSuggestionID{waiting[0].ID, waiting[3].ID, "q999"})
	if len(state.Suggestions) != mostSuggestions-2 || state.Suggestions[0].ID != waiting[1].ID {
		t.Fatalf("after dismissing two: %+v", state.Suggestions)
	}
	if res := r.call(toolSuggestSQL, full); res.IsError {
		t.Fatalf("with room: %s", res.Text)
	}
	// The description promises the same number.
	for _, tool := range Tools {
		if tool.Name == toolSuggestSQL && !strings.Contains(tool.Description, fmt.Sprintf("At most %d ", mostSuggestions)) {
			t.Errorf("the description gives another limit: %s", tool.Description)
		}
	}
}

// A suggestion outlives its assistant, but not the sharing of its database.
func TestASuggestionWaitsAsLongAsItsDatabaseIsShared(t *testing.T) {
	st := &twisted{Structure: newFake(t), identity: map[ref]string{}}
	r := connected(t, st)
	r.approve(reporting)

	r.suggest(billing, "SELECT 1")
	r.suggest(reporting, "SELECT 2")
	if err := r.hub.EndMCPSession(r.ctx, r.hub.MCPState(r.ctx).Sessions[0].ID); err != nil {
		t.Fatal(err)
	}
	waiting := r.waiting()
	if len(waiting) != 2 {
		t.Fatalf("after the session ended: %+v", waiting)
	}
	if _, err := r.hub.RevokeMCPDatabase(r.ctx, reporting.Profile, reporting.Database); err != nil {
		t.Fatal(err)
	}
	r.approve(reporting) // sharing again brings nothing back
	if left := r.waiting(); len(left) != 1 || left[0].Database != billing.Database {
		t.Fatalf("after Reporting was revoked: %+v", left)
	}

	// Another database answers under the name: the text was not meant for it.
	st.mu.Lock()
	st.identity[billing] = "another"
	st.mu.Unlock()
	if _, err := r.hub.TakeMCPSuggestion(r.ctx, waiting[0].ID); err == nil {
		t.Fatal("taken for another database")
	}
}

func TestTurningMCPOffForgetsSuggestions(t *testing.T) {
	r := connected(t, newFake(t))
	r.suggest(billing, "SELECT 1")
	for _, on := range []bool{false, true} {
		if state, err := r.hub.SetMCPEnabled(r.ctx, on); err != nil || len(state.Suggestions) != 0 {
			t.Fatalf("on %v: %+v, %v", on, state.Suggestions, err)
		}
	}
}

func TestOneLineKeepsToItsLimit(t *testing.T) {
	for _, c := range []struct{ given, want string }{
		{" a\r\n\tb ", "a b"},
		{"12345", "12345"},
		{"€€€€€€", "€€€€…"},
	} {
		if got := oneLine(c.given, 5); got != c.want || !utf8.ValidString(got) {
			t.Errorf("%q becomes %q, want %q", c.given, got, c.want)
		}
	}
}

// The list the window fetches at every change is without the texts.
func TestTheStateCarriesNoSuggestedText(t *testing.T) {
	r := connected(t, newFake(t))
	r.suggest(billing, "SELECT 'SecretWord'")
	state, _ := json.Marshal(r.hub.MCPState(r.ctx))
	if !strings.Contains(string(state), `"suggestions":[{"id":`) || strings.Contains(string(state), "SecretWord") {
		t.Fatalf("state: %s", state)
	}
}
