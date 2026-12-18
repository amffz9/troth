package sqlite

import (
	"reflect"
	"strings"
	"sync"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"

	"troth/internal/model"
)

// A query session runs the user's text through SQLite's own C interface, on
// the connection the driver opened, instead of through database/sql. The
// driver cannot do three things this needs:
//
//   - run a text of many statements one by one, handing over each one's
//     columns, rows, count and error in order: it runs them all and returns
//     the rows of one;
//   - give values exactly as SQLite holds them: it turns the text of a column
//     declared DATE, DATETIME or TIMESTAMP into a time value;
//   - stop a statement while it steps from one row to the next, and say
//     whether a transaction is open (sqlite3_interrupt and
//     sqlite3_get_autocommit).
//
// So this file reaches the driver's connection handle. The driver keeps it in
// unexported fields, db and tls, which are read here by reflection; a test
// (unit_query_test.go) fails when a new version of the driver changes them.
// The handle is used only inside sql.Conn.Raw, which holds the connection for
// this goroutine, except for sqlite3_interrupt, which SQLite allows from any
// thread and which runs under the driver's own lock, as the driver's Close
// does, so that it never touches a closed handle.

// handle is the SQLite connection under one query session's driver
// connection.
type handle struct {
	locker sync.Locker   // the driver connection's own mutex
	db     reflect.Value // its db field: the sqlite3* as a uintptr; 0 once closed
	tls    *libc.TLS     // its tls field, which every call on db must use
}

var errNoHandle = &model.Error{Kind: model.ErrOther, Message: "this version of the SQLite driver does not expose its connection the way this adapter expects; query tabs cannot run"}

// handleOf reaches the handle of a modernc.org/sqlite connection.
func handleOf(driverConn any) (*handle, error) {
	locker, ok := driverConn.(sync.Locker)
	value := reflect.ValueOf(driverConn)
	if !ok || value.Kind() != reflect.Pointer || value.Elem().Kind() != reflect.Struct {
		return nil, errNoHandle
	}
	db, tls := value.Elem().FieldByName("db"), value.Elem().FieldByName("tls")
	if !db.IsValid() || db.Kind() != reflect.Uintptr || !tls.IsValid() || tls.Type() != reflect.TypeFor[*libc.TLS]() || tls.IsNil() {
		return nil, errNoHandle
	}
	return &handle{locker: locker, db: db, tls: (*libc.TLS)(tls.UnsafePointer())}, nil
}

// pointer returns the sqlite3* while the connection is held in Raw.
func (h *handle) pointer() uintptr { return uintptr(h.db.Uint()) }

// interrupt makes the statement that runs now, and any started before it
// ends, fail with SQLITE_INTERRUPT. It may be called from any goroutine.
func (h *handle) interrupt() {
	h.locker.Lock()
	defer h.locker.Unlock()
	if db := h.pointer(); db != 0 {
		tls := libc.NewTLS() // never the connection's own, which may be in use
		sqlite3.Xsqlite3_interrupt(tls, db)
		tls.Close()
	}
}

// inTransaction reports whether a transaction is open: SQLite is not in
// autocommit mode.
func (h *handle) inTransaction() bool {
	return sqlite3.Xsqlite3_get_autocommit(h.tls, h.pointer()) == 0
}

// lastError is SQLite's extended code, message and the byte offset of the
// error in the statement last prepared (-1 when SQLite does not know).
func (h *handle) lastError(rc int32) (code int, message string, offset int) {
	db := h.pointer()
	code = int(sqlite3.Xsqlite3_extended_errcode(h.tls, db))
	if code&0xff != int(rc)&0xff {
		code = int(rc) // the connection's error is of another call
		return code, libc.GoString(sqlite3.Xsqlite3_errstr(h.tls, rc)), -1
	}
	return code, strings.Clone(libc.GoString(sqlite3.Xsqlite3_errmsg(h.tls, db))), int(sqlite3.Xsqlite3_error_offset(h.tls, db))
}
