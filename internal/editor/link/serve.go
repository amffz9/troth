package link

import (
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"troth/internal/editor/lsp"
	"troth/internal/platform"
)

// Listener is the desktop side of the link: it accepts editors and runs each
// through the language server.
type Listener struct {
	ln      net.Listener
	srv     *lsp.Server
	version string
	done    chan struct{}
	conns   sync.WaitGroup
}

// Listen opens the link called name (the program's instance name) in the
// private folder dir, and serves editors with srv until Close.
func Listen(name, dir string, srv *lsp.Server, version string) (*Listener, error) {
	ln, err := platform.ListenEditor(name, dir)
	if err != nil {
		return nil, err
	}
	return Serve(ln, srv, version), nil
}

// Serve serves editors that ln accepts.
func Serve(ln net.Listener, srv *lsp.Server, version string) *Listener {
	l := &Listener{ln: ln, srv: srv, version: version, done: make(chan struct{})}
	go l.run()
	return l
}

func (l *Listener) run() {
	defer close(l.done)
	for {
		conn, err := l.ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			// An error that stays, such as no file descriptor left, must not
			// keep a processor busy.
			time.Sleep(100 * time.Millisecond)
			continue
		}
		l.conns.Add(1)
		go func() {
			defer l.conns.Done()
			_ = HandleConn(conn, l.srv, l.version)
		}()
	}
}

// Close stops accepting editors. Sessions end with the server's Close.
func (l *Listener) Close() error {
	err := l.ln.Close()
	<-l.done
	return err
}

// HandleConn completes the hello on one connection and runs its LSP session.
func HandleConn(conn io.ReadWriteCloser, srv *lsp.Server, version string) error {
	hello, err := ServerHandshake(conn, "troth "+version)
	if err != nil {
		conn.Close()
		return err
	}
	return srv.Serve(conn, lsp.Peer{Origin: hello.Origin})
}
