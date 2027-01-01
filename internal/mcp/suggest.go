package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"troth/internal/api"
)

// suggest_sql: an assistant hands over an SQL text, and the person finds it
// waiting in Troth's window. Troth does nothing with the text: it is not run,
// checked or sent anywhere, and the assistant never learns what became of it.
// What waits is kept in memory only, and only while its database is shared.

const (
	maxSuggestedSQL    = 64 << 10 // bytes
	maxSuggestionTitle = 60       // characters, as for the two below
	maxSuggestionWhy   = 200
	maxAssistantName   = 60
	// mostSuggestions is how many wait at once, over all assistants, so that
	// none can flood the person.
	mostSuggestions = 10
)

const (
	suggestionOffered = "Offered to the user in Troth. Nothing has run, and nothing runs unless the user opens it and runs it. " +
		"Troth will not tell you whether they did, or the result; ask them."
	refusalSuggestionsFull = "The user has not looked at the earlier suggestions in Troth yet, so this one was not offered. Ask them to open Troth."
)

// suggestion is one SQL text that waits for the person.
type suggestion struct {
	view api.MCPSuggestion
	sql  string
	// identity is that of the database when the text was offered: under
	// another database of the same name it would mean something else.
	identity string
}

type suggestArgs struct {
	Database string `json:"database"`
	SQL      string `json:"sql"`
	Title    string `json:"title"`
	Why      string `json:"why"`
}

type suggestOut struct {
	Database string `json:"database"` // the handle
	Message  string `json:"message"`
}

// suggestSQL checks a suggestion. The hub keeps it only once the call has
// passed its last check; see Hub.call.
func suggestSQL(sc *scope, args json.RawMessage) outcome {
	var in suggestArgs
	if err := decodeArgs(args, maxSuggestionSize, &in); err != nil {
		return problem(err.Error())
	}
	e, refused := database(sc, in.Database)
	if refused != nil {
		return *refused
	}
	switch {
	case strings.TrimSpace(in.SQL) == "":
		return problem("Give the SQL text to suggest.", e)
	case len(in.SQL) > maxSuggestedSQL:
		return problem("The SQL text is larger than 64 KB. Suggest a shorter one.", e)
	}
	out := success(suggestOut{Database: e.handle, Message: suggestionOffered}, e)
	out.suggestion = &suggestion{sql: in.SQL, identity: e.held.Identity, view: api.MCPSuggestion{
		Profile: e.ref.Profile, Database: e.ref.Database,
		Title: oneLine(in.Title, maxSuggestionTitle), Why: oneLine(in.Why, maxSuggestionWhy)}}
	return out
}

// oneLine puts a text on one line of at most n characters. Invisible
// characters stay in it; the window shows them as escapes.
func oneLine(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	if characters := []rune(text); len(characters) > n {
		return string(characters[:n-1]) + "…"
	}
	return text
}

// keepSuggestion lets a suggestion wait for the person, or says why not.
func (h *Hub) keepSuggestion(s *session, offered suggestion) (refused string) {
	helds := h.structure.MCPDatabases()
	h.mu.Lock()
	defer h.mu.Unlock()
	shared := h.sharedLocked(helds)
	h.dropUnsharedLocked(shared)
	switch {
	case !isShared(shared, offered):
		return refusalNotShared // ended since the call was checked
	case len(h.suggestions) >= mostSuggestions:
		return refusalSuggestionsFull
	}
	h.lastSuggestion++
	offered.view.ID = api.MCPSuggestionID(fmt.Sprintf("q%d", h.lastSuggestion))
	offered.view.Assistant = oneLine(s.client, maxAssistantName)
	offered.view.At = h.now()
	h.suggestions = append(h.suggestions, offered)
	return ""
}

// sharedLocked is what assistants may see now: nothing while MCP is off.
func (h *Hub) sharedLocked(helds []api.MCPHeld) *scope {
	if !h.perm.Enabled || h.problem != "" {
		return newScope(nil, nil)
	}
	return newScope(h.perm.Databases, helds)
}

func isShared(shared *scope, one suggestion) bool {
	e, ok := shared.byRef[ref{one.view.Profile, one.view.Database}]
	return ok && e.held.Identity == one.identity
}

// dropUnsharedLocked forgets what was suggested for a database that is not
// shared any more. Whoever reads or adds suggestions calls it first.
func (h *Hub) dropUnsharedLocked(shared *scope) {
	h.suggestions = slices.DeleteFunc(h.suggestions, func(one suggestion) bool { return !isShared(shared, one) })
}

// waitingSuggestions are those the window may show, the oldest first.
func (h *Hub) waitingSuggestions(helds []api.MCPHeld) []api.MCPSuggestion {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.dropUnsharedLocked(h.sharedLocked(helds))
	waiting := make([]api.MCPSuggestion, 0, len(h.suggestions))
	for _, one := range h.suggestions {
		waiting = append(waiting, one.view)
	}
	return waiting
}

func (h *Hub) TakeMCPSuggestion(ctx context.Context, id api.MCPSuggestionID) (api.MCPSuggestedSQL, error) {
	helds := h.structure.MCPDatabases()
	h.mu.Lock()
	h.dropUnsharedLocked(h.sharedLocked(helds))
	at := slices.IndexFunc(h.suggestions, func(one suggestion) bool { return one.view.ID == id })
	if at < 0 {
		h.mu.Unlock()
		return api.MCPSuggestedSQL{}, errors.New("This suggestion is not there any more: it was opened or dismissed, or its database is no longer shared with assistants.")
	}
	taken := h.suggestions[at]
	h.suggestions = slices.Delete(h.suggestions, at, at+1)
	h.mu.Unlock()
	h.emit("suggestions")
	return api.MCPSuggestedSQL{MCPSuggestion: taken.view, SQL: taken.sql}, nil
}

func (h *Hub) DismissMCPSuggestions(ctx context.Context, ids []api.MCPSuggestionID) api.MCPState {
	h.mu.Lock()
	h.suggestions = slices.DeleteFunc(h.suggestions, func(one suggestion) bool { return slices.Contains(ids, one.view.ID) })
	h.mu.Unlock()
	h.emit("suggestions")
	return h.MCPState(ctx)
}
