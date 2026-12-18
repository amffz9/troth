package query

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"troth/internal/api"
	"troth/internal/dialect/tsql"
	m "troth/internal/model"
)

// What can be done with one row of a result whose table is proven
// (source.go): follow a foreign key from it, and change it.

var errRowGone = errors.New("this row is no longer held; run the query again")

// heldRow returns a held row and its result. The caller holds e.mu.
func (t *tab) heldRow(wanted api.RowWanted, needRow bool) (*result, []m.QueryValue, error) {
	if t.run == nil || t.run.number != wanted.Run || wanted.Result < 0 || wanted.Result >= len(t.run.results) {
		return nil, nil, errRowGone
	}
	held := t.run.results[wanted.Result]
	if !needRow {
		return held, nil, nil
	}
	if wanted.Row < 0 || wanted.Row >= len(held.rows) {
		return nil, nil, errRowGone
	}
	return held, held.rows[wanted.Row], nil
}

// isCut reports a value of the row that is longer than what is held.
func (r *result) isCut(row, column int) bool {
	return slices.ContainsFunc(r.cut, func(cut api.CutValue) bool { return cut.Row == row && cut.Column == column })
}

func (e *Engine) RowActions(ctx context.Context, id api.QueryID, wanted api.RowWanted) (api.RowActions, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	tab, ok := e.tabs[id]
	if !ok {
		return api.RowActions{}, errNoQuery
	}
	// Row -1 asks about the result alone, such as whether a row can be added
	// to one that has none.
	hasRow := wanted.Row != -1
	held, row, err := tab.heldRow(wanted, hasRow)
	if err != nil {
		return api.RowActions{}, err
	}
	actions := api.RowActions{Links: []api.RowLink{}, Cells: make([]string, len(held.columns)), New: []api.NewColumn{}}
	source := held.origin
	if source == nil {
		why := held.noSource
		if why == "" {
			why = "Troth does not know which table these rows are of."
		}
		actions.Change, actions.Delete, actions.Add = why, why, why
		for i := range actions.Cells {
			actions.Cells[i] = why
		}
		return actions, nil
	}
	if !hasRow {
		noRow := "No row is marked."
		actions.Change, actions.Delete, actions.Add = noRow, noRow, source.view.Fixed
		for i := range actions.Cells {
			actions.Cells[i] = noRow
		}
		if actions.Add == "" {
			actions.Add, actions.New = newColumns(source, held)
		}
		return actions, nil
	}
	for i, link := range source.view.Links {
		shown := api.RowLink{Link: i, Label: link.Label, Off: link.Off}
		if shown.Off == "" {
			shown.Off = valuesMissing(held, wanted.Row, row, keyColumns(source, i))
		}
		actions.Links = append(actions.Links, shown)
	}
	keyWhy := source.view.Fixed
	if keyWhy == "" {
		keyWhy = valuesMissing(held, wanted.Row, row, source.view.Key.Columns)
	}
	actions.Change, actions.Delete, actions.Add = keyWhy, keyWhy, source.view.Fixed
	for column := range held.columns {
		actions.Cells[column] = keyWhy
		if keyWhy == "" {
			actions.Cells[column] = cellFixed(source, held, wanted.Row, column)
		}
	}
	if actions.Add == "" {
		actions.Add, actions.New = newColumns(source, held)
	}
	return actions, nil
}

// keyColumns returns the result's columns that a link needs the values of.
func keyColumns(source *origin, link int) []int {
	edge := source.links[link]
	own := edge.From.Columns
	if !source.view.Links[link].Out {
		own = edge.To.Columns
	}
	at, _ := positions(source.view.Columns, own)
	return at
}

// valuesMissing says why the values of some columns of a row cannot find a
// row, or returns "".
func valuesMissing(held *result, index int, row []m.QueryValue, columns []int) string {
	for _, column := range columns {
		switch {
		case row[column] == nil:
			return fmt.Sprintf("%s is NULL in this row, so it leads to no row.", held.columns[column].Name)
		case held.isCut(index, column):
			return fmt.Sprintf("The value of %s is longer than what Troth holds.", held.columns[column].Name)
		}
	}
	return ""
}

// cellFixed says why one value of a row cannot be changed, or returns "".
func cellFixed(source *origin, held *result, row, column int) string {
	table := source.columns[column]
	switch {
	case table == nil:
		return fmt.Sprintf("%s is not read straight from %s.", nameOrNumber(held, column), source.shown())
	case held.isCut(row, column):
		return "This value is longer than what Troth holds, so it cannot be changed here."
	}
	return columnFixed(table)
}

// columnFixed says why the server does not take a value for a column.
func columnFixed(column *m.OutlineColumn) string {
	switch base := tsql.BaseType(column.Type); {
	case column.Identity:
		return fmt.Sprintf("%s is an identity column; the server gives its values.", column.Name)
	case column.Computed:
		return fmt.Sprintf("%s is computed from other columns.", column.Name)
	case base == "timestamp" || base == "rowversion":
		return fmt.Sprintf("%s changes by itself with every change of the row.", column.Name)
	case base == "sql_variant" || base == "hierarchyid" || base == "geometry" || base == "geography":
		return fmt.Sprintf("Troth cannot write a value of type %s back.", base)
	}
	return ""
}

func nameOrNumber(held *result, column int) string {
	if name := held.columns[column].Name; name != "" {
		return name
	}
	return fmt.Sprintf("Column %d", column+1)
}

func (o *origin) shown() string { return o.view.Object.Schema + "." + o.view.Object.Name }

// newColumns lists the columns that a new row can be given. A row can only be
// added where it can be shown: when every column of the result is the
// table's.
func newColumns(source *origin, held *result) (string, []api.NewColumn) {
	columns := []api.NewColumn{}
	for i, table := range source.columns {
		if table == nil {
			return fmt.Sprintf("Not every column of the result is a column of %s, so a new row could not be shown in it.", source.shown()), []api.NewColumn{}
		}
		if columnFixed(table) == "" && !slices.ContainsFunc(columns, func(c api.NewColumn) bool { return c.Name == table.Name }) {
			columns = append(columns, api.NewColumn{Column: i, Name: table.Name, Type: held.columns[i].Type, Nullable: table.Nullable, Default: table.HasDefault})
		}
	}
	return "", columns
}

// FollowKey writes a SELECT of the rows that a foreign key leads to from a
// row, with the row's values as literals.
func (e *Engine) FollowKey(ctx context.Context, id api.QueryID, wanted api.FollowWanted) (api.FollowedKey, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	tab, ok := e.tabs[id]
	if !ok {
		return api.FollowedKey{}, errNoQuery
	}
	held, row, err := tab.heldRow(wanted.RowWanted, true)
	if err != nil {
		return api.FollowedKey{}, err
	}
	source := held.origin
	if source == nil || wanted.Link < 0 || wanted.Link >= len(source.links) {
		return api.FollowedKey{}, errors.New("this result has no such foreign key")
	}
	link := source.view.Links[wanted.Link]
	if link.Off != "" {
		return api.FollowedKey{}, errors.New(strings.TrimSuffix(link.Off, "."))
	}
	own := keyColumns(source, wanted.Link)
	if why := valuesMissing(held, wanted.Row, row, own); why != "" {
		return api.FollowedKey{}, errors.New(strings.TrimSuffix(why, "."))
	}
	edge := source.links[wanted.Link]
	table, columns := edge.To, edge.To.Columns
	if !link.Out {
		table, columns = edge.From, edge.From.Columns
	}
	var conditions []string
	for i, column := range own {
		conditions = append(conditions, fmt.Sprintf("%s = %s", tsql.QuoteIdent(columns[i]), tsql.Literal(*row[column], held.columns[column].Type)))
	}
	// Names can hold line breaks, which would end the comment.
	comment := strings.NewReplacer("\r", " ", "\n", " ").Replace(link.Label + ", from a row of " + source.shown())
	text := fmt.Sprintf("-- %s\nSELECT *\nFROM %s\nWHERE %s;\n", comment,
		tsql.Qualified(table.Schema, table.Name), strings.Join(conditions, "\n  AND "))
	return api.FollowedKey{Profile: tab.profile, Database: source.view.Database, Title: table.Schema + "." + table.Name, Text: text}, nil
}
