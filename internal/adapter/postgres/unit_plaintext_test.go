package postgres

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"troth/internal/model"
)

// Under trust-unverified a server without TLS is logged in to in plain text.
// Anyone on the way can pose as that server, so the password must not be sent:
// a request for it in clear text or as an MD5 hash ends the login (review S10).
func TestPlainLoginNeverSendsThePassword(t *testing.T) {
	for _, method := range []struct {
		name string
		code uint32
		salt []byte
	}{{"clear text", 3, nil}, {"MD5", 5, []byte{1, 2, 3, 4}}} {
		t.Run(method.name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			server := &passwordAsker{code: method.code, salt: method.salt}
			go server.serve(listener)

			profile := model.Profile{ID: "p", Engine: model.EnginePostgres, Host: "127.0.0.1",
				Port: listener.Addr().(*net.TCPAddr).Port, TLSPolicy: model.TLSTrustAnyway, User: "postgres"}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			conn, err := New(Options{}).Open(ctx, profile, "secret")
			if err == nil {
				conn.Close()
				t.Fatal("the login succeeded")
			}
			if server.plainLogins() == 0 {
				t.Fatalf("the login was not tried again without TLS: %v", err)
			}
			if server.passwordSent() {
				t.Errorf("the password was sent when the server asked for it by %s", method.name)
			}
			if errorKind(err) != model.ErrTLS || !strings.Contains(err.Error(), "does not send it") {
				t.Errorf("refusal: %v", err)
			}
		})
	}
}

// passwordAsker answers the request for TLS with 'N' and every login with a
// request for the password, and records whether a password message came.
type passwordAsker struct {
	code uint32
	salt []byte

	mu     sync.Mutex
	logins int
	sent   bool
}

func (s *passwordAsker) plainLogins() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.logins
}

func (s *passwordAsker) passwordSent() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sent
}

func (s *passwordAsker) serve(listener net.Listener) {
	for {
		client, err := listener.Accept()
		if err != nil {
			return
		}
		go s.answer(client)
	}
}

const sslRequestCode = 80877103

func (s *passwordAsker) answer(client net.Conn) {
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(15 * time.Second))
	for {
		var header [8]byte
		if _, err := io.ReadFull(client, header[:]); err != nil {
			return
		}
		length := binary.BigEndian.Uint32(header[:4])
		if binary.BigEndian.Uint32(header[4:]) == sslRequestCode {
			if _, err := client.Write([]byte{'N'}); err != nil {
				return
			}
			continue
		}
		if _, err := io.CopyN(io.Discard, client, int64(length)-8); err != nil {
			return
		}
		break
	}
	s.mu.Lock()
	s.logins++
	s.mu.Unlock()
	request := []byte{'R', 0, 0, 0, 0, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(request[1:5], uint32(8+len(s.salt)))
	binary.BigEndian.PutUint32(request[5:9], s.code)
	if _, err := client.Write(append(request, s.salt...)); err != nil {
		return
	}
	var kind [1]byte
	if _, err := io.ReadFull(client, kind[:]); err == nil && kind[0] == 'p' {
		s.mu.Lock()
		s.sent = true
		s.mu.Unlock()
	}
}
