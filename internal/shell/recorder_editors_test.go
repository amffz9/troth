package shell

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"troth/internal/api"
)

// The recorder's editor methods (bridge_editors.go). See recorder_test.go.

var _ api.Editors = (*recorder)(nil)

func (r *recorder) EditorGrants(context.Context) []api.EditorGrant {
	_ = r.note("EditorGrants")
	return []api.EditorGrant{{Root: "EditorGrants"}}
}

func (r *recorder) MissingEditorPaths(_ context.Context, root string) (api.EditorMissing, error) {
	return api.EditorMissing{Unchecked: "MissingEditorPaths"}, r.note("MissingEditorPaths", root)
}

func (r *recorder) EditorRequests(context.Context) []api.EditorRequest {
	_ = r.note("EditorRequests")
	return []api.EditorRequest{{Root: "EditorRequests"}}
}

func (r *recorder) ApproveEditorRequest(_ context.Context, id api.EditorRequestID, target api.EditorTarget, _ *string) (api.EditorGrant, error) {
	return api.EditorGrant{Root: "ApproveEditorRequest"}, r.note("ApproveEditorRequest", id, target.Profile, target.Database, target.Also)
}

func (r *recorder) DismissEditorRequest(_ context.Context, id api.EditorRequestID) error {
	return r.note("DismissEditorRequest", id)
}

func (r *recorder) RevokeEditorGrant(_ context.Context, root string) error {
	return r.note("RevokeEditorGrant", root)
}

func (r *recorder) SetEditorTarget(_ context.Context, root string, target api.EditorTarget) (api.EditorGrant, error) {
	return api.EditorGrant{Root: "SetEditorTarget"}, r.note("SetEditorTarget", root, target.Profile, target.Database, target.Also)
}

func (r *recorder) SetEditorAlias(_ context.Context, root, alias string, target *api.EditorTarget) (api.EditorGrant, error) {
	return api.EditorGrant{Root: "SetEditorAlias"}, r.note("SetEditorAlias", root, alias, target != nil)
}

func (r *recorder) SetEditorPaths(_ context.Context, root string, paths []api.EditorPath, target *api.EditorTarget) (api.EditorGrant, error) {
	return api.EditorGrant{Root: "SetEditorPaths"}, r.note("SetEditorPaths", root, paths, target != nil)
}

func (r *recorder) SetEditorChoices(_ context.Context, root string, choices []api.EditorTarget) (api.EditorGrant, error) {
	return api.EditorGrant{Root: "SetEditorChoices"}, r.note("SetEditorChoices", root, len(choices))
}

func (r *recorder) ReviewEditorRules(_ context.Context, root, fingerprint string) (api.EditorGrant, error) {
	return api.EditorGrant{Root: "ReviewEditorRules"}, r.note("ReviewEditorRules", root, fingerprint)
}

func (r *recorder) SubscribeEditors(func(api.EditorEvent)) (cancel func()) { return func() {} }
func (r *recorder) OnEditorOpen(func(api.EditorOpen) bool) (cancel func()) { return func() {} }

func init() {
	for name, c := range map[string]dispatchCase{
		"editors":              {args: `null`, call: "EditorRequests(); EditorGrants()", reply: `"root":"EditorGrants"`},
		"missingEditorPaths":   {args: `{"root":"local:c:/w"}`, call: "MissingEditorPaths(local:c:/w)", reply: `"unchecked":"MissingEditorPaths"`, fails: true},
		"approveEditorRequest": {args: `{"request":"r1","target":{"profile":"p","database":"d","also":["e"]}}`, call: "ApproveEditorRequest(r1, p, d, [e])", reply: `"root":"ApproveEditorRequest"`, fails: true},
		"dismissEditorRequest": {args: `{"request":"r1"}`, call: "DismissEditorRequest(r1)", fails: true},
		"revokeEditorGrant":    {args: `{"root":"local:c:/w"}`, call: "RevokeEditorGrant(local:c:/w)", fails: true},
		"setEditorTarget":      {args: `{"root":"local:c:/w","target":{"profile":"p","database":"d","also":["e"]}}`, call: "SetEditorTarget(local:c:/w, p, d, [e])", reply: `"root":"SetEditorTarget"`, fails: true},
		"setEditorAlias":       {args: `{"root":"local:c:/w","alias":"billing","target":null}`, call: "SetEditorAlias(local:c:/w, billing, false)", reply: `"root":"SetEditorAlias"`, fails: true},
		"setEditorPaths":       {args: `{"root":"local:c:/w","paths":[{"path":"a.sql","folder":false},{"path":"b","folder":true}],"target":{"profile":"p","database":"d","also":[]}}`, call: "SetEditorPaths(local:c:/w, [{a.sql false} {b true}], true)", reply: `"root":"SetEditorPaths"`, fails: true},
		"setEditorChoices":     {args: `{"root":"local:c:/w","choices":[{"profile":"p","database":"d","also":[]}]}`, call: "SetEditorChoices(local:c:/w, 1)", reply: `"root":"SetEditorChoices"`, fails: true},
		"reviewEditorRules":    {args: `{"root":"local:c:/w","fingerprint":"f1"}`, call: "ReviewEditorRules(local:c:/w, f1)", reply: `"root":"ReviewEditorRules"`, fails: true},
	} {
		dispatchCases[name] = c
	}
}

// Without an editor link the list says why, and every change is refused.
func TestEditorCallsWithoutTheLink(t *testing.T) {
	bridge := NewBridge(&recorder{}, Info{})
	defer bridge.Close()
	view, problem := call[EditorsView](t, bridge, "editors", nil)
	if problem != "" || view.Off != editorsOff || view.Requests == nil || view.Grants == nil {
		t.Fatalf("editors without the link: %+v %q", view, problem)
	}
	for _, name := range []string{"approveEditorRequest", "dismissEditorRequest", "revokeEditorGrant", "setEditorTarget", "setEditorAlias", "setEditorPaths", "setEditorChoices", "reviewEditorRules"} {
		if reply := bridge.Invoke(context.Background(), name, nil); reply.Error != editorsOff || reply.Value != nil {
			t.Errorf("%s without the link: %+v", name, reply)
		}
	}
}

// Changes of the approvals, and an editor's request to show something, reach
// the window as events of their own; the window is brought forward for the
// latter.
func TestEditorEventsReachTheWindow(t *testing.T) {
	bridge := NewBridge(&recorder{}, Info{})
	defer bridge.Close()
	editors := &subscribedEditors{recorder: &recorder{}}
	brought := make(chan struct{}, 1)
	bridge.Attach(Services{Editors: editors, Bring: func() { brought <- struct{}{} }})
	editors.changed(api.EditorEvent{Root: "local:c:/w"})
	editors.open(api.EditorOpen{Kind: api.EditorOpenObject, Profile: "p", Database: "d", Schema: "dbo", Name: "Orders"})
	batch := bridge.Events(context.Background(), 0, 0)
	if len(batch.Events) != 2 || !batch.Events[0].Editors || !batch.Events[1].Opens || len(batch.Opens) != 1 || batch.Opens[0].Open.Name != "Orders" {
		t.Fatalf("events: %+v", batch.Events)
	}
	select {
	case <-brought:
	case <-time.After(5 * time.Second):
		t.Fatal("the window was not brought forward")
	}
	bridge.Close()
	if editors.cancelled != 2 {
		t.Fatalf("closing the bridge stopped %d of 2 subscriptions", editors.cancelled)
	}
}

type subscribedEditors struct {
	*recorder
	changed   func(api.EditorEvent)
	open      func(api.EditorOpen) bool
	cancelled int
}

func (s *subscribedEditors) SubscribeEditors(fn func(api.EditorEvent)) (cancel func()) {
	s.changed = fn
	return func() { s.cancelled++ }
}

func (s *subscribedEditors) OnEditorOpen(fn func(api.EditorOpen) bool) (cancel func()) {
	s.open = fn
	return func() { s.cancelled++ }
}

// The window's first poll starts over, and so does the one after it lost
// contact. What an editor asked for before that is still there, once, and is
// gone when the window has taken it.
func TestAnEditorsRequestWaitsForTheWindow(t *testing.T) {
	const startOver = 9007199254740991 // contact.ts
	bridge := NewBridge(&recorder{}, Info{})
	defer bridge.Close()
	editors := &subscribedEditors{recorder: &recorder{}}
	bridge.Attach(Services{Editors: editors})
	preview := api.EditorOpen{Kind: api.EditorOpenPreview, Preview: &api.EditorPreview{Text: "SELECT 1"}}
	if !editors.open(preview) {
		t.Fatal("the request was refused")
	}
	for _, attempt := range []string{"the first", "one after a lost answer"} {
		batch := bridge.Events(context.Background(), startOver, 0)
		if !batch.Reset || len(batch.Opens) != 1 || batch.Opens[0].ID != 1 || batch.Opens[0].Open.Preview.Text != "SELECT 1" {
			t.Fatalf("%s poll: %+v", attempt, batch)
		}
	}
	if reply := bridge.Invoke(context.Background(), "tookEditorOpen", json.RawMessage(`{"id":1}`)); reply.Error != "" {
		t.Fatal(reply.Error)
	}
	if batch := bridge.Events(context.Background(), startOver, 0); len(batch.Opens) != 0 {
		t.Fatalf("taken, and there again: %+v", batch.Opens)
	}

	// More than a window could sensibly show are refused, and the editor hears it.
	for range mostOpens {
		editors.open(preview)
	}
	if editors.open(preview) {
		t.Error("one too many was accepted")
	}
	// Those that waited too long are forgotten.
	bridge.mu.Lock()
	for i := range bridge.opens {
		bridge.opens[i].at = time.Now().Add(-opensWithin - time.Second)
	}
	bridge.mu.Unlock()
	if batch := bridge.Events(context.Background(), startOver, 0); len(batch.Opens) != 0 {
		t.Errorf("too old, and still there: %d", len(batch.Opens))
	}
}
