package core

import (
	"context"

	m "troth/internal/model"
)

// Engines lists the engines a connection can have. The window offers these
// and no others.
func (c *Core) Engines(ctx context.Context) []m.EngineInfo { return m.Engines() }
