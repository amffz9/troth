package sqlite

import (
	"encoding/hex"
	"fmt"
	"strconv"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"

	"troth/internal/model"
)

// A batch's parameters are bound to each statement by name. SQLite writes a
// named parameter with :, @ or $, and ?NNN by number; the name without its
// sign is the parameter's Name, so :Id, @Id and $Id all take the value of Id,
// and ?2 the value of 2. A lone ? has no name and can take no value here. A
// parameter that has no value is an error, never a silent NULL.

// boundValue is a parameter's value, converted once before the run.
type boundValue struct {
	kind    model.ParameterKind
	integer int64
	real    float64
	text    string // text, a decimal's digits, or the bytes of a blob
}

// boundValues converts every parameter. A value that cannot be sent fails
// the run before anything is sent.
func boundValues(parameters []model.QueryParameter) (map[string]boundValue, error) {
	values := make(map[string]boundValue, len(parameters))
	for _, parameter := range parameters {
		value := boundValue{kind: parameter.Kind, text: parameter.Text}
		var err error
		switch parameter.Kind {
		case model.ParamNull, model.ParamText, model.ParamNText, model.ParamDecimal:
			// A decimal goes as its text, which SQLite converts by the
			// affinity of the column it meets, losing no digit on the way.
		case model.ParamInteger:
			value.integer, err = strconv.ParseInt(parameter.Text, 10, 64)
		case model.ParamFloat:
			value.real, err = strconv.ParseFloat(parameter.Text, 64)
		case model.ParamBytes:
			var data []byte
			data, err = hex.DecodeString(parameter.Text)
			value.text = string(data)
		default:
			err = fmt.Errorf("unknown kind %d", parameter.Kind)
		}
		if err != nil {
			return nil, &model.Error{Kind: model.ErrOther, Message: fmt.Sprintf("the value of %s cannot be sent: %v", parameter.Name, err)}
		}
		values[parameter.Name] = value
	}
	return values, nil
}

// bind gives each parameter of a prepared statement its value. missing names
// a parameter that has none, as written in the text.
func (h *handle) bind(statement uintptr, values map[string]boundValue) (missing string, rc int32) {
	count := int32(sqlite3.Xsqlite3_bind_parameter_count(h.tls, statement))
	for i := int32(1); i <= count; i++ {
		written := libc.GoString(sqlite3.Xsqlite3_bind_parameter_name(h.tls, statement, i))
		if written == "" {
			return fmt.Sprintf("? (parameter %d of the statement)", i), sqlite3.SQLITE_OK
		}
		value, ok := values[written[1:]]
		if !ok {
			return written, sqlite3.SQLITE_OK
		}
		if rc := h.bindOne(statement, i, value); rc != sqlite3.SQLITE_OK {
			return "", rc
		}
	}
	return "", sqlite3.SQLITE_OK
}

func (h *handle) bindOne(statement uintptr, i int32, value boundValue) int32 {
	switch value.kind {
	case model.ParamNull:
		return sqlite3.Xsqlite3_bind_null(h.tls, statement, i)
	case model.ParamInteger:
		return sqlite3.Xsqlite3_bind_int64(h.tls, statement, i, value.integer)
	case model.ParamFloat:
		return sqlite3.Xsqlite3_bind_double(h.tls, statement, i, value.real)
	}
	data, err := libc.CString(value.text)
	if err != nil {
		return sqlite3.SQLITE_NOMEM
	}
	defer libc.Xfree(h.tls, data)
	// SQLITE_TRANSIENT: SQLite copies the value before this returns.
	if value.kind == model.ParamBytes {
		return sqlite3.Xsqlite3_bind_blob(h.tls, statement, i, data, int32(len(value.text)), sqlite3.SQLITE_TRANSIENT)
	}
	return sqlite3.Xsqlite3_bind_text(h.tls, statement, i, data, int32(len(value.text)), sqlite3.SQLITE_TRANSIENT)
}
