package postgres

import "strconv"

// fields reads one row by column alias, so each decoder can be checked
// against the SELECT it reads. Values arrive as the server's text (the simple
// query protocol always sends text); the statements cast every column to
// text, int8 or bool, and this reader parses them. A missing column or a
// value that does not parse is kept as the first error and makes the read
// invalid: a shifted or misnamed column must never become wrong structure
// (§2 R6).
//
// NULL reads as the zero value; use isNull or textOrNil where NULL means
// something different.
type fields struct {
	section string
	index   map[string]int
	values  []*string
	err     error
}

// resultSet is one SELECT's column names and rows. A value is nil for NULL.
// PostgreSQL describes the columns also when there are no rows.
type resultSet struct {
	columns []string
	rows    [][]*string
}

// fieldsOf returns a reader for row number rowIndex of set.
func fieldsOf(section string, set resultSet, rowIndex int) *fields {
	return rowFields(section, set, columnIndex(set), rowIndex)
}

func columnIndex(set resultSet) map[string]int {
	index := make(map[string]int, len(set.columns))
	for i, name := range set.columns {
		index[name] = i
	}
	return index
}

func rowFields(section string, set resultSet, index map[string]int, rowIndex int) *fields {
	f := &fields{section: section, index: index, values: set.rows[rowIndex]}
	if len(set.columns) != len(f.values) {
		f.err = invalidRead("%s: %d column names for %d values", section, len(set.columns), len(f.values))
	}
	return f
}

// each calls read for every row of set and stops at the first error.
func each(section string, set resultSet, read func(f *fields) error) error {
	index := columnIndex(set) // once for all rows: a database can have 100,000 columns
	for i := range set.rows {
		f := rowFields(section, set, index, i)
		if err := read(f); err != nil {
			return err
		}
		if f.err != nil {
			return f.err
		}
	}
	return nil
}

func (f *fields) value(column string) *string {
	i, ok := f.index[column]
	if !ok || i >= len(f.values) {
		if f.err == nil {
			f.err = invalidRead("%s: no column %q in the result", f.section, column)
		}
		return nil
	}
	return f.values[i]
}

func (f *fields) isNull(column string) bool { return f.value(column) == nil }

func (f *fields) text(column string) string {
	if v := f.value(column); v != nil {
		return *v
	}
	return ""
}

func (f *fields) textOrNil(column string) *string {
	if v := f.value(column); v != nil {
		text := *v
		return &text
	}
	return nil
}

func (f *fields) integer(column string) int64 {
	v := f.value(column)
	if v == nil {
		return 0
	}
	n, err := strconv.ParseInt(*v, 10, 64)
	if err != nil && f.err == nil {
		f.err = invalidRead("%s: column %s is %q, expected an integer", f.section, column, *v)
	}
	return n
}

func (f *fields) flag(column string) bool {
	v := f.value(column)
	switch {
	case v == nil:
		return false
	case *v == "t":
		return true
	case *v == "f":
		return false
	}
	if f.err == nil {
		f.err = invalidRead("%s: column %s is %q, expected t or f", f.section, column, *v)
	}
	return false
}
