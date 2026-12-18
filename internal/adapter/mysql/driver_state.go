package mysql

import (
	"database/sql/driver"
	"errors"
	"reflect"
)

// What the driver knows but does not give out (go-sql-driver/mysql v1.11.0).
// A query tab needs three things the driver keeps in unexported fields:
//
//   - the bytes of each value exactly as the server sent them
//     (mysqlRows.rawCols, filled by NextRow): through database/sql a FLOAT or
//     DOUBLE arrives as a Go float, which no longer says how the server wrote
//     it, and a ZEROFILL column loses its zeros;
//   - the number of rows a statement changed (mysqlConn.result.affectedRows):
//     database/sql gives it only for Exec, which throws away rows;
//   - the server's status flags after the last answer (mysqlConn.status),
//     which say whether a transaction is open and whether backslashes escape
//     in strings (NO_BACKSLASH_ESCAPES).
//
// They are read, never written, by reflection. If a later driver renames
// them, driverState fails and a query tab says so instead of showing values
// that might not be the server's (unit_driver_state_test.go checks the names
// against the driver in go.mod).

var errDriverChanged = errors.New("the MySQL driver's internals differ from the version this adapter was built for (go-sql-driver/mysql v1.11.0)")

// Server status flags (MySQL protocol, SERVER_STATUS_*).
const (
	statusInTransaction      = 0x0001
	statusNoBackslashEscapes = 0x0200
)

// connStatus returns the status flags of the driver's connection.
func connStatus(driverConn any) (uint16, error) {
	value, err := driverField(driverConn, "status")
	if err != nil {
		return 0, err
	}
	switch value.Kind() {
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uint:
		return uint16(value.Uint()), nil
	}
	return 0, errDriverChanged
}

// lastAffected returns the row count of the last statement result.
func lastAffected(driverConn any) (int64, bool, error) {
	result, err := driverField(driverConn, "result")
	if err != nil {
		return 0, false, err
	}
	if result.Kind() != reflect.Struct {
		return 0, false, errDriverChanged
	}
	affected := result.FieldByName("affectedRows")
	if !affected.IsValid() || affected.Kind() != reflect.Slice || affected.Type().Elem().Kind() != reflect.Int64 {
		return 0, false, errDriverChanged
	}
	if affected.Len() == 0 {
		return 0, false, nil
	}
	return affected.Index(affected.Len() - 1).Int(), true, nil
}

// rowReader reads rows of the driver's result one at a time, keeping each
// value's bytes as the server sent them.
type rowReader interface {
	driver.Rows
	NextRow() error // driver.RowsColumnScanner (Go 1.27)
}

// rawRow returns copies of the values of the row NextRow read last; nil is
// NULL.
func rawRow(rows driver.Rows) ([][]byte, error) {
	value, err := driverField(rows, "rawCols")
	if err != nil {
		return nil, err
	}
	if value.Kind() != reflect.Slice || value.Type().Elem().Kind() != reflect.Slice || value.Type().Elem().Elem().Kind() != reflect.Uint8 {
		return nil, errDriverChanged
	}
	out := make([][]byte, value.Len())
	for i := range out {
		column := value.Index(i)
		if column.IsNil() {
			continue
		}
		raw := column.Bytes()
		out[i] = append(make([]byte, 0, len(raw)), raw...) // the driver reuses its buffer
	}
	return out, nil
}

// driverField finds a field of a pointer to a driver struct, also in an
// embedded struct.
func driverField(object any, name string) (reflect.Value, error) {
	value := reflect.ValueOf(object)
	if value.Kind() != reflect.Pointer || value.IsNil() || value.Elem().Kind() != reflect.Struct {
		return reflect.Value{}, errDriverChanged
	}
	field := value.Elem().FieldByName(name)
	if !field.IsValid() {
		return reflect.Value{}, errDriverChanged
	}
	return field, nil
}
