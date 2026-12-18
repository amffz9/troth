package mcp

import (
	"context"

	"troth/internal/api"
	m "troth/internal/model"
)

// Structure is what the hub needs of the core. Every method answers from what
// is held and does no I/O: Names and Object are the window's held views (not
// LoadNames, OpenObject or Source, which read). *core.Core and
// *fakecore.Fake implement it.
type Structure interface {
	MCPDatabases() []api.MCPHeld
	Names(ctx context.Context, id m.ProfileID, db m.DatabaseID) (api.NamesView, error)
	Object(ctx context.Context, id m.ProfileID, key m.ObjectKey) (api.ObjectView, error)
	MCPEdges(id m.ProfileID, db m.DatabaseID) ([]m.Edge, error)
	MCPOutline(id m.ProfileID, key m.ObjectKey) (m.Outline, bool)
	MCPSearch(query string, limit int, allow func(m.ProfileID, m.DatabaseID) bool) api.SearchView
	Subscribe(fn func(api.Event)) (cancel func())
}
