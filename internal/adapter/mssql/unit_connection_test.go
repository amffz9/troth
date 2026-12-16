package mssql

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/golang-sql/sqlexp"
	mssqldrv "github.com/microsoft/go-mssqldb"

	"troth/internal/model"
)

// silentServer accepts connections and never sends anything.
func silentServer(t *testing.T) (port int) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var accepted []net.Conn
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			accepted = append(accepted, connection)
		}
	}()
	t.Cleanup(func() {
		listener.Close()
		<-stopped
		for _, connection := range accepted {
			connection.Close()
		}
	})
	return listener.Addr().(*net.TCPAddr).Port
}

// Finding 1: the call is cancelled after TCP connects and before the login's
// watcher can know the socket. The hooks force exactly that order: the
// dialer waits until the watcher has run and found nothing to close.
func TestCancelBetweenDialAndRecord(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	watcherRan := make(chan struct{})
	adapter := New(Options{})
	adapter.hooks = testHooks{
		dialed: func() {
			cancel()
			<-watcherRan
		},
		loginWatchRan: func() { close(watcherRan) },
	}
	outcome := make(chan error, 1)

	go func() {
		_, err := adapter.Open(ctx, profileFor("127.0.0.1", silentServer(t), "sa"), "x")
		outcome <- err
	}()

	select {
	case err := <-outcome:
		if err == nil {
			t.Fatal("a login to a silent server succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the cancelled login still waits for the silent server")
	}
}

// fatalError builds the driver's ServerError, whose Error() hides the server
// error that its Unwrap gives away. Its only field is unexported.
func fatalError(inner mssqldrv.Error) error {
	var fatal mssqldrv.ServerError
	field := reflect.ValueOf(&fatal).Elem().Field(0)
	reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr())).Elem().Set(reflect.ValueOf(inner))
	return fatal
}

// requireNoPassword walks the whole tree under err, including joined errors,
// and fails if any part of it shows the password in any form of printing.
func requireNoPassword(t *testing.T, err error, password string) {
	t.Helper()
	if err == nil {
		return
	}
	for _, text := range []string{err.Error(), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err)} {
		if strings.Contains(text, password) {
			t.Errorf("the password is in a %T", err)
		}
	}
	switch wrapper := err.(type) {
	case interface{ Unwrap() error }:
		requireNoPassword(t, wrapper.Unwrap(), password)
	case interface{ Unwrap() []error }:
		for _, part := range wrapper.Unwrap() {
			requireNoPassword(t, part, password)
		}
	}
}

// Finding 3: no error the adapter returns leads to the password.
func TestPasswordNowhereInErrorTree(t *testing.T) {
	const password = "Secr3t!Pass"
	ctx := context.Background()
	fromServer := mssqldrv.Error{Number: 50000, Class: 20, Message: "cannot use " + password}
	fatal := fatalError(fromServer)
	if strings.Contains(fatal.Error(), password) || !strings.Contains(errors.Unwrap(fatal).Error(), password) {
		t.Fatal("the fixture no longer behaves like the driver: a harmless text with the password underneath")
	}
	cases := map[string]error{
		"fatal error while scanning rows": batchErrors{fatal, fromServer},
		"joined errors":                   errors.Join(io.EOF, fatal),
		"wrapped in an adapter error":     &model.Error{Kind: model.ErrInvalidRead, Message: "unusable", Err: fatal},
		"plain driver text":               errors.New("odd driver text: " + password),
	}
	for scenario, err := range cases {
		t.Run(scenario, func(t *testing.T) {
			requireNoPassword(t, classify(ctx, err, phaseRead, nil, password), password)
			requireNoPassword(t, classify(ctx, err, phaseConnect, nil, password), password)
			requireNoPassword(t, classify(ctx, err, phaseConnect, &loginAttempt{dialed: true}, password), password)
		})
	}
}

// Finding 5: the kind comes from every error of the batch, one that ended
// the connection wins wherever it stands, and all texts are kept in order.
func TestEveryBatchErrorCounts(t *testing.T) {
	first := mssqldrv.Error{Number: 50001, Class: 16, LineNo: 1, Message: "first"}
	second := mssqldrv.Error{Number: 50002, Class: 16, LineNo: 2, Message: "second"}
	lockTimeout := mssqldrv.Error{Number: 1222, Class: 16, LineNo: 3, Message: "lock"}
	killed := mssqldrv.Error{Number: 596, Class: 21, LineNo: 4, Message: "killed"}
	cases := []struct {
		scenario string
		err      error
		kind     model.ErrorKind
		code     int
		message  string
	}{
		{"two statement errors", batchErrors{first, second}, model.ErrOther, 50002,
			"first (error 50001); second (error 50002)"},
		{"lock timeout second", batchErrors{first, lockTimeout}, model.ErrLockTimeout, 1222,
			"timed out waiting for a lock: first (error 50001); lock (error 1222)"},
		{"session ended last", batchErrors{lockTimeout, killed}, model.ErrInterrupted, 596,
			"lock (error 1222); killed (error 596); the server ended the connection"},
		{"session ended first", batchErrors{killed, first}, model.ErrInterrupted, 596,
			"killed (error 596); first (error 50001); the server ended the connection"},
		{"fatal error delivered twice", batchErrors{first, fatalError(killed), killed}, model.ErrInterrupted, 596,
			"first (error 50001); killed (error 596); the server ended the connection"},
		{"connection lost after an error", batchErrors{first, batchErrors{io.EOF}}, model.ErrInterrupted, 0,
			"first (error 50001); the connection was lost during the read (closed by the other side)"},
	}
	for _, c := range cases {
		got := classify(context.Background(), c.err, phaseRead, nil, "")
		if got.Kind != c.kind || got.Code != c.code || got.Message != c.message {
			t.Errorf("%s:\n got %s %d %q\nwant %s %d %q", c.scenario, got.Kind, got.Code, got.Message, c.kind, c.code, c.message)
		}
	}
}

// Finding 5: errors still queued when a reply ends early are all taken,
// although the call's own context has ended.
func TestQueuedErrorsAreNotLost(t *testing.T) {
	messages := &sqlexp.ReturnMessage{}
	sqlexp.ReturnMessageInit(messages)
	var sent []error
	for i := 0; i < 10; i++ {
		err := fmt.Errorf("error %d", i)
		sent = append(sent, err)
		sqlexp.ReturnMessageEnqueue(context.Background(), messages, sqlexp.MsgError{Error: err})
	}

	got := queuedErrors(messages)

	if !reflect.DeepEqual(got, sent) {
		t.Errorf("got %v, want %v", got, sent)
	}
}
