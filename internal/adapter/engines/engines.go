// Package engines gives each connection the adapter of its engine.
package engines

import (
	"context"
	"fmt"

	m "troth/internal/model"
)

// Adapter opens a profile with the adapter registered for its engine. A profile
// of an engine that has none is refused; it is never tried with another.
type Adapter struct {
	byEngine map[string]m.Adapter
}

// New takes the adapters by engine id (model.EngineSQLServer and so on).
func New(byEngine map[string]m.Adapter) *Adapter {
	return &Adapter{byEngine: byEngine}
}

func (a *Adapter) Open(ctx context.Context, profile m.Profile, password string) (m.Conn, error) {
	engine, known := m.EngineOf(profile.Engine)
	adapter := a.byEngine[engine.ID]
	if !known || adapter == nil {
		return nil, &m.Error{Kind: m.ErrOther, Message: fmt.Sprintf("this version cannot connect to the engine %q", profile.Engine)}
	}
	return adapter.Open(ctx, profile, password)
}
