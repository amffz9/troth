package mcp

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"troth/internal/platform"
)

// Between `troth mcp` and the running program: the editor link's pipe or
// socket (only the current user can open it; the proxy checks its owner before
// sending anything) under the name "<instance>-mcp". After connecting each
// side sends one line of JSON, the hello; then the proxy sends one line per
// tool call and the program answers each with one line, in any order. The
// program may send a last line saying why it ends the session.
//
//	{"troth":"mcp-link","versions":[1],"client":"Claude Desktop","clientVersion":"1.2","protocol":"2025-06-18","proxy":"troth-mcp 0.1.1"}
//	{"troth":"mcp-link","version":1,"server":"troth 0.1.1","session":"s1"}
//	{"troth":"mcp-link","error":"...","code":"off"}
//	{"id":1,"tool":"list_objects","arguments":{"database":"db_..."}}
//	{"id":1,"result":{"content":[...],"structuredContent":{...}}}
//	{"ended":{"reason":"off"|"ended","message":"..."}}

const (
	linkMagic   = "mcp-link"
	linkVersion = 1
	// LinkSuffix is added to the program's instance name to name the link.
	LinkSuffix = "-mcp"

	maxHelloLine  = 4096
	maxLinkLine   = 6*maxSuggestionSize + maxHelloLine // a call, from the proxy: its arguments, whose <, > and & are written as six bytes
	maxAnswerLine = maxResultBytes * 8                 // an answer: its JSON twice, once escaped as text
	helloTimeout  = 3 * time.Second
)

var linkVersions = []int{1}

type ClientHello struct {
	Troth         string `json:"troth"`
	Versions      []int  `json:"versions"`
	Client        string `json:"client,omitempty"`
	ClientVersion string `json:"clientVersion,omitempty"`
	Protocol      string `json:"protocol,omitempty"`
	Proxy         string `json:"proxy,omitempty"`
}

type ServerHello struct {
	Troth   string `json:"troth"`
	Version int    `json:"version,omitempty"`
	Server  string `json:"server,omitempty"`
	Session string `json:"session,omitempty"`
	Error   string `json:"error,omitempty"`
	// Code is "off" (the proxy keeps trying quietly), "busy", "closing" or
	// "version".
	Code string `json:"code,omitempty"`
}

type linkRequest struct {
	ID        uint64          `json:"id"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

type linkMessage struct {
	ID     uint64      `json:"id,omitempty"`
	Result *ToolResult `json:"result,omitempty"`
	Ended  *linkEnded  `json:"ended,omitempty"`
}

type linkEnded struct {
	Reason  string `json:"reason"` // "off": MCP was turned off; "ended": the user ended this session
	Message string `json:"message"`
}

// withTimeout closes c if f has not returned in time; a pipe has no deadlines.
func withTimeout(c io.Closer, f func() error) error {
	done := make(chan struct{})
	var expired atomic.Bool
	go func() {
		select {
		case <-done:
		case <-time.After(helloTimeout):
			expired.Store(true)
			c.Close()
		}
	}()
	err := f()
	close(done)
	if expired.Load() {
		return errors.New("mcp: no hello in time")
	}
	return err
}

// Listener accepts `troth mcp` proxies for a hub.
type Listener struct {
	ln      net.Listener
	hub     *Hub
	version string
	done    chan struct{}
	conns   sync.WaitGroup
}

// Listen opens the MCP link of the program called name in the private
// folder dir.
func Listen(name, dir string, hub *Hub, version string) (*Listener, error) {
	ln, err := platform.ListenEditor(name+LinkSuffix, dir)
	if err != nil {
		return nil, err
	}
	return Serve(ln, hub, version), nil
}

// Serve serves the proxies that ln accepts.
func Serve(ln net.Listener, hub *Hub, version string) *Listener {
	l := &Listener{ln: ln, hub: hub, version: version, done: make(chan struct{})}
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
			_ = HandleConn(conn, l.hub, l.version)
		}()
	}
}

// Close stops accepting proxies. Sessions end with the hub's Close.
func (l *Listener) Close() error {
	err := l.ln.Close()
	<-l.done
	return err
}

// HandleConn completes the hello on one connection and serves its session
// until it ends.
func HandleConn(conn io.ReadWriteCloser, hub *Hub, version string) error {
	r := newLineReader(conn, maxLinkLine)
	var s *session
	err := withTimeout(conn, func() error {
		line, err := r.next()
		if err != nil {
			return err
		}
		out := &lineWriter{w: conn}
		var hello ClientHello
		if len(line) > maxHelloLine || json.Unmarshal(line, &hello) != nil || hello.Troth != linkMagic {
			_ = out.write(ServerHello{Troth: linkMagic, Error: "not an MCP link hello", Code: "version"})
			return errors.New("mcp: not an MCP link hello")
		}
		if !slices.Contains(hello.Versions, linkVersion) {
			_ = out.write(ServerHello{Troth: linkMagic, Error: "This Troth speaks another MCP link version. Use the troth program of the running Troth.", Code: "version"})
			return errors.New("mcp: no common link version")
		}
		admitted, code, message := hub.admit(hello, conn)
		if admitted == nil {
			_ = out.write(ServerHello{Troth: linkMagic, Error: message, Code: code})
			return errors.New("mcp: refused: " + code)
		}
		s = admitted
		defer s.wmu.Unlock()
		return s.out.write(ServerHello{Troth: linkMagic, Version: linkVersion, Server: "troth " + version, Session: string(s.id)})
	})
	if err != nil {
		if s != nil {
			hub.dropped(s)
		}
		conn.Close()
		return err
	}
	hub.emit("sessions")
	hub.serve(s, r)
	return nil
}

// clientHandshake sends the proxy's hello and reads the answer. A refusal
// comes back as a *refusedError.
func clientHandshake(conn io.ReadWriteCloser, r *lineReader, hello ClientHello) (ServerHello, error) {
	var answer ServerHello
	err := withTimeout(conn, func() error {
		if err := (&lineWriter{w: conn}).write(hello); err != nil {
			return err
		}
		line, err := r.next()
		if err != nil {
			return err
		}
		if json.Unmarshal(line, &answer) != nil || answer.Troth != linkMagic {
			return errors.New("mcp: the answer is not an MCP link hello")
		}
		if answer.Error != "" {
			return &refusedError{code: answer.Code, message: answer.Error}
		}
		if answer.Version != linkVersion {
			return &refusedError{code: "version", message: "This Troth speaks another MCP link version. Use the troth program of the running Troth."}
		}
		return nil
	})
	return answer, err
}

type refusedError struct{ code, message string }

func (e *refusedError) Error() string { return "mcp: Troth refused: " + e.message }
