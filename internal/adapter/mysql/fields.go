package mysql

// fields reads one row by column alias, so each decoder can be checked
// against the SELECT it reads. A missing column or a value of an unexpected
// type is kept as the first error and makes the read invalid: a shifted or
// misnamed column must never become wrong structure (§2 R6).
//
// The catalog statements cast every value to text (CAST ... AS CHAR) or to a
// whole number (CAST ... AS SIGNED), so a value is a string, an int64 or NULL
// (readAll turns the driver's bytes into strings). Flags are whole numbers,
// 0 or 1. NULL reads as the zero value; use isNull or textOrNil where NULL
// means something different, such as a hidden definition.
type fields struct {
	section string
	index   map[string]int
	values  []any
	err     error
}

// fieldsOf returns a reader for row number rowIndex of set.
func fieldsOf(section string, set resultSet, rowIndex int) *fields {
	return rowFields(section, set, columnIndex(set), rowIndex)
}

// columnIndex maps the column names of a set to their positions.
func columnIndex(set resultSet) map[string]int {
	index := map[string]int{}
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

func (f *fields) value(column string) any {
	i, ok := f.index[column]
	if !ok {
		if f.err == nil {
			f.err = invalidRead("%s: no column %q in the result", f.section, column)
		}
		return nil
	}
	return f.values[i]
}

func (f *fields) wrongType(column, want string, got any) {
	if f.err == nil {
		f.err = invalidRead("%s: column %s is %T, expected %s", f.section, column, got, want)
	}
}

func (f *fields) isNull(column string) bool { return f.value(column) == nil }

func (f *fields) text(column string) string {
	switch v := f.value(column).(type) {
	case nil:
		return ""
	case string:
		return v
	default:
		f.wrongType(column, "text", v)
		return ""
	}
}

func (f *fields) textOrNil(column string) *string {
	if f.isNull(column) {
		return nil
	}
	s := f.text(column)
	return &s
}

func (f *fields) integer(column string) int64 {
	switch v := f.value(column).(type) {
	case nil:
		return 0
	case int64:
		return v
	default:
		f.wrongType(column, "integer", v)
		return 0
	}
}

func (f *fields) flag(column string) bool { return f.integer(column) != 0 }
