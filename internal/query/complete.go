package query

import (
	"context"

	"troth/internal/api"
	"troth/internal/complete"
)

// CompleteQuery suggests what can stand at the cursor. A database that the gate
// would refuse is not suggested either.
func (e *Engine) CompleteQuery(ctx context.Context, id api.QueryID, wanted api.CompletionWanted) (api.Completion, error) {
	target, _, err := e.find(id)
	if err != nil {
		return api.Completion{}, err
	}
	e.mu.Unlock()
	held := e.host.Held(target.Ref.Profile)
	catalog := complete.Catalog{User: target.User, Dialect: target.dialect().Text()}
	for _, neighbour := range target.Neighbours {
		known := held[neighbour.ID]
		refused, _ := neighbourRefusal(target, neighbour.Name)
		catalog.Databases = append(catalog.Databases, complete.Database{
			Name: neighbour.Name, Own: neighbour.ID == target.Ref.ID, Refused: refused,
			Names: known.Names, Old: known.Old, OnlyVisible: known.OnlyVisible,
		})
	}
	return complete.At(wanted, catalog), nil
}
