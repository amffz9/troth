package query

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"troth/internal/api"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// Writing a result out: as CSV (RFC 4180), as TSV, as JSON or as INSERT
// statements. Only the rows that Troth holds are written, and the note says
// when more exist. A file goes only where the user chose (exportfile.go).

// heldCopy is what is written: a copy of a result, taken under e.mu.
type heldCopy struct {
	columns []m.QueryColumn
	rows    [][]m.QueryValue
	cut     int
	more    bool
	origin  *origin
	dialect Dialect
}

func (e *Engine) heldResult(id api.QueryID, run, number int) (heldCopy, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	tab, ok := e.tabs[id]
	if !ok {
		return heldCopy{}, errNoQuery
	}
	held, _, err := tab.heldRow(api.RowWanted{Run: run, Result: number}, false)
	if err != nil {
		return heldCopy{}, err
	}
	return heldCopy{columns: held.columns, rows: append([][]m.QueryValue{}, held.rows...), cut: len(held.cut), more: held.more, origin: held.origin, dialect: dialectOr(held.dialect)}, nil
}

// write writes a result in a format. It fails, saying why, when the format
// cannot hold it.
func (held heldCopy) write(wanted api.ExportWanted) ([]byte, string, error) {
	var out bytes.Buffer
	var err error
	switch wanted.Format {
	case api.ExportCSV, api.ExportTSV:
		if wanted.BOM {
			out.WriteString("\uFEFF")
		}
		separator := map[api.ExportFormat]byte{api.ExportCSV: ',', api.ExportTSV: '\t'}[wanted.Format]
		held.delimited(&out, separator)
	case api.ExportJSON:
		held.json(&out)
	case api.ExportSQL:
		err = held.inserts(&out, wanted.Table)
	default:
		err = errors.New("there is no such format")
	}
	return out.Bytes(), held.note(wanted.Format), err
}

// note says what the written rows leave out.
func (held heldCopy) note(format api.ExportFormat) string {
	var notes []string
	if held.more {
		notes = append(notes, fmt.Sprintf("%s rows of more; run the query again with a higher limit for all.", thousands(len(held.rows))))
	}
	if held.cut > 0 && format != api.ExportSQL {
		notes = append(notes, fmt.Sprintf("%s longer than 64 KB %s cut short, as Troth holds them.", counted(held.cut, "value", "values"), map[bool]string{true: "is", false: "are"}[held.cut == 1]))
	}
	return strings.Join(notes, " ")
}

func thousands(count int) string {
	digits := fmt.Sprint(count)
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return digits
}

// delimited writes a header and one line for each row, with CRLF after each.
// A field is quoted when it holds the separator, a quote or a line break, and
// so is an empty text, which keeps it apart from NULL, written as nothing.
func (held heldCopy) delimited(out *bytes.Buffer, separator byte) {
	line := func(fields []m.QueryValue) {
		for i, field := range fields {
			if i > 0 {
				out.WriteByte(separator)
			}
			if field == nil {
				continue
			}
			text := *field
			if text == "" || strings.ContainsAny(text, string(separator)+"\"\r\n") {
				text = `"` + strings.ReplaceAll(text, `"`, `""`) + `"`
			}
			out.WriteString(text)
		}
		out.WriteString("\r\n")
	}
	var names []m.QueryValue
	for _, column := range held.columns {
		name := column.Name
		names = append(names, &name)
	}
	line(names)
	for _, row := range held.rows {
		line(row)
	}
}

var jsonNumber = regexp.MustCompile(`^-?(0|[1-9]\d*)(\.\d+)?([eE][+-]?\d+)?$`)

// json writes an array of objects, one for each row, with the columns in
// their order. Values are the server's text; a number column's value is a
// JSON number where its text is one.
func (held heldCopy) json(out *bytes.Buffer) {
	keys := uniqueNames(held.columns)
	text := func(value string) string {
		var quoted bytes.Buffer
		encoder := json.NewEncoder(&quoted)
		encoder.SetEscapeHTML(false)
		encoder.Encode(value) // a string never fails
		return strings.TrimSuffix(quoted.String(), "\n")
	}
	out.WriteString("[")
	for r, row := range held.rows {
		if r > 0 {
			out.WriteString(",")
		}
		out.WriteString("\n  {")
		for i, value := range row {
			if i > 0 {
				out.WriteString(", ")
			}
			out.WriteString(text(keys[i]) + ": ")
			switch {
			case value == nil:
				out.WriteString("null")
			case held.columns[i].Numeric && jsonNumber.MatchString(*value):
				out.WriteString(*value)
			default:
				out.WriteString(text(*value))
			}
		}
		out.WriteString("}")
	}
	out.WriteString("\n]\n")
}

// uniqueNames gives each column a name of its own: one without a name gets
// its number, and a repeated name its count.
func uniqueNames(columns []m.QueryColumn) []string {
	names := make([]string, len(columns))
	seen := map[string]int{}
	for i, column := range columns {
		name := column.Name
		if name == "" {
			name = fmt.Sprintf("Column %d", i+1)
		}
		seen[strings.ToLower(name)]++
		if count := seen[strings.ToLower(name)]; count > 1 {
			name = fmt.Sprintf("%s (%d)", name, count)
		}
		names[i] = name
	}
	return names
}

// inserts writes one INSERT for each row. With a proven table it names its
// columns, leaving out those that the server fills in itself; otherwise the
// table is the one the user typed, and the columns are the result's own.
func (held heldCopy) inserts(out *bytes.Buffer, typed string) error {
	if held.cut > 0 {
		return errors.New("some values are longer than what Troth holds, and INSERT statements would store them cut short")
	}
	table, columns, identity, err := held.insertTarget(typed)
	if err != nil {
		return err
	}
	d := dialectOr(held.dialect)
	var names []string
	for _, column := range columns {
		names = append(names, d.Text().Quote(column.name))
	}
	before, after, overriding := "", "", ""
	if identity {
		before, after, overriding = d.Overriding(table)
	}
	out.WriteString(before)
	for _, row := range held.rows {
		var values []string
		for _, column := range columns {
			if value := row[column.at]; value == nil {
				values = append(values, "NULL")
			} else {
				values = append(values, d.Literal(*value, held.columns[column.at].Type))
			}
		}
		fmt.Fprintf(out, "INSERT INTO %s (%s) %sVALUES (%s);\n", table, strings.Join(names, ", "), overriding, strings.Join(values, ", "))
	}
	out.WriteString(after)
	return nil
}

type insertColumn struct {
	at   int
	name string
}

func (held heldCopy) insertTarget(typed string) (string, []insertColumn, bool, error) {
	var columns []insertColumn
	if held.origin == nil {
		table, err := tableNamed(dialectOr(held.dialect), typed)
		if err != nil {
			return "", nil, false, err
		}
		for i, column := range held.columns {
			if column.Name == "" {
				return "", nil, false, fmt.Errorf("column %d of the result has no name, so it cannot be a column of an INSERT", i+1)
			}
			columns = append(columns, insertColumn{at: i, name: column.Name})
		}
		return table, columns, false, nil
	}
	identity := false
	seen := map[*m.OutlineColumn]bool{} // a column that was selected twice goes in once
	for i, column := range held.origin.columns {
		if column == nil {
			// Left out silently, its values would be missing from every row.
			return "", nil, false, fmt.Errorf("column %d of the result, %s, has another name than a column of the table, so an INSERT cannot say where it belongs; select it under its own name", i+1, held.columns[i].Name)
		}
		if seen[column] || (held.origin.columnFixed(column) != "" && !column.Identity) {
			continue
		}
		seen[column] = true
		identity = identity || column.Identity
		columns = append(columns, insertColumn{at: i, name: column.Name})
	}
	object := held.origin.view.Object
	return dialectOr(held.origin.dialect).Table("", object.Schema, object.Name), columns, identity, nil
}

// tableNamed reads a table's name as the user typed it, such as dbo.Orders,
// and writes it quoted.
func tableNamed(d Dialect, typed string) (string, error) {
	tokens := d.Text().Tokens(strings.TrimSpace(typed))
	most := 3
	if !d.Text().Schemas || !d.Text().CrossDatabase {
		most = 2 // database.table, or schema.table
	}
	var parts []string
	for i, token := range tokens {
		isDot := i%2 == 1
		if isDot != token.IsOp(".") || (!isDot && token.Kind != sqltext.Quoted && token.Kind != sqltext.Word) {
			return "", errors.New("write the table's name, such as dbo.Orders, for the INSERT statements")
		}
		if !isDot {
			parts = append(parts, d.Text().Quote(token.Name))
		}
	}
	if len(parts) == 0 || len(parts) > most || len(tokens)%2 == 0 {
		return "", errors.New("write the table's name, such as dbo.Orders, for the INSERT statements")
	}
	return strings.Join(parts, "."), nil
}

// mostCopied is the most that is put on the clipboard at once.
const mostCopied = 8 << 20

// ResultText writes a result as text for the clipboard.
func (e *Engine) ResultText(ctx context.Context, id api.QueryID, wanted api.ExportWanted) (api.Exported, error) {
	held, err := e.heldResult(id, wanted.Run, wanted.Result)
	if err != nil {
		return api.Exported{}, err
	}
	wanted.BOM = false
	written, note, err := held.write(wanted)
	if err != nil {
		return api.Exported{}, err
	}
	if len(written) > mostCopied {
		return api.Exported{}, fmt.Errorf("this is %d MB as text, more than the %d MB that Troth puts on the clipboard; export it to a file instead", (len(written)+(1<<20)-1)>>20, mostCopied>>20)
	}
	return api.Exported{Rows: len(held.rows), Text: string(written), Note: note}, nil
}
