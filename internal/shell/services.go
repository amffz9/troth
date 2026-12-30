package shell

import (
	"context"
	"log/slog"

	"troth/internal/api"
	"troth/internal/update"
)

// Updates asks whether a newer Troth exists and shows where to get it.
type Updates interface {
	CheckForUpdate(ctx context.Context) (update.Status, error)
	OpenReleasePage() error
}

// Services are the parts of the program beside the core that the window
// manages: the editor link's approvals, the MCP switch and the check for a
// newer version. Each may be nil, when its link could not start or the run
// has none; the calls for it then say so.
type Services struct {
	Editors api.Editors
	MCP     api.MCP
	Updates Updates
	// Bring brings the window forward, for an editor that asks Troth to show
	// something. Nil without a desktop window.
	Bring func()
	// ShowTraySettings opens the system's settings of the notification area.
	// Nil without a desktop window.
	ShowTraySettings func() error
	// Background and SignIn are for bridge_background.go.
	Background BackgroundSettings
	SignIn     SignIn
	// Log receives a call that failed inside the program (panic.go). Never
	// what a server or the user wrote.
	Log *slog.Logger
}

// Attach gives the bridge the services and passes their changes to the
// window as events of their own. Call it before the window asks, once for
// each service.
func (b *Bridge) Attach(s Services) {
	var cancels []func()
	if s.Editors != nil {
		cancels = append(cancels,
			s.Editors.SubscribeEditors(func(api.EditorEvent) { b.add(seqEvent{Editors: true}) }),
			s.Editors.OnEditorOpen(func(open api.EditorOpen) bool {
				if !b.wantOpened(open) {
					return false
				}
				b.mu.Lock()
				bring := b.services.Bring
				b.mu.Unlock()
				if bring != nil {
					go bring() // it is kept first, so the window finds it when it comes forward
				}
				return true
			}))
	}
	if s.MCP != nil {
		cancels = append(cancels, s.MCP.SubscribeMCP(func(api.MCPEvent) { b.add(seqEvent{MCP: true}) }))
	}
	b.mu.Lock()
	// Each call adds what it names, so the parts of a program can be
	// attached one by one.
	if s.Editors != nil {
		b.services.Editors = s.Editors
	}
	if s.MCP != nil {
		b.services.MCP = s.MCP
	}
	if s.Updates != nil {
		b.services.Updates = s.Updates
	}
	if s.Bring != nil {
		b.services.Bring = s.Bring
	}
	if s.ShowTraySettings != nil {
		b.services.ShowTraySettings = s.ShowTraySettings
	}
	if s.Background != nil {
		b.services.Background = s.Background
	}
	if s.SignIn != nil {
		b.services.SignIn = s.SignIn
	}
	if s.Log != nil {
		b.services.Log = s.Log
	}
	b.serviceCancels = append(b.serviceCancels, cancels...)
	b.mu.Unlock()
}

// editors and mcp return the attached services, or nil.
func (b *Bridge) editors() api.Editors {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.services.Editors
}

func (b *Bridge) mcp() api.MCP {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.services.MCP
}

func (b *Bridge) updates() Updates {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.services.Updates
}
