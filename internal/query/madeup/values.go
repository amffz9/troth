package madeup

import (
	"strconv"
	"strings"

	m "troth/internal/model"
	"troth/internal/sqltext"
)

// withValues writes a batch's parameters into its text as literals. A server
// never sees them so; this one only plays it.
func withValues(batch m.QueryBatch) string {
	if len(batch.Parameters) == 0 {
		return batch.Text
	}
	values := map[string]string{}
	for _, parameter := range batch.Parameters {
		values[strings.ToLower(parameter.Name)] = literal(parameter)
	}
	var text strings.Builder
	at := 0
	for _, token := range sqltext.Tokens(batch.Text) {
		value, ok := values[strings.ToLower(strings.TrimPrefix(token.Text, "@"))]
		if token.Kind != sqltext.Variable || !ok {
			continue
		}
		text.WriteString(batch.Text[at:token.Start])
		text.WriteString(value)
		at = token.End
	}
	text.WriteString(batch.Text[at:])
	return text.String()
}

func literal(parameter m.QueryParameter) string {
	switch parameter.Kind {
	case m.ParamNull:
		return "NULL"
	case m.ParamInteger, m.ParamFloat:
		return parameter.Text
	case m.ParamBytes:
		return "0x" + parameter.Text
	case m.ParamText:
		return "'" + strings.ReplaceAll(parameter.Text, "'", "''") + "'"
	}
	return "N'" + strings.ReplaceAll(parameter.Text, "'", "''") + "'"
}

// counter remembers how many rows the last statement reported, for
// @@ROWCOUNT.
type counter struct {
	m.QueryReceiver
	last int64
}

func (c *counter) Affected(rows int64) {
	c.last = rows
	c.QueryReceiver.Affected(rows)
}

func (c *counter) Row(values []m.QueryValue) bool {
	c.last++
	return c.QueryReceiver.Row(values)
}

// isCount reports a SELECT of @@ROWCOUNT and SCOPE_IDENTITY() alone, which a
// made-up session answers itself.
func isCount(statement sqltext.Statement) bool {
	if statement.First != "SELECT" {
		return false
	}
	counts := false
	for _, token := range statement.Tokens[1:] {
		switch {
		case strings.EqualFold(token.Text, "@@ROWCOUNT"), token.Is("SCOPE_IDENTITY"):
			counts = true
		case token.Is("AS"), token.IsOp(","), token.IsOp("("), token.IsOp(")"), token.IsOp(";"):
		case token.Kind == sqltext.Quoted, token.Kind == sqltext.Word && !token.IsKeyword():
		default:
			return false
		}
	}
	return counts
}

// tell answers such a SELECT: the rows of the last statement, and the last
// identity value given.
func (c *counter) tell(identity int) {
	rows, last := strconv.FormatInt(c.last, 10), strconv.Itoa(identity)
	c.QueryReceiver.Columns([]m.QueryColumn{{Name: "rows", Type: "int", Numeric: true}, {Name: "id", Type: "numeric(38,0)", Numeric: true}})
	values := []m.QueryValue{&rows, &last}
	if identity == 0 {
		values[1] = nil
	}
	c.QueryReceiver.Row(values)
}
