package query

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"troth/internal/api"
	"troth/internal/dialect/tsql"
	m "troth/internal/model"
)

// Changing a row of a result whose table and key are proven (source.go). The
// change runs on the tab's own session, under its transaction mode, and passes
// the same gate as the user's text. It changes one row or nothing: the change
// is made inside a transaction or after a savepoint, and anything but exactly
// one row is undone. The result on screen stays; the row is read back and
// shown as the server now has it.

const savepointName = "troth_edit"

// editPlan is a change, written out before anything is sent.
type editPlan struct {
	kind   api.RowEditKind
	run    *run
	held   *result
	row    int // of held, for update and delete
	source *origin
	// change is the statement with its parameters, followed by a SELECT of the
	// rows it changed and, for an insert, the identity value it made.
	change m.QueryBatch
	shown  string // the statement and its values, as the messages show it
	// reread reads the row back by its key; key holds the key's values, and
	// identity is the key column whose value the server gives, or -1.
	reread   string
	key      []keyValue
	identity int
	look     string // a SELECT of the row with literals, for the notice after a lost commit
}

type keyValue struct {
	column int // of the result
	param  m.QueryParameter
}

// EditRow checks a change and starts it.
func (e *Engine) EditRow(ctx context.Context, id api.QueryID, wanted api.RowEdit) (api.QueryView, error) {
	target, tab, err := e.find(id)
	if err != nil {
		return api.QueryView{}, err
	}
	defer e.mu.Unlock()
	if err := tab.mustBeFree(); err != nil {
		return tab.view(e, target), err
	}
	if tab.busy != idle {
		return tab.view(e, target), errors.New("Troth is still asking the server about this login; try again in a moment")
	}
	if right := e.right(target); !right.Allow {
		return tab.view(e, target), errors.New(strings.TrimSuffix(right.Reason, "."))
	}
	plan, err := tab.planEdit(wanted)
	if err != nil {
		return tab.view(e, target), err
	}
	// The database may have become read-only since the run.
	if why := fixedWhy(plan.source.view.Object, plan.source.view.Key, neighbourOf(target, plan.source.view.Database), target); why != "" {
		return tab.view(e, target), errors.New(strings.TrimSuffix(why, "."))
	}
	editCtx, cancel := context.WithCancel(e.root)
	tab.busy, tab.cancel = editing, cancel
	plan.run.editing = editWords[plan.kind] + " " + plan.source.shown()
	e.work.Go(func() {
		defer cancel()
		e.applyEdit(editCtx, tab, plan)
		e.finishEdit(tab, plan.run)
	})
	return tab.view(e, target), nil
}

func neighbourOf(target Target, id m.DatabaseID) Neighbour {
	for _, neighbour := range target.Neighbours {
		if neighbour.ID == id {
			return neighbour
		}
	}
	return Neighbour{ID: id, Unusable: "This database is no longer in the list."}
}

var editWords = map[api.RowEditKind]string{api.EditUpdate: "Changing a row of", api.EditDelete: "Deleting a row of", api.EditInsert: "Adding a row to"}

// planEdit writes the statements of a change. The caller holds e.mu.
func (t *tab) planEdit(wanted api.RowEdit) (*editPlan, error) {
	held, row, err := t.heldRow(wanted.RowWanted, wanted.Kind != api.EditInsert)
	if err != nil {
		return nil, err
	}
	source := held.origin
	switch {
	case source == nil:
		return nil, errors.New(strings.TrimSuffix(held.noSource, "."))
	case source.view.Fixed != "":
		return nil, errors.New(strings.TrimSuffix(source.view.Fixed, "."))
	}
	plan := &editPlan{kind: wanted.Kind, run: t.run, held: held, row: wanted.Row, source: source, identity: -1}
	table := tsql.FullName(source.database, source.view.Object.Schema, source.view.Object.Name)
	var statement string
	var params []m.QueryParameter
	switch wanted.Kind {
	case api.EditUpdate, api.EditDelete:
		if why := valuesMissing(held, wanted.Row, row, source.view.Key.Columns); why != "" {
			return nil, errors.New(strings.TrimSuffix(why, "."))
		}
		where, keyParams := plan.keyCondition(held, row)
		if wanted.Kind == api.EditDelete {
			statement = fmt.Sprintf("DELETE FROM %s\nWHERE %s;", table, where)
			params = keyParams
			break
		}
		sets, values, err := plan.values(held, wanted.Values, "v")
		if err != nil {
			return nil, err
		}
		var assignments []string
		for i, value := range values {
			assignments = append(assignments, tsql.QuoteIdent(source.columns[value.column].Name)+" = "+sets[i])
		}
		statement = fmt.Sprintf("UPDATE %s\nSET %s\nWHERE %s;", table, strings.Join(assignments, ", "), where)
		params = append(values.params(), keyParams...)
		plan.keyAfter(values)
	case api.EditInsert:
		if why, _ := newColumns(source, held); why != "" {
			return nil, errors.New(strings.TrimSuffix(why, "."))
		}
		sets, values, err := plan.values(held, wanted.Values, "v")
		if err != nil {
			return nil, err
		}
		statement = fmt.Sprintf("INSERT INTO %s DEFAULT VALUES;", table)
		if len(values) > 0 {
			var names []string
			for _, value := range values {
				names = append(names, tsql.QuoteIdent(source.columns[value.column].Name))
			}
			statement = fmt.Sprintf("INSERT INTO %s (%s)\nVALUES (%s);", table, strings.Join(names, ", "), strings.Join(sets, ", "))
		}
		params = values.params()
		plan.keyOfNew(values)
	default:
		return nil, errors.New("there is no such change")
	}
	plan.change = m.QueryBatch{Text: statement + "\nSELECT @@ROWCOUNT AS [rows], SCOPE_IDENTITY() AS [id];", Parameters: params}
	plan.shown = statement + valuesComment(params)
	plan.writeReread(table)
	return plan, nil
}

// cellValue is a new value for one column, ready to be sent.
type cellValue struct {
	column int
	param  m.QueryParameter
	null   bool
}

type cellValues []cellValue

func (values cellValues) params() []m.QueryParameter {
	var params []m.QueryParameter
	for _, value := range values {
		if !value.null {
			params = append(params, value.param)
		}
	}
	return params
}

// values checks the new values of a change and returns how each is written.
func (p *editPlan) values(held *result, given []api.CellValue, prefix string) ([]string, cellValues, error) {
	var written []string
	var values cellValues
	seen := map[string]bool{}
	for _, value := range given {
		if value.Column < 0 || value.Column >= len(held.columns) {
			return nil, nil, errors.New("there is no such column")
		}
		why := ""
		if table := p.source.columns[value.Column]; table == nil {
			why = cellFixed(p.source, held, -1, value.Column)
		} else {
			why = columnFixed(table)
		}
		if why != "" {
			return nil, nil, errors.New(strings.TrimSuffix(why, "."))
		}
		name := strings.ToLower(p.source.columns[value.Column].Name)
		if seen[name] {
			continue // the same column twice in the result
		}
		seen[name] = true
		if p.kind == api.EditUpdate && p.held.isCut(p.row, value.Column) {
			return nil, nil, errors.New("this value is longer than what Troth holds, so it cannot be changed here")
		}
		if value.Null {
			if !p.source.columns[value.Column].Nullable {
				return nil, nil, fmt.Errorf("%s does not take NULL", p.source.columns[value.Column].Name)
			}
			written = append(written, "NULL")
			values = append(values, cellValue{column: value.Column, null: true})
			continue
		}
		expression, param := asParameter(fmt.Sprintf("%s%d", prefix, len(values)+1), value.Text, held.columns[value.Column].Type)
		written = append(written, expression)
		values = append(values, cellValue{column: value.Column, param: param})
	}
	if len(values) == 0 && p.kind == api.EditUpdate {
		return nil, nil, errors.New("there is nothing to change")
	}
	return written, values, nil
}

// asParameter sends a value as text, which the server converts to the
// column's type where it meets it. Two kinds of column need help: bytes are
// read from their 0x... text, and datetime is written in the one form that
// every language of a session reads alike.
func asParameter(name, text, columnType string) (string, m.QueryParameter) {
	expression := "@" + name
	switch {
	case tsql.IsBytesType(columnType):
		expression = "CONVERT(varbinary(max), @" + name + ", 1)"
	case tsql.IsOldDateType(columnType):
		text = tsql.DateText(text)
	}
	kind := m.ParamNText
	switch tsql.BaseType(columnType) {
	case "char", "varchar", "text":
		if isASCII(text) {
			kind = m.ParamText // so that an index of the column can be used
		}
	}
	return expression, m.QueryParameter{Name: name, Kind: kind, Text: text}
}

// keyCondition finds the row by its whole key, with the values it has now.
func (p *editPlan) keyCondition(held *result, row []m.QueryValue) (string, []m.QueryParameter) {
	var conditions []string
	var params []m.QueryParameter
	for i, column := range p.source.view.Key.Columns {
		expression, param := asParameter(fmt.Sprintf("k%d", i+1), *row[column], held.columns[column].Type)
		conditions = append(conditions, tsql.QuoteIdent(p.source.columns[column].Name)+" = "+expression)
		params = append(params, param)
		p.key = append(p.key, keyValue{column: column, param: param})
	}
	return strings.Join(conditions, " AND "), params
}

// keyAfter puts new values of key columns in the key that reads the row back.
func (p *editPlan) keyAfter(values cellValues) {
	for i, key := range p.key {
		for _, value := range values {
			if strings.EqualFold(p.source.columns[value.column].Name, p.source.columns[key.column].Name) {
				if value.null {
					p.key = nil // a key of NULL finds nothing
					return
				}
				param := value.param
				param.Name = key.param.Name
				p.key[i].param = param
			}
		}
	}
}

// keyOfNew finds the key of a new row: from its values, or the identity
// value the server gives it.
func (p *editPlan) keyOfNew(values cellValues) {
	for i, column := range p.source.view.Key.Columns {
		name := fmt.Sprintf("k%d", i+1)
		found := false
		for _, value := range values {
			if strings.EqualFold(p.source.columns[value.column].Name, p.source.columns[column].Name) && !value.null {
				param := value.param
				param.Name = name
				p.key = append(p.key, keyValue{column: column, param: param})
				found = true
			}
		}
		if !found && p.source.columns[column].Identity && p.identity < 0 {
			p.identity = len(p.key)
			p.key = append(p.key, keyValue{column: column, param: m.QueryParameter{Name: name, Kind: m.ParamDecimal}})
			found = true
		}
		if !found {
			p.key = nil // the server makes up a value that Troth does not learn
			return
		}
	}
}

// writeReread writes the SELECT that reads the row back by its key, and the
// same with literals for the notice after a lost commit.
func (p *editPlan) writeReread(table string) {
	if p.kind == api.EditDelete || len(p.key) == 0 {
		return
	}
	var columns, conditions, literal []string
	seen := map[string]bool{}
	for _, column := range p.source.columns {
		if column != nil && !seen[strings.ToLower(column.Name)] {
			seen[strings.ToLower(column.Name)] = true
			columns = append(columns, tsql.QuoteIdent(column.Name))
		}
	}
	for _, key := range p.key {
		columnType := p.held.columns[key.column].Type
		name := tsql.QuoteIdent(p.source.columns[key.column].Name)
		expression, _ := asParameter(key.param.Name, "", columnType)
		conditions = append(conditions, name+" = "+expression)
		literal = append(literal, name+" = "+tsql.Literal(key.param.Text, columnType))
	}
	p.reread = fmt.Sprintf("SELECT %s\nFROM %s\nWHERE %s;", strings.Join(columns, ", "), table, strings.Join(conditions, " AND "))
	if p.identity < 0 {
		p.look = fmt.Sprintf("-- The row that the change was about.\nSELECT *\nFROM %s\nWHERE %s;\n", table, strings.Join(literal, " AND "))
	}
}

// valuesComment writes the values of a change after it, as SQL would.
func valuesComment(params []m.QueryParameter) string {
	if len(params) == 0 {
		return ""
	}
	var shown []string
	for _, param := range params {
		shown = append(shown, "@"+param.Name+" = "+shortLiteral(param))
	}
	// A value can hold a line break, which would end the comment.
	return "\n-- " + strings.NewReplacer("\r", `\r`, "\n", `\n`).Replace(strings.Join(shown, ", "))
}

const longestShownValue = 200

func shortLiteral(param m.QueryParameter) string {
	text := param.Text
	if utf8.RuneCountInString(text) > longestShownValue {
		text = string([]rune(text)[:longestShownValue]) + "…"
	}
	text = strings.ReplaceAll(text, "'", "''")
	if param.Kind == m.ParamText {
		return "'" + text + "'"
	}
	return "N'" + text + "'"
}
