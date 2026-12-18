package query

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"troth/internal/api"
	m "troth/internal/model"
	"troth/internal/sqltext"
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
	kind    api.RowEditKind
	run     *run
	held    *result
	row     int // of held, for update and delete
	source  *origin
	dialect Dialect
	table   string // as the statements name it
	// change is the statement with its parameters, written so that the
	// answer counts the rows it touched (Dialect.Counted), which counted
	// reads.
	change  m.QueryBatch
	counted func(*editHeard) (int64, string)
	shown   string // the statement and its values, as the messages show it
	// key holds the values that find the row again afterwards, and identity
	// is the key column whose value the server gives, or -1.
	key      []keyValue
	identity int
	look     string // a SELECT of the row with literals, for the notice after a lost commit
	numbered int    // parameters written so far
}

type keyValue struct {
	column int // of the result
	text   string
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
	d := dialectOr(source.dialect)
	plan := &editPlan{kind: wanted.Kind, run: t.run, held: held, row: wanted.Row, source: source, identity: -1, dialect: d}
	plan.table = d.Table(source.database, source.view.Object.Schema, source.view.Object.Name)
	column := func(at int) string { return d.Text().Quote(source.columns[at].Name) }
	change := rowChange{table: plan.table}
	var params []m.QueryParameter
	switch wanted.Kind {
	case api.EditUpdate, api.EditDelete:
		if why := valuesMissing(held, wanted.Row, row, source.view.Key.Columns); why != "" {
			return nil, errors.New(strings.TrimSuffix(why, "."))
		}
		where, keyParams := plan.keyCondition(held, row)
		change.where = where
		if wanted.Kind == api.EditDelete {
			change.statement = fmt.Sprintf("DELETE FROM %s\nWHERE %s;", plan.table, where)
			params = keyParams
			break
		}
		values, err := plan.values(held, wanted.Values)
		if err != nil {
			return nil, err
		}
		var assignments []string
		for _, value := range values {
			assignments = append(assignments, column(value.column)+" = "+value.written)
		}
		change.statement = fmt.Sprintf("UPDATE %s\nSET %s\nWHERE %s;", plan.table, strings.Join(assignments, ", "), where)
		change.update = true
		params = append(values.params(), keyParams...)
		plan.keyAfter(values)
	case api.EditInsert:
		if why, _ := newColumns(source, held); why != "" {
			return nil, errors.New(strings.TrimSuffix(why, "."))
		}
		values, err := plan.values(held, wanted.Values)
		if err != nil {
			return nil, err
		}
		change.statement = fmt.Sprintf("INSERT INTO %s DEFAULT VALUES;", plan.table)
		if d.Text() == sqltext.MySQL {
			change.statement = fmt.Sprintf("INSERT INTO %s () VALUES ();", plan.table)
		}
		if len(values) > 0 {
			var names, written []string
			for _, value := range values {
				names, written = append(names, column(value.column)), append(written, value.written)
			}
			change.statement = fmt.Sprintf("INSERT INTO %s (%s)\nVALUES (%s);", plan.table, strings.Join(names, ", "), strings.Join(written, ", "))
		}
		change.insert = true
		params = values.params()
		plan.keyOfNew(values)
		if plan.identity >= 0 {
			change.identity = column(plan.key[plan.identity].column)
		}
	default:
		return nil, errors.New("there is no such change")
	}
	text, counted := d.Counted(change)
	plan.change, plan.counted = m.QueryBatch{Text: text, Parameters: params}, counted
	plan.shown = change.statement + valuesComment(d, params)
	plan.writeLook()
	return plan, nil
}

// cellValue is a new value for one column, ready to be sent.
type cellValue struct {
	column  int
	text    string
	written string            // as the statement has it
	param   *m.QueryParameter // nil for NULL and literals
	null    bool
}

type cellValues []cellValue

func (values cellValues) params() []m.QueryParameter {
	var params []m.QueryParameter
	for _, value := range values {
		if value.param != nil {
			params = append(params, *value.param)
		}
	}
	return params
}

// value writes one value of the change, the number-th of its kind (prefix).
func (p *editPlan) value(prefix string, number int, text, columnType string) (string, *m.QueryParameter) {
	p.numbered++
	return p.dialect.Value(p.dialect.ParameterName(prefix, number, p.numbered), text, columnType)
}

// values checks the new values of a change and returns how each is written.
func (p *editPlan) values(held *result, given []api.CellValue) (cellValues, error) {
	var values cellValues
	seen := map[string]bool{}
	for _, value := range given {
		if value.Column < 0 || value.Column >= len(held.columns) {
			return nil, errors.New("there is no such column")
		}
		why := ""
		if table := p.source.columns[value.Column]; table == nil {
			why = cellFixed(p.source, held, -1, value.Column)
		} else {
			why = p.source.columnFixed(table)
		}
		if why != "" {
			return nil, errors.New(strings.TrimSuffix(why, "."))
		}
		name := strings.ToLower(p.source.columns[value.Column].Name)
		if seen[name] {
			continue // the same column twice in the result
		}
		seen[name] = true
		if p.kind == api.EditUpdate && p.held.isCut(p.row, value.Column) {
			return nil, errors.New("this value is longer than what Troth holds, so it cannot be changed here")
		}
		if value.Null {
			if !p.source.columns[value.Column].Nullable {
				return nil, fmt.Errorf("%s does not take NULL", p.source.columns[value.Column].Name)
			}
			values = append(values, cellValue{column: value.Column, written: "NULL", null: true})
			continue
		}
		written, param := p.value("v", len(values)+1, value.Text, held.columns[value.Column].Type)
		values = append(values, cellValue{column: value.Column, text: value.Text, written: written, param: param})
	}
	if len(values) == 0 && p.kind == api.EditUpdate {
		return nil, errors.New("there is nothing to change")
	}
	return values, nil
}

// keyCondition finds the row by its whole key, with the values it has now.
func (p *editPlan) keyCondition(held *result, row []m.QueryValue) (string, []m.QueryParameter) {
	var conditions []string
	var params []m.QueryParameter
	for i, column := range p.source.view.Key.Columns {
		written, param := p.value("k", i+1, *row[column], held.columns[column].Type)
		conditions = append(conditions, p.dialect.Text().Quote(p.source.columns[column].Name)+" = "+written)
		if param != nil {
			params = append(params, *param)
		}
		p.key = append(p.key, keyValue{column: column, text: *row[column]})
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
				p.key[i].text = value.text
			}
		}
	}
}

// keyOfNew finds the key of a new row: from its values, or the identity
// value the server gives it.
func (p *editPlan) keyOfNew(values cellValues) {
	for _, column := range p.source.view.Key.Columns {
		found := false
		for _, value := range values {
			if strings.EqualFold(p.source.columns[value.column].Name, p.source.columns[column].Name) && !value.null {
				p.key = append(p.key, keyValue{column: column, text: value.text})
				found = true
			}
		}
		if !found && p.source.columns[column].Identity && p.identity < 0 {
			p.identity = len(p.key)
			p.key = append(p.key, keyValue{column: column})
			found = true
		}
		if !found {
			p.key = nil // the server makes up a value that Troth does not learn
			p.identity = -1
			return
		}
	}
}

// reread writes the SELECT that reads the row back by its key, with the
// identity value the server gave, if the key has one.
func (p *editPlan) reread(identity string) m.QueryBatch {
	if p.kind == api.EditDelete || len(p.key) == 0 {
		return m.QueryBatch{}
	}
	d := p.dialect
	var columns, conditions []string
	var params []m.QueryParameter
	seen := map[string]bool{}
	for _, column := range p.source.columns {
		if column != nil && !seen[strings.ToLower(column.Name)] {
			seen[strings.ToLower(column.Name)] = true
			columns = append(columns, d.Text().Quote(column.Name))
		}
	}
	for i, key := range p.key {
		text := key.text
		if i == p.identity {
			text = identity
		}
		written, param := d.Value(d.ParameterName("k", i+1, i+1), text, p.held.columns[key.column].Type)
		conditions = append(conditions, d.Text().Quote(p.source.columns[key.column].Name)+" = "+written)
		if param != nil {
			params = append(params, *param)
		}
	}
	text := fmt.Sprintf("SELECT %s\nFROM %s\nWHERE %s;", strings.Join(columns, ", "), p.table, strings.Join(conditions, " AND "))
	return m.QueryBatch{Text: text, Parameters: params}
}

// writeLook writes the SELECT of the row with literals, for the notice after
// a lost commit.
func (p *editPlan) writeLook() {
	if p.kind == api.EditDelete || len(p.key) == 0 || p.identity >= 0 {
		return
	}
	var literal []string
	for _, key := range p.key {
		name := p.dialect.Text().Quote(p.source.columns[key.column].Name)
		literal = append(literal, name+" = "+p.dialect.Literal(key.text, p.held.columns[key.column].Type))
	}
	p.look = fmt.Sprintf("-- The row that the change was about.\nSELECT *\nFROM %s\nWHERE %s;\n", p.table, strings.Join(literal, " AND "))
}

// valuesComment writes the values of a change after it, as SQL would.
func valuesComment(d Dialect, params []m.QueryParameter) string {
	if len(params) == 0 {
		return ""
	}
	var shown []string
	for _, param := range params {
		shown = append(shown, d.Shown(param.Name)+" = "+shortLiteral(d, param))
	}
	// A value can hold a line break, which would end the comment.
	return "\n-- " + strings.NewReplacer("\r", `\r`, "\n", `\n`).Replace(strings.Join(shown, ", "))
}

const longestShownValue = 200

func shortLiteral(d Dialect, param m.QueryParameter) string {
	text := param.Text
	if utf8.RuneCountInString(text) > longestShownValue {
		text = string([]rune(text)[:longestShownValue]) + "…"
	}
	text = strings.ReplaceAll(text, "'", "''")
	switch {
	case param.Kind == m.ParamBytes:
		return "0x" + text
	case param.Kind == m.ParamNText && d.Text().IsTSQL():
		return "N'" + text + "'"
	}
	return "'" + text + "'"
}
