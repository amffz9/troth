package mysql

import (
	"bytes"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeServer speaks just enough of the MySQL protocol for tests that need
// no real server: a greeting, TLS if asked, a login it always accepts, and
// answers to COM_QUERY. It records every packet it received, so a test can
// say what the client sent, and when.
type fakeServer struct {
	t        *testing.T
	listener net.Listener
	tls      *tls.Config // nil: TLS is not offered
	// answer gives the reply to a query; nil means an OK packet.
	answer func(query string) *fakeResult

	mu       sync.Mutex
	received [][]byte // payloads, in order
	tlsDone  bool     // a TLS handshake completed
}

type fakeResult struct {
	columns []fakeColumn
	rows    [][]*string
	status  uint16
	// For an OK packet:
	affected uint64
	err      *fakeError
}

type fakeColumn struct {
	name      string
	fieldType byte
	charset   uint16
	flags     uint16
}

type fakeError struct {
	number  uint16
	message string
}

func newFakeServer(t *testing.T, tlsConfig *tls.Config) *fakeServer {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &fakeServer{t: t, listener: listener, tls: tlsConfig}
	t.Cleanup(func() { listener.Close() })
	go server.serve()
	return server
}

func (s *fakeServer) port() int { return s.listener.Addr().(*net.TCPAddr).Port }

func (s *fakeServer) packets() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]byte(nil), s.received...)
}

func (s *fakeServer) serve() {
	for {
		connection, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.session(connection)
	}
}

// Capability flags (MySQL protocol).
const (
	capLongPassword   = 0x00000001
	capProtocol41     = 0x00000200
	capSSL            = 0x00000800
	capTransactions   = 0x00002000
	capSecureConn     = 0x00008000
	capMultiResults   = 0x00020000
	capPluginAuth     = 0x00080000
	capConnectWithDB  = 0x00000008
	fakeServerVersion = "8.4.0-fake"
)

type fakeConn struct {
	conn     net.Conn
	sequence byte
}

func (c *fakeConn) read() ([]byte, error) {
	header := make([]byte, 4)
	if _, err := io.ReadFull(c.conn, header); err != nil {
		return nil, err
	}
	length := int(header[0]) | int(header[1])<<8 | int(header[2])<<16
	c.sequence = header[3] + 1
	payload := make([]byte, length)
	_, err := io.ReadFull(c.conn, payload)
	return payload, err
}

func (c *fakeConn) write(payload []byte) error {
	header := []byte{byte(len(payload)), byte(len(payload) >> 8), byte(len(payload) >> 16), c.sequence}
	c.sequence++
	_, err := c.conn.Write(append(header, payload...))
	return err
}

func (s *fakeServer) record(payload []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.received = append(s.received, payload)
}

func (s *fakeServer) session(connection net.Conn) {
	defer connection.Close()
	c := &fakeConn{conn: connection}
	capabilities := uint32(capLongPassword | capProtocol41 | capTransactions | capSecureConn | capMultiResults | capPluginAuth | capConnectWithDB)
	if s.tls != nil {
		capabilities |= capSSL
	}
	greeting := []byte{10}
	greeting = append(greeting, fakeServerVersion...)
	greeting = append(greeting, 0)
	greeting = binary.LittleEndian.AppendUint32(greeting, 77) // connection id
	greeting = append(greeting, "abcdefgh"...)                // scramble, part 1
	greeting = append(greeting, 0)
	greeting = binary.LittleEndian.AppendUint16(greeting, uint16(capabilities))
	greeting = append(greeting, 45) // utf8mb4_general_ci
	greeting = binary.LittleEndian.AppendUint16(greeting, 2)
	greeting = binary.LittleEndian.AppendUint16(greeting, uint16(capabilities>>16))
	greeting = append(greeting, 21)
	greeting = append(greeting, make([]byte, 10)...)
	greeting = append(greeting, "ijklmnopqrst"...) // scramble, part 2
	greeting = append(greeting, 0)
	greeting = append(greeting, "mysql_native_password"...)
	greeting = append(greeting, 0)
	if c.write(greeting) != nil {
		return
	}
	payload, err := c.read()
	if err != nil {
		return
	}
	s.record(payload)
	if len(payload) >= 4 && binary.LittleEndian.Uint32(payload)&capSSL != 0 {
		if s.tls == nil {
			return
		}
		secured := tls.Server(connection, s.tls)
		if secured.Handshake() != nil {
			return
		}
		s.mu.Lock()
		s.tlsDone = true
		s.mu.Unlock()
		c.conn = secured
		if payload, err = c.read(); err != nil {
			return
		}
		s.record(payload)
	}
	if c.write(okPacket(0, 2)) != nil {
		return
	}
	for {
		c.sequence = 0
		payload, err := c.read()
		if err != nil || len(payload) == 0 {
			return
		}
		s.record(payload)
		if payload[0] == 0x01 { // COM_QUIT
			return
		}
		var result *fakeResult
		if payload[0] == 0x03 && s.answer != nil {
			result = s.answer(string(payload[1:]))
		}
		if !s.reply(c, result) {
			return
		}
	}
}

func okPacket(affected uint64, status uint16) []byte {
	packet := []byte{0}
	packet = appendLength(packet, affected)
	packet = appendLength(packet, 0)
	packet = binary.LittleEndian.AppendUint16(packet, status)
	return binary.LittleEndian.AppendUint16(packet, 0)
}

func eofPacket(status uint16) []byte {
	packet := []byte{0xfe, 0, 0}
	return binary.LittleEndian.AppendUint16(packet, status)
}

func appendLength(packet []byte, n uint64) []byte {
	if n < 251 {
		return append(packet, byte(n))
	}
	packet = append(packet, 0xfc)
	return binary.LittleEndian.AppendUint16(packet, uint16(n))
}

func appendText(packet []byte, text string) []byte {
	return append(appendLength(packet, uint64(len(text))), text...)
}

func (s *fakeServer) reply(c *fakeConn, result *fakeResult) bool {
	switch {
	case result == nil:
		return c.write(okPacket(0, 2)) == nil
	case result.err != nil:
		packet := []byte{0xff}
		packet = binary.LittleEndian.AppendUint16(packet, result.err.number)
		packet = append(packet, "#HY000"...)
		packet = append(packet, result.err.message...)
		return c.write(packet) == nil
	case result.columns == nil:
		return c.write(okPacket(result.affected, result.status)) == nil
	}
	if c.write(appendLength(nil, uint64(len(result.columns)))) != nil {
		return false
	}
	for _, column := range result.columns {
		definition := appendText(nil, "def")
		for _, part := range []string{"", "", "", column.name, column.name} {
			definition = appendText(definition, part)
		}
		definition = append(definition, 0x0c)
		definition = binary.LittleEndian.AppendUint16(definition, column.charset)
		definition = binary.LittleEndian.AppendUint32(definition, 255)
		definition = append(definition, column.fieldType)
		definition = binary.LittleEndian.AppendUint16(definition, column.flags)
		definition = append(definition, 0x1f, 0, 0)
		if c.write(definition) != nil {
			return false
		}
	}
	if c.write(eofPacket(result.status)) != nil {
		return false
	}
	for _, row := range result.rows {
		var packet []byte
		for _, value := range row {
			if value == nil {
				packet = append(packet, 0xfb)
			} else {
				packet = appendText(packet, *value)
			}
		}
		if c.write(packet) != nil {
			return false
		}
	}
	return c.write(eofPacket(result.status)) == nil
}

// sentAfterGreeting says, in words, what the client sent: whether its login
// (user name and password answer) reached the server.
func loginSent(packets [][]byte, user string) bool {
	for _, packet := range packets {
		if bytes.Contains(packet, []byte(user+"\x00")) {
			return true
		}
	}
	return false
}

func text(s string) *string { return &s }

var _ = strconv.Itoa
var _ = strings.Contains
