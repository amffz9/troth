package sqlite

import (
	"database/sql"
	"fmt"
	"strconv"
)

// resultSet is one statement's answer, read to its end.
type resultSet struct {
	columns []string
	rows    [][]any
}

func readRows(rows *sql.Rows) (resultSet, error) {
	columns, err := rows.Columns()
	if err != nil {
		return resultSet{}, err
	}
	set := resultSet{columns: columns}
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			return resultSet{}, err
		}
		set.rows = append(set.rows, values)
	}
	return set, rows.Err()
}

// fields reads one row by column name. The first problem is kept in err and
// later reads return zero values, so a decoder can read every field and check
// once.
type fields struct {
	set    resultSet
	row    int
	err    error
	byName map[string]int
}

func (s resultSet) fields(row int) *fields {
	f := &fields{set: s, row: row, byName: make(map[string]int, len(s.columns))}
	for i, column := range s.columns {
		f.byName[column] = i
	}
	return f
}

// each calls read for every row of the set.
func (s resultSet) each(read func(*fields) error) error {
	for i := range s.rows {
		f := s.fields(i)
		if err := read(f); err != nil {
			return err
		}
		if f.err != nil {
			return f.err
		}
	}
	return nil
}

func (f *fields) value(column string) any {
	if f.err != nil {
		return nil
	}
	i, ok := f.byName[column]
	if !ok {
		f.err = invalidRead("the answer has no column %s", column)
		return nil
	}
	return f.set.rows[f.row][i]
}

func (f *fields) isNull(column string) bool { return f.value(column) == nil }

// text reads a column as text; NULL is "".
func (f *fields) text(column string) string {
	switch v := f.value(column).(type) {
	case nil:
		return ""
	case string:
		return v
	case []byte:
		return string(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64)
	default:
		if f.err == nil {
			f.err = invalidRead("column %s holds %T, not text", column, v)
		}
		return ""
	}
}

// integer reads a column as an integer; NULL is 0.
func (f *fields) integer(column string) int64 {
	switch v := f.value(column).(type) {
	case nil:
		return 0
	case int64:
		return v
	default:
		if f.err == nil {
			f.err = invalidRead("column %s holds %v, not an integer", column, fmt.Sprint(v))
		}
		return 0
	}
}

func (f *fields) flag(column string) bool { return f.integer(column) != 0 }
