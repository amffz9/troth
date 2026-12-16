package testkit

import (
	"crypto/rand"
	"io"
	"net"
	"strconv"
	"sync"
	"time"
)

// Mode is what the proxy does with new connections.
type Mode int

const (
	Pass          Mode = iota // forward to the target
	Refuse                    // nothing listens: the connection is refused
	Stall                     // accept, read and discard, never answer
	CloseOnAccept             // accept, then close at once
	ResetOnAccept             // accept, then reset at once
	ResetAfter                // forward, then reset once N bytes came back from the server
	Garbage                   // accept and answer with random bytes
)

// Proxy is a TCP proxy on 127.0.0.1 whose behaviour can be changed while it
// runs. Existing connections can be frozen (nothing forwarded either way,
// nothing closed) to imitate a network that drops.
type Proxy struct {
	port int

	mu              sync.Mutex
	cond            *sync.Cond
	listener        net.Listener
	mode            Mode
	target          string
	resetAfterBytes int64
	frozen          bool
	closed          bool
	connections     map[net.Conn]struct{}
	accepted        int
}

// NewProxy listens on a free 127.0.0.1 port and forwards to target.
func NewProxy(target string) (*Proxy, error) {
	port, err := FreePort()
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	proxy := &Proxy{listener: listener, target: target, connections: map[net.Conn]struct{}{}, port: port}
	proxy.cond = sync.NewCond(&proxy.mu)
	go proxy.serve(listener)
	return proxy, nil
}

func (p *Proxy) Port() int    { return p.port }
func (p *Proxy) Addr() string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(p.port)) }

// Accepted counts connections accepted so far.
func (p *Proxy) Accepted() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.accepted
}

// SetMode changes what happens to new connections. Refuse closes the listener;
// leaving Refuse listens again on the same port.
func (p *Proxy) SetMode(mode Mode) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if mode == Refuse && p.listener != nil {
		p.listener.Close()
		p.listener = nil
	}
	if mode != Refuse && p.listener == nil && !p.closed {
		listener, err := net.Listen("tcp", p.Addr())
		if err != nil {
			return err
		}
		p.listener = listener
		go p.serve(listener)
	}
	p.mode = mode
	return nil
}

// SetResetAfter forwards new connections until n bytes have come back from
// the server, then resets both sides.
func (p *Proxy) SetResetAfter(bytes int64) error {
	p.mu.Lock()
	p.resetAfterBytes = bytes
	p.mu.Unlock()
	return p.SetMode(ResetAfter)
}

// Redirect sends new connections to another target. Connections already
// open keep their server; use ResetAll to end those (row M3).
func (p *Proxy) Redirect(target string) {
	p.mu.Lock()
	p.target = target
	p.mu.Unlock()
}

// Freeze stops or resumes forwarding on every live connection.
func (p *Proxy) Freeze(frozen bool) {
	p.mu.Lock()
	p.frozen = frozen
	p.mu.Unlock()
	p.cond.Broadcast()
}

// ResetAll resets every live connection.
func (p *Proxy) ResetAll() {
	p.mu.Lock()
	connections := make([]net.Conn, 0, len(p.connections))
	for connection := range p.connections {
		connections = append(connections, connection)
	}
	p.mu.Unlock()
	for _, connection := range connections {
		reset(connection)
	}
}

func (p *Proxy) Close() {
	p.mu.Lock()
	p.closed = true
	if p.listener != nil {
		p.listener.Close()
		p.listener = nil
	}
	p.frozen = false
	connections := make([]net.Conn, 0, len(p.connections))
	for connection := range p.connections {
		connections = append(connections, connection)
	}
	p.mu.Unlock()
	p.cond.Broadcast()
	for _, connection := range connections {
		connection.Close()
	}
}

func reset(connection net.Conn) {
	if tcpConn, ok := connection.(*net.TCPConn); ok {
		tcpConn.SetLinger(0)
	}
	connection.Close()
}

func (p *Proxy) track(connection net.Conn, open bool) {
	p.mu.Lock()
	if open {
		p.connections[connection] = struct{}{}
	} else {
		delete(p.connections, connection)
	}
	p.mu.Unlock()
}

func (p *Proxy) serve(listener net.Listener) {
	for {
		client, err := listener.Accept()
		if err != nil {
			return
		}
		p.mu.Lock()
		p.accepted++
		mode, target, resetAfter := p.mode, p.target, p.resetAfterBytes
		p.mu.Unlock()
		go p.handle(client, mode, target, resetAfter)
	}
}

func (p *Proxy) handle(client net.Conn, mode Mode, target string, resetAfterBytes int64) {
	p.track(client, true)
	defer p.track(client, false)
	switch mode {
	case CloseOnAccept:
		client.Close()
		return
	case ResetOnAccept:
		reset(client)
		return
	case Stall:
		io.Copy(io.Discard, client)
		client.Close()
		return
	case Garbage:
		buf := make([]byte, 512)
		rand.Read(buf)
		client.Write(buf)
		io.Copy(io.Discard, client)
		client.Close()
		return
	}
	server, err := net.DialTimeout("tcp", target, 5*time.Second)
	if err != nil {
		reset(client)
		return
	}
	p.track(server, true)
	defer p.track(server, false)
	limit := int64(-1)
	if mode == ResetAfter {
		limit = resetAfterBytes
	}
	done := make(chan struct{}, 2)
	go func() { p.pipe(server, client, -1, nil); done <- struct{}{} }()
	go func() {
		p.pipe(client, server, limit, func() { reset(client); reset(server) })
		done <- struct{}{}
	}()
	<-done
	client.Close()
	server.Close()
	<-done
}

// pipe copies src to dst, waiting while frozen. With limit >= 0 it stops after
// limit bytes and calls onLimit.
func (p *Proxy) pipe(dst, src net.Conn, limit int64, onLimit func()) {
	buf := make([]byte, 32*1024)
	var sent int64
	for {
		count, err := src.Read(buf)
		if count > 0 {
			p.mu.Lock()
			for p.frozen && !p.closed {
				p.cond.Wait()
			}
			p.mu.Unlock()
			chunk := buf[:count]
			if limit >= 0 && sent+int64(count) >= limit {
				chunk = buf[:limit-sent]
				dst.Write(chunk)
				onLimit()
				return
			}
			if _, werr := dst.Write(chunk); werr != nil {
				return
			}
			sent += int64(count)
		}
		if err != nil {
			return
		}
	}
}
