package query

import (
	"slices"

	"troth/internal/complete"
	m "troth/internal/model"
)

// EditorCatalog is the catalog an editor may complete from: the target's own
// database and the databases in also, nothing else of the connection. Which of
// them may be offered follows the same rule as a query tab of target
// (neighbourRefusal), so an editor never gets a name a tab would refuse.
func EditorCatalog(target Target, held map[m.DatabaseID]Held, also []m.DatabaseID) complete.Catalog {
	catalog := complete.Catalog{User: target.User, Dialect: target.dialect().Text()}
	for _, neighbour := range target.Neighbours {
		own := neighbour.ID == target.Ref.ID
		if !own && !slices.Contains(also, neighbour.ID) {
			continue
		}
		known := held[neighbour.ID]
		refused, _ := neighbourRefusal(target, neighbour.Name)
		catalog.Databases = append(catalog.Databases, complete.Database{
			Name: neighbour.Name, Own: own, Refused: refused,
			Names: known.Names, Old: known.Old, OnlyVisible: known.OnlyVisible,
		})
	}
	return catalog
}
