package shell

import (
	"context"
	"errors"

	"troth/internal/api"
	m "troth/internal/model"
)

// The window's calls for AI assistants (api.MCP): the switch, the approved
// databases, the open sessions and the queries that assistants suggest. Every approval is one of these calls,
// made by the user in the window.

type (
	setMCPEnabledArgs struct {
		Enabled bool `json:"enabled"`
	}
	mcpDatabaseArgs struct {
		Profile  m.ProfileID  `json:"profile"`
		Database m.DatabaseID `json:"database"`
	}
	mcpSessionArgs struct {
		Session api.MCPSessionID `json:"session"`
	}
	mcpSuggestionArgs struct {
		Suggestion api.MCPSuggestionID `json:"suggestion"`
	}
	mcpSuggestionsArgs struct {
		Suggestions []api.MCPSuggestionID `json:"suggestions"`
	}
)

// errNoMCP is the answer when the MCP link did not start with the program.
var errNoMCP = errors.New("AI assistants cannot use Troth in this run: its MCP link did not start; Troth's log says why, and starting Troth again tries once more")

func init() {
	methods["mcpState"] = takes(func(ctx context.Context, b *Bridge, _ noArgs) (any, error) {
		hub, err := b.mcpService()
		if err != nil {
			return nil, err
		}
		return hub.MCPState(ctx), nil
	})
	methods["setMCPEnabled"] = takes(func(ctx context.Context, b *Bridge, args setMCPEnabledArgs) (any, error) {
		hub, err := b.mcpService()
		if err != nil {
			return nil, err
		}
		return hub.SetMCPEnabled(ctx, args.Enabled)
	})
	methods["approveMCPDatabase"] = takes(func(ctx context.Context, b *Bridge, args mcpDatabaseArgs) (any, error) {
		hub, err := b.mcpService()
		if err != nil {
			return nil, err
		}
		return hub.ApproveMCPDatabase(ctx, args.Profile, args.Database)
	})
	methods["revokeMCPDatabase"] = takes(func(ctx context.Context, b *Bridge, args mcpDatabaseArgs) (any, error) {
		hub, err := b.mcpService()
		if err != nil {
			return nil, err
		}
		return hub.RevokeMCPDatabase(ctx, args.Profile, args.Database)
	})
	methods["endMCPSession"] = takes(func(ctx context.Context, b *Bridge, args mcpSessionArgs) (any, error) {
		hub, err := b.mcpService()
		if err != nil {
			return nil, err
		}
		return nil, hub.EndMCPSession(ctx, args.Session)
	})
	methods["takeMCPSuggestion"] = takes(func(ctx context.Context, b *Bridge, args mcpSuggestionArgs) (any, error) {
		hub, err := b.mcpService()
		if err != nil {
			return nil, err
		}
		return hub.TakeMCPSuggestion(ctx, args.Suggestion)
	})
	methods["dismissMCPSuggestions"] = takes(func(ctx context.Context, b *Bridge, args mcpSuggestionsArgs) (any, error) {
		hub, err := b.mcpService()
		if err != nil {
			return nil, err
		}
		return hub.DismissMCPSuggestions(ctx, args.Suggestions), nil
	})
}

func (b *Bridge) mcpService() (api.MCP, error) {
	if hub := b.mcp(); hub != nil {
		return hub, nil
	}
	return nil, errNoMCP
}
