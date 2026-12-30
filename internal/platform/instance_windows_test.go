package platform

import (
	"fmt"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// firstCopy claims a slot for the test and counts the requests to come forward.
func firstCopy(t *testing.T) (name string, instance *Instance, activated chan struct{}) {
	t.Helper()
	name = fmt.Sprintf("troth-test-%d", time.Now().UnixNano()%1e12)
	activated = make(chan struct{}, 4)
	instance, first, err := AcquireInstance(name, t.TempDir(), func(Wish) { activated <- struct{}{} })
	if err != nil || !first {
		t.Fatalf("first copy: first=%v err=%v", first, err)
	}
	t.Cleanup(func() { instance.Close() })
	return name, instance, activated
}

// connectRaw connects to the first copy's pipe without sending anything.
func connectRaw(t *testing.T, name string) windows.Handle {
	t.Helper()
	path, _, err := pipeName(name)
	if err != nil {
		t.Fatal(err)
	}
	path16, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	pipe, err := windows.CreateFile(path16, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(pipe) })
	return pipe
}

func send(t *testing.T, pipe windows.Handle, text string) {
	t.Helper()
	var written uint32
	if err := windows.WriteFile(pipe, []byte(text), &written, nil); err != nil {
		t.Fatal(err)
	}
}

// D4: a message that arrives in pieces is put together.
func TestD4MessageInPiecesIsUnderstood(t *testing.T) {
	name, _, activated := firstCopy(t)
	pipe := connectRaw(t, name)
	send(t, pipe, WishWindow.line()[:3])
	time.Sleep(100 * time.Millisecond) // the first piece is read on its own
	send(t, pipe, WishWindow.line()[3:])
	select {
	case <-activated:
	case <-time.After(3 * time.Second):
		t.Fatal("a message in two pieces was dropped")
	}
}

// D4: a copy that connects and then says nothing delays the next hand-over,
// but does not block it.
func TestD4StalledCopyDoesNotBlockTheNext(t *testing.T) {
	name, _, activated := firstCopy(t)
	connectRaw(t, name) // stalls until the test ends

	_, first, err := AcquireInstance(name, t.TempDir(), nil)
	if err != nil || first {
		t.Fatalf("the copy after a stalled one: first=%v err=%v", first, err)
	}
	if err := TellFirst(name, t.TempDir(), WishWindow); err != nil {
		t.Fatal(err)
	}
	select {
	case <-activated:
	case <-time.After(3 * time.Second):
		t.Fatal("the first copy was not asked to come forward")
	}
}

// D4: a stalled copy does not hold up the program's exit.
func TestD4StalledCopyDoesNotBlockClosing(t *testing.T) {
	name, instance, _ := firstCopy(t)
	connectRaw(t, name)
	time.Sleep(100 * time.Millisecond) // the server is now waiting for a message

	started := time.Now()
	if err := instance.Close(); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took > 500*time.Millisecond {
		t.Fatalf("closing took %v", took)
	}
	// The slot is free again.
	next, first, err := AcquireInstance(name, t.TempDir(), nil)
	if err != nil || !first {
		t.Fatalf("after closing: first=%v err=%v", first, err)
	}
	next.Close()
}

// The pipe of this user's own first copy passes the check that a later copy
// makes before it leaves the field to it.
func TestOwnPipeIsMadeByThisUser(t *testing.T) {
	name, _, _ := firstCopy(t)
	path, _, err := pipeName(name)
	if err != nil {
		t.Fatal(err)
	}
	path16, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	pipe, err := windows.CreateFile(path16, windows.GENERIC_WRITE|windows.READ_CONTROL, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(pipe)
	if err := madeByThisUser(pipe); err != nil {
		t.Errorf("the first copy's own pipe was refused: %v", err)
	}
}
