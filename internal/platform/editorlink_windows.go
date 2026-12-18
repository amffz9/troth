package platform

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const drivePaths = true

func detectEditorOrigin() EditorOrigin {
	cwd, _ := os.Getwd()
	return wslOrigin(os.Getenv("WSL_DISTRO_NAME"), cwd)
}

// The editor link is a duplex named pipe whose name carries the user's SID.
// Its security descriptor names the user as owner and gives the user, and
// nobody else, access; the list is protected so nothing is inherited. Remote
// clients are rejected. The first instance is created with
// FILE_FLAG_FIRST_PIPE_INSTANCE, so the program fails rather than join a pipe
// that someone else made first. Later instances cannot carry that flag, so
// each is checked as a client checks the pipe: should all instances have
// closed and someone else made the pipe meanwhile, the new one would join
// theirs. The server also checks the account of every client that connects,
// and a client checks the owner and the access list before it sends anything.

const pipeBufferSize = 64 << 10

func editorPipeName(name string) (string, *windows.SID, error) {
	return pipeName(name) // the same form as the single-instance pipe: name-SID
}

// editorPipeSDDL: owner is the user, the user has full access, nobody else any.
func editorPipeSDDL(sid *windows.SID) string {
	return "O:" + sid.String() + "D:P(A;;FA;;;" + sid.String() + ")"
}

type pipeListener struct {
	path   string
	path16 *uint16
	attrs  *windows.SecurityAttributes
	user   *windows.SID // the only account whose pipe and clients are accepted

	acceptMu sync.Mutex // one Accept at a time; Close waits for it
	stop     windows.Handle
	mu       sync.Mutex
	closed   bool
	next     windows.Handle // the instance that waits for the next client
	op       *pipeOp
}

type pipeOp struct {
	o windows.Overlapped
}

func newPipeOp() (*pipeOp, error) {
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	op := &pipeOp{}
	op.o.HEvent = ev
	return op, nil
}

func (op *pipeOp) reset() {
	ev := op.o.HEvent
	op.o = windows.Overlapped{HEvent: ev}
	_ = windows.ResetEvent(ev)
}

func (op *pipeOp) close() { _ = windows.CloseHandle(op.o.HEvent) }

func listenEditor(name, _ string) (net.Listener, error) {
	path, sid, err := editorPipeName(name + "-editor")
	if err != nil {
		return nil, err
	}
	descriptor, err := windows.SecurityDescriptorFromString(editorPipeSDDL(sid))
	if err != nil {
		return nil, err
	}
	path16, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	l := &pipeListener{path: path, path16: path16, user: sid,
		attrs: &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: descriptor}}
	if l.next, err = l.instance(true); err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_PIPE_BUSY) {
			return nil, fmt.Errorf("the editor link %s is already in use: %w", path, err)
		}
		return nil, err
	}
	if l.stop, err = windows.CreateEvent(nil, 1, 0, nil); err != nil {
		windows.CloseHandle(l.next)
		return nil, err
	}
	if l.op, err = newPipeOp(); err != nil {
		windows.CloseHandle(l.next)
		windows.CloseHandle(l.stop)
		return nil, err
	}
	return l, nil
}

func (l *pipeListener) instance(first bool) (windows.Handle, error) {
	flags := uint32(windows.PIPE_ACCESS_DUPLEX | windows.FILE_FLAG_OVERLAPPED)
	if first {
		flags |= windows.FILE_FLAG_FIRST_PIPE_INSTANCE
	}
	h, err := windows.CreateNamedPipe(l.path16, flags,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
		windows.PIPE_UNLIMITED_INSTANCES, pipeBufferSize, pipeBufferSize, 0, l.attrs)
	if err != nil || first {
		return h, err
	}
	// A later instance takes the descriptor of the pipe it joins, not ours.
	if err := checkEditorPipe(h, l.user); err != nil {
		windows.CloseHandle(h)
		return 0, err
	}
	return h, nil
}

// pipeClientIs reports whether the process at the other end of a connected
// instance runs as user. A client that cannot be identified is refused.
func pipeClientIs(h windows.Handle, user *windows.SID) bool {
	var pid uint32
	if windows.GetNamedPipeClientProcessId(h, &pid) != nil {
		return false
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(process)
	var token windows.Token
	if windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token) != nil {
		return false
	}
	defer token.Close()
	tu, err := token.GetTokenUser()
	return err == nil && tu.User.Sid.Equals(user)
}

func (l *pipeListener) Accept() (net.Conn, error) {
	l.acceptMu.Lock()
	defer l.acceptMu.Unlock()
	for {
		l.mu.Lock()
		closed := l.closed
		l.mu.Unlock()
		if closed {
			return nil, net.ErrClosed
		}
		if l.next == 0 {
			h, err := l.instance(false)
			if err != nil {
				time.Sleep(100 * time.Millisecond) // a failure must not spin
				continue
			}
			l.next = h
		}
		l.op.reset()
		started := windows.ConnectNamedPipe(l.next, &l.op.o)
		_, err := waitOp(l.next, l.op, started, l.stop)
		if errors.Is(err, errStopped) {
			return nil, net.ErrClosed
		}
		if err != nil || !pipeClientIs(l.next, l.user) {
			// The client went away before it was served, or runs as another
			// account; offer the instance again.
			_ = windows.DisconnectNamedPipe(l.next)
			continue
		}
		h := l.next
		l.next = 0
		if next, err := l.instance(false); err == nil {
			l.next = next
		}
		return newPipeConn(h, editorAddr(l.path))
	}
}

func (l *pipeListener) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	l.mu.Unlock()
	_ = windows.SetEvent(l.stop)
	l.acceptMu.Lock()
	defer l.acceptMu.Unlock()
	if l.next != 0 {
		_ = windows.CloseHandle(l.next)
		l.next = 0
	}
	l.op.close()
	return windows.CloseHandle(l.stop)
}

func (l *pipeListener) Addr() net.Addr { return editorAddr(l.path) }

// waitOp finishes an overlapped operation that was just started. It gives up,
// and cancels the operation, when stop is set. It always waits for the
// operation to end, because until then Windows may still write to op.
func waitOp(h windows.Handle, op *pipeOp, started error, stop windows.Handle) (uint32, error) {
	if errors.Is(started, windows.ERROR_PIPE_CONNECTED) {
		return 0, nil
	}
	if started != nil && !errors.Is(started, windows.ERROR_IO_PENDING) {
		return 0, started
	}
	var outcome error
	event, err := windows.WaitForMultipleObjects([]windows.Handle{stop, op.o.HEvent}, false, windows.INFINITE)
	switch {
	case err != nil:
		outcome = err
	case event == windows.WAIT_OBJECT_0:
		outcome = errStopped
	}
	if outcome != nil {
		_ = windows.CancelIoEx(h, &op.o)
	}
	var count uint32
	if err := windows.GetOverlappedResult(h, &op.o, &count, true); err != nil && outcome == nil {
		outcome = err
	}
	return count, outcome
}

// pipeConn is one end of a connected pipe, server or client. Reads and writes
// can run at the same time; Close cancels both.
type pipeConn struct {
	h      windows.Handle
	addr   editorAddr
	stop   windows.Handle
	readMu sync.Mutex
	rop    *pipeOp
	rbuf   [pipeBufferSize]byte

	writeMu sync.Mutex
	wop     *pipeOp
	wbuf    [pipeBufferSize]byte

	mu     sync.Mutex
	closed bool
}

func newPipeConn(h windows.Handle, addr editorAddr) (*pipeConn, error) {
	c := &pipeConn{h: h, addr: addr}
	var err error
	if c.stop, err = windows.CreateEvent(nil, 1, 0, nil); err != nil {
		windows.CloseHandle(h)
		return nil, err
	}
	if c.rop, err = newPipeOp(); err == nil {
		c.wop, err = newPipeOp()
	}
	if err != nil {
		windows.CloseHandle(h)
		windows.CloseHandle(c.stop)
		return nil, err
	}
	return c, nil
}

func (c *pipeConn) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func (c *pipeConn) Read(p []byte) (int, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()
	if c.isClosed() {
		return 0, net.ErrClosed
	}
	if len(p) == 0 {
		return 0, nil
	}
	n := min(len(p), len(c.rbuf))
	c.rop.reset()
	started := windows.ReadFile(c.h, c.rbuf[:n], nil, &c.rop.o)
	count, err := waitOp(c.h, c.rop, started, c.stop)
	copy(p, c.rbuf[:count])
	switch {
	case errors.Is(err, errStopped), errors.Is(err, windows.ERROR_OPERATION_ABORTED):
		return int(count), net.ErrClosed
	case errors.Is(err, windows.ERROR_BROKEN_PIPE), errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED), errors.Is(err, windows.ERROR_NO_DATA):
		if count > 0 {
			return int(count), nil
		}
		return 0, io.EOF
	case err != nil:
		return int(count), err
	case count == 0:
		return 0, io.EOF
	}
	return int(count), nil
}

func (c *pipeConn) Write(p []byte) (int, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	written := 0
	for written < len(p) {
		if c.isClosed() {
			return written, net.ErrClosed
		}
		n := copy(c.wbuf[:], p[written:])
		c.wop.reset()
		started := windows.WriteFile(c.h, c.wbuf[:n], nil, &c.wop.o)
		count, err := waitOp(c.h, c.wop, started, c.stop)
		written += int(count)
		switch {
		case errors.Is(err, errStopped), errors.Is(err, windows.ERROR_OPERATION_ABORTED):
			return written, net.ErrClosed
		case errors.Is(err, windows.ERROR_BROKEN_PIPE), errors.Is(err, windows.ERROR_NO_DATA), errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED):
			return written, io.ErrClosedPipe
		case err != nil:
			return written, err
		}
	}
	return written, nil
}

func (c *pipeConn) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.mu.Unlock()
	_ = windows.SetEvent(c.stop)
	// Wait for a read or write in progress: it ends once cancelled.
	c.readMu.Lock()
	c.writeMu.Lock()
	defer c.readMu.Unlock()
	defer c.writeMu.Unlock()
	err := windows.CloseHandle(c.h)
	c.rop.close()
	c.wop.close()
	windows.CloseHandle(c.stop)
	return err
}

func (c *pipeConn) LocalAddr() net.Addr                { return c.addr }
func (c *pipeConn) RemoteAddr() net.Addr               { return c.addr }
func (c *pipeConn) SetDeadline(t time.Time) error      { return errNoDeadlines }
func (c *pipeConn) SetReadDeadline(t time.Time) error  { return errNoDeadlines }
func (c *pipeConn) SetWriteDeadline(t time.Time) error { return errNoDeadlines }

func dialEditor(name, _ string) (net.Conn, error) {
	path, sid, err := editorPipeName(name + "-editor")
	if err != nil {
		return nil, err
	}
	path16, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(2 * time.Second)
	var h windows.Handle
	for {
		// SECURITY_IDENTIFICATION: the server may learn who we are, but may not
		// act as us.
		h, err = windows.CreateFile(path16, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
		if err == nil {
			break
		}
		switch {
		case errors.Is(err, windows.ERROR_FILE_NOT_FOUND):
			return nil, ErrEditorLinkAbsent
		case errors.Is(err, windows.ERROR_PIPE_BUSY) && time.Now().Before(deadline):
			time.Sleep(20 * time.Millisecond)
			continue
		case errors.Is(err, windows.ERROR_ACCESS_DENIED):
			return nil, ErrEditorLinkForeign
		}
		return nil, err
	}
	if err := checkEditorPipe(h, sid); err != nil {
		windows.CloseHandle(h)
		return nil, err
	}
	return newPipeConn(h, editorAddr(path))
}

// checkEditorPipe accepts a pipe only when its owner is the current user and
// its protected access list grants nobody else anything.
func checkEditorPipe(h windows.Handle, sid *windows.SID) error {
	descriptor, err := windows.GetSecurityInfo(h, windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("%w: its security could not be read: %v", ErrEditorLinkForeign, err)
	}
	return checkUserOnlyDescriptor(descriptor, sid)
}

// checkUserOnlyDescriptor is the test both ends apply: owner is sid, the
// access list is protected and every entry that grants access names sid.
func checkUserOnlyDescriptor(descriptor *windows.SECURITY_DESCRIPTOR, sid *windows.SID) error {
	owner, _, err := descriptor.Owner()
	if err != nil || owner == nil || !owner.Equals(sid) {
		return fmt.Errorf("%w: another account owns it", ErrEditorLinkForeign)
	}
	ctl, _, err := descriptor.Control()
	if err != nil || ctl&windows.SE_DACL_PROTECTED == 0 {
		return fmt.Errorf("%w: its access list is inherited", ErrEditorLinkForeign)
	}
	dacl, _, err := descriptor.DACL()
	if err != nil || dacl == nil {
		return fmt.Errorf("%w: it has no access list", ErrEditorLinkForeign)
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return fmt.Errorf("%w: %v", ErrEditorLinkForeign, err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			continue
		}
		if !(*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(sid) {
			return fmt.Errorf("%w: another account may open it", ErrEditorLinkForeign)
		}
	}
	return nil
}
