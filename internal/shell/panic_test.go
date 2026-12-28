package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

// A call that panics is answered with an error and written to the log with
// the reason the runtime gave; a value of the program's own is not written.
func TestPanicIsLoggedWithoutForeignText(t *testing.T) {
	var out bytes.Buffer
	bridge := NewBridge(&recorder{}, Info{})
	defer bridge.Close()
	bridge.Attach(Services{Log: slog.New(slog.NewTextHandler(&out, nil))})

	methods["testIndexPanic"] = func(context.Context, *Bridge, json.RawMessage) (any, error) {
		var none []int
		return none[len(none)], nil
	}
	methods["testTextPanic"] = func(context.Context, *Bridge, json.RawMessage) (any, error) {
		panic("the password is hunter2")
	}
	defer delete(methods, "testIndexPanic")
	defer delete(methods, "testTextPanic")

	for _, name := range []string{"testIndexPanic", "testTextPanic"} {
		if reply := bridge.Invoke(t.Context(), name, nil); !strings.Contains(reply.Error, "Internal error in "+name) {
			t.Errorf("%s: reply %+v", name, reply)
		}
	}
	logged := out.String()
	for _, want := range []string{"method=testIndexPanic", "index out of range", "method=testTextPanic", "a value of type string", "panic_test.go"} {
		if !strings.Contains(logged, want) {
			t.Errorf("the log lacks %q:\n%s", want, logged)
		}
	}
	if strings.Contains(logged, "hunter2") {
		t.Errorf("the log holds the panic's own text:\n%s", logged)
	}
}
