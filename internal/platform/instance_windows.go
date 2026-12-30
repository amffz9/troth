package platform

import (
	"bytes"
	"errors"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// clientPatience is how long the first copy waits for the message of a copy
// that has connected. A copy that stalls holds up the next one, and the
// program's exit, for no longer than this. It is less than the time
// tellFirst keeps trying, so a copy behind a stalled one still gets through.
const clientPatience = time.Second

// On Windows the slot is a named pipe whose name carries the user's SID and
// whose access list admits only that user. FILE_FLAG_FIRST_PIPE_INSTANCE makes
// creation fail when the pipe already exists. No TCP is involved.
func pipeName(name string) (string, *windows.SID, error) {
	sid, err := currentUserSID()
	if err != nil {
		return "", nil, err
	}
	return `\\.\pipe\` + name + "-" + sid.String(), sid, nil
}

func acquire(instance *Instance, name, _ string) (bool, error) {
	path, sid, err := pipeName(name)
	if err != nil {
		return false, err
	}
	descriptor, err := windows.SecurityDescriptorFromString(userOnlySDDL(sid, false))
	if err != nil {
		return false, err
	}
	attributes := &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: descriptor}
	path16, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	// FILE_FLAG_OVERLAPPED lets every wait on the pipe have a limit and stop
	// when the program exits.
	pipe, err := windows.CreateNamedPipe(path16,
		windows.PIPE_ACCESS_INBOUND|windows.FILE_FLAG_FIRST_PIPE_INSTANCE|windows.FILE_FLAG_OVERLAPPED,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
		1, 0, 512, 0, attributes)
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_PIPE_BUSY) {
			return false, nil
		}
		return false, err
	}

	server, err := newPipeServer(pipe, instance.hear)
	if err != nil {
		_ = windows.CloseHandle(pipe)
		return false, err
	}
	go server.run()
	instance.closeFn = server.close
	return true, nil
}

// pipeServer answers later copies, one at a time, until it is closed.
type pipeServer struct {
	pipe windows.Handle
	hear func(line string)

	stop     windows.Handle // event, set by close
	finished chan struct{}  // closed when run has returned

	// The operation in progress. Windows writes to these while it runs, so
	// they live here and not on a stack, which Go may move.
	operation windows.Overlapped
	buffer    [64]byte
}

func newPipeServer(pipe windows.Handle, hear func(line string)) (*pipeServer, error) {
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	operationDone, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(stop)
		return nil, err
	}
	server := &pipeServer{pipe: pipe, hear: hear, stop: stop, finished: make(chan struct{})}
	server.operation.HEvent = operationDone
	return server, nil
}

// errStopped and errTooSlow end a wait early.
var (
	errStopped = errors.New("the program is closing")
	errTooSlow = errors.New("the other copy took too long")
)

func (s *pipeServer) run() {
	defer close(s.finished)
	for {
		if _, err := s.wait(windows.ConnectNamedPipe(s.pipe, &s.operation), noLimit); errors.Is(err, errStopped) {
			return
		} else if err == nil {
			s.hear(s.receive())
		} else {
			time.Sleep(50 * time.Millisecond) // an unexpected failure must not spin
		}
		_ = windows.DisconnectNamedPipe(s.pipe)
	}
}

// receive reads one message. A pipe may deliver it in pieces, so pieces are
// put together up to the line end that closes the message.
func (s *pipeServer) receive() string {
	deadline := time.Now().Add(clientPatience)
	var message []byte
	for len(message) < longestWish && !bytes.HasSuffix(message, []byte("\n")) {
		count, err := s.wait(windows.ReadFile(s.pipe, s.buffer[:], nil, &s.operation), time.Until(deadline))
		if err != nil || count == 0 {
			break // the other copy closed, stalled, or the program is closing
		}
		message = append(message, s.buffer[:count]...)
	}
	return string(message)
}

const noLimit time.Duration = -1

// wait finishes the pipe operation that was just started and whose immediate
// result is started. It gives up, and cancels the operation, after limit or
// when the server is closed. It returns the number of bytes moved.
func (s *pipeServer) wait(started error, limit time.Duration) (uint32, error) {
	if errors.Is(started, windows.ERROR_PIPE_CONNECTED) {
		return 0, nil // the other copy connected before the server waited for it
	}
	if started != nil && !errors.Is(started, windows.ERROR_IO_PENDING) {
		return 0, started
	}
	milliseconds := uint32(windows.INFINITE)
	if limit != noLimit {
		milliseconds = uint32(max(limit, 0).Milliseconds())
	}
	var outcome error
	event, err := windows.WaitForMultipleObjects([]windows.Handle{s.stop, s.operation.HEvent}, false, milliseconds)
	switch {
	case err != nil:
		outcome = err
	case event == windows.WAIT_OBJECT_0:
		outcome = errStopped
	case event == uint32(windows.WAIT_TIMEOUT):
		outcome = errTooSlow
	}
	if outcome != nil {
		_ = windows.CancelIoEx(s.pipe, &s.operation)
	}
	// Even a cancelled operation must be waited for: until it has ended,
	// Windows may still write to operation and buffer.
	var count uint32
	if err := windows.GetOverlappedResult(s.pipe, &s.operation, &count, true); err != nil && outcome == nil {
		outcome = err
	}
	return count, outcome
}

// close stops the server and releases the slot.
func (s *pipeServer) close() error {
	_ = windows.SetEvent(s.stop)
	<-s.finished
	_ = windows.CloseHandle(s.operation.HEvent)
	_ = windows.CloseHandle(s.stop)
	return windows.CloseHandle(s.pipe)
}

// errForeignPipe says that the slot is held by something that is not Troth
// run by this user.
var errForeignPipe = errors.New("another program, not started by you, holds the name by which Troth finds its running copy; Troth does not start beside it")

// madeByThisUser makes sure of who made the pipe before Troth takes it for
// its own first copy and ends. The pipe's name can be made by anyone who
// knows the user's SID. Its owner cannot be set to another user without
// rights that already allow anything: it is this user, or the administrators
// or the system, as whom an elevated copy of Troth makes it.
func madeByThisUser(pipe windows.Handle) error {
	descriptor, err := windows.GetSecurityInfo(pipe, windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := descriptor.Owner()
	if err != nil {
		return err
	}
	user, err := currentUserSID()
	if err != nil {
		return err
	}
	if owner.Equals(user) || owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) || owner.IsWellKnown(windows.WinLocalSystemSid) {
		return nil
	}
	return errForeignPipe
}

// tellFirst gives the first copy the message. It keeps trying for a
// while, because the pipe serves one copy at a time.
func tellFirst(name, _, message string) error {
	path, _, err := pipeName(name)
	if err != nil {
		return err
	}
	path16, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		pipe, err := windows.CreateFile(path16, windows.GENERIC_WRITE|windows.READ_CONTROL, 0, nil, windows.OPEN_EXISTING, 0, 0)
		if err == nil {
			defer windows.CloseHandle(pipe)
			if err := madeByThisUser(pipe); err != nil {
				return err
			}
			var written uint32
			return windows.WriteFile(pipe, []byte(message), &written, nil)
		}
		if time.Now().After(deadline) {
			return errors.New("another copy is running but did not answer")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
