package shell

import (
	"context"
	"testing"

	"troth/internal/api"
	m "troth/internal/model"
)

// The recorder's MCP methods (bridge_mcp.go). See recorder_test.go.

var _ api.MCP = (*recorder)(nil)

func (r *recorder) MCPState(context.Context) api.MCPState {
	_ = r.note("MCPState")
	return api.MCPState{Problem: "MCPState"}
}

func (r *recorder) SetMCPEnabled(_ context.Context, enabled bool) (api.MCPState, error) {
	return api.MCPState{Problem: "SetMCPEnabled"}, r.note("SetMCPEnabled", enabled)
}

func (r *recorder) ApproveMCPDatabase(_ context.Context, id m.ProfileID, db m.DatabaseID) (api.MCPState, error) {
	return api.MCPState{Problem: "ApproveMCPDatabase"}, r.note("ApproveMCPDatabase", id, db)
}

func (r *recorder) RevokeMCPDatabase(_ context.Context, id m.ProfileID, db m.DatabaseID) (api.MCPState, error) {
	return api.MCPState{Problem: "RevokeMCPDatabase"}, r.note("RevokeMCPDatabase", id, db)
}

func (r *recorder) EndMCPSession(_ context.Context, id api.MCPSessionID) error {
	return r.note("EndMCPSession", id)
}

func (r *recorder) TakeMCPSuggestion(_ context.Context, id api.MCPSuggestionID) (api.MCPSuggestedSQL, error) {
	return api.MCPSuggestedSQL{SQL: "TakeMCPSuggestion"}, r.note("TakeMCPSuggestion", id)
}

func (r *recorder) DismissMCPSuggestions(_ context.Context, ids []api.MCPSuggestionID) api.MCPState {
	_ = r.note("DismissMCPSuggestions", ids)
	return api.MCPState{Problem: "DismissMCPSuggestions"}
}

func (r *recorder) SubscribeMCP(func(api.MCPEvent)) (cancel func()) { return func() {} }

func init() {
	for name, c := range map[string]dispatchCase{
		"mcpState":              {args: `null`, call: "MCPState()", reply: `"problem":"MCPState"`},
		"setMCPEnabled":         {args: `{"enabled":true}`, call: "SetMCPEnabled(true)", reply: `"problem":"SetMCPEnabled"`, fails: true},
		"approveMCPDatabase":    {args: `{"profile":"p","database":"d"}`, call: "ApproveMCPDatabase(p, d)", reply: `"problem":"ApproveMCPDatabase"`, fails: true},
		"revokeMCPDatabase":     {args: `{"profile":"p","database":"d"}`, call: "RevokeMCPDatabase(p, d)", reply: `"problem":"RevokeMCPDatabase"`, fails: true},
		"endMCPSession":         {args: `{"session":"s1"}`, call: "EndMCPSession(s1)", fails: true},
		"takeMCPSuggestion":     {args: `{"suggestion":"q1"}`, call: "TakeMCPSuggestion(q1)", reply: `"sql":"TakeMCPSuggestion"`, fails: true},
		"dismissMCPSuggestions": {args: `{"suggestions":["q1","q2"]}`, call: "DismissMCPSuggestions([q1 q2])", reply: `"problem":"DismissMCPSuggestions"`},
	} {
		dispatchCases[name] = c
	}
}

// Without an MCP link every MCP call says why, and none reaches anything.
func TestMCPCallsWithoutTheLink(t *testing.T) {
	bridge := NewBridge(&recorder{}, Info{})
	defer bridge.Close()
	for _, name := range []string{"mcpState", "setMCPEnabled", "approveMCPDatabase", "revokeMCPDatabase", "endMCPSession", "takeMCPSuggestion", "dismissMCPSuggestions"} {
		if reply := bridge.Invoke(context.Background(), name, nil); reply.Error != errNoMCP.Error() || reply.Value != nil {
			t.Errorf("%s without the link: %+v", name, reply)
		}
	}
}

// A change of the MCP state reaches the window as an event of its own.
func TestMCPEventsReachTheWindow(t *testing.T) {
	bridge := NewBridge(&recorder{}, Info{})
	defer bridge.Close()
	hub := &subscribedMCP{recorder: &recorder{}}
	bridge.Attach(Services{MCP: hub})
	hub.fn(api.MCPEvent{Reason: "sessions"})
	batch := bridge.Events(context.Background(), 0, 0)
	if len(batch.Events) != 1 || !batch.Events[0].MCP || batch.Events[0].Event.Profile != "" {
		t.Fatalf("events: %+v", batch.Events)
	}
	bridge.Close()
	if !hub.cancelled {
		t.Fatal("closing the bridge did not stop listening to MCP")
	}
}

type subscribedMCP struct {
	*recorder
	fn        func(api.MCPEvent)
	cancelled bool
}

func (s *subscribedMCP) SubscribeMCP(fn func(api.MCPEvent)) (cancel func()) {
	s.fn = fn
	return func() { s.cancelled = true }
}
