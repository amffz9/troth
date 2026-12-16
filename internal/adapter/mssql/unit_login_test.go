package mssql

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

// TDS packet types and prelogin encryption answers (MS-TDS 2.2.3.1, 2.2.6.5).
const (
	packetPrelogin   = 0x12
	packetReply      = 0x04
	packetLogin      = 0x10
	encryptionOff    = 0
	encryptionOn     = 1
	encryptionAbsent = 2
)

// fakeServer plays the server's side of one login up to the login packet and
// records what the client sent before and after encryption began.
type fakeServer struct {
	port      int
	clear     bytes.Buffer // everything read from the socket
	decrypted bytes.Buffer // everything read inside TLS
	done      chan struct{}
}

// startFakeServer answers the prelogin with encryption and, if the client
// goes on, offers leaf in a TLS handshake.
func startFakeServer(t *testing.T, encryption byte, leaf *testkit.Leaf) *fakeServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &fakeServer{port: listener.Addr().(*net.TCPAddr).Port, done: make(chan struct{})}
	go func() {
		defer close(server.done)
		defer listener.Close()
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		defer connection.Close()
		connection.SetDeadline(time.Now().Add(5 * time.Second))
		server.serve(connection, encryption, leaf)
	}()
	return server
}

func (s *fakeServer) serve(connection net.Conn, encryption byte, leaf *testkit.Leaf) {
	framed := &packetConn{Conn: connection, from: io.TeeReader(connection, &s.clear), framed: true}
	if _, err := framed.readPacket(); err != nil {
		return
	}
	// One option, ENCRYPTION, whose value is at offset 6, then the terminator.
	framed.replyType = packetReply
	framed.Write([]byte{1, 0, 6, 0, 1, 0xff, encryption})
	framed.replyType = packetPrelogin

	// SQL Server offers at most TLS 1.2 in this form of TDS.
	encrypted := tls.Server(framed, &tls.Config{Certificates: []tls.Certificate{leaf.TLS}, MaxVersion: tls.VersionTLS12})
	if err := encrypted.Handshake(); err != nil {
		io.Copy(io.Discard, framed.from) // anything the client still sends
		return
	}
	framed.framed = false
	received := make([]byte, 4096)
	n, _ := encrypted.Read(received)
	s.decrypted.Write(received[:n])
}

// packetConn puts the TLS handshake into TDS packets, as the protocol wants,
// until framed is switched off.
type packetConn struct {
	net.Conn
	from      io.Reader
	framed    bool
	replyType byte
	pending   []byte
}

func (c *packetConn) readPacket() ([]byte, error) {
	header := make([]byte, 8)
	if _, err := io.ReadFull(c.from, header); err != nil {
		return nil, err
	}
	body := make([]byte, int(binary.BigEndian.Uint16(header[2:4]))-len(header))
	_, err := io.ReadFull(c.from, body)
	return body, err
}

func (c *packetConn) Read(b []byte) (int, error) {
	if len(c.pending) == 0 && !c.framed {
		return c.from.Read(b)
	}
	if len(c.pending) == 0 {
		body, err := c.readPacket()
		if err != nil {
			return 0, err
		}
		c.pending = body
	}
	n := copy(b, c.pending)
	c.pending = c.pending[n:]
	return n, nil
}

func (c *packetConn) Write(b []byte) (int, error) {
	if !c.framed {
		return c.Conn.Write(b)
	}
	packet := []byte{c.replyType, 1, 0, 0, 0, 0, 1, 0}
	binary.BigEndian.PutUint16(packet[2:4], uint16(len(packet)+len(b)))
	if _, err := c.Conn.Write(append(packet, b...)); err != nil {
		return 0, err
	}
	return len(b), nil
}

// inLoginPacket is text as a login packet carries it: UTF-16, and for a
// password each byte also has its halves swapped and is XORed with A5.
func inLoginPacket(text string, isPassword bool) []byte {
	var out []byte
	for _, character := range []byte(text) { // ASCII only
		for _, b := range []byte{character, 0} {
			if isPassword {
				b = (b<<4 | b>>4) ^ 0xA5
			}
			out = append(out, b)
		}
	}
	return out
}

// Nothing of the login leaves before the certificate check has passed. When
// the check refuses, the error names the certificate that was presented, in
// the form a profile remembers; when none was presented it names none.
func TestLoginWaitsForCertificateCheck(t *testing.T) {
	const user, password = "login_name", "Secr3t!Pass"
	ca, err := testkit.NewCA()
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := ca.Issue("db.test", []string{"db.test"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	remembers := func(hash string) func(*model.Profile) {
		return func(p *model.Profile) { p.TLSPolicy, p.PinnedCert = model.TLSPinFirstUse, hash }
	}
	verifies := func(p *model.Profile) { p.TLSPolicy, p.TLSName = model.TLSVerify, "other.test" }
	trusts := func(p *model.Profile) { p.TLSPolicy = model.TLSTrustAnyway }

	cases := []struct {
		scenario   string
		encryption byte
		policy     func(*model.Profile)
		presented  string
		loginSent  bool
	}{
		{"another certificate is remembered", encryptionOn, remembers("00ff"), leaf.SHA256, false},
		{"the name does not match", encryptionOn, verifies, leaf.SHA256, false},
		{"the server has no encryption", encryptionAbsent, trusts, "", false},
		{"the server offers to encrypt the login only", encryptionOff, trusts, "", false},
		{"this certificate is remembered", encryptionOn, remembers(leaf.SHA256), "", true},
	}
	for _, c := range cases {
		t.Run(c.scenario, func(t *testing.T) {
			server := startFakeServer(t, c.encryption, leaf)
			profile := profileFor("127.0.0.1", server.port, user)
			c.policy(&profile)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			_, err := New(Options{RootCAs: ca.Pool()}).Open(ctx, profile, password) // the fake never completes a login
			<-server.done

			var failure *model.Error
			if !asModelError(err, &failure) {
				t.Fatalf("got %v", err)
			}
			if !c.loginSent && failure.Kind != model.ErrTLS {
				t.Errorf("kind %s, want %s: %v", failure.Kind, model.ErrTLS, err)
			}
			if failure.PresentedCert != c.presented {
				t.Errorf("presented certificate %q, want %q", failure.PresentedCert, c.presented)
			}
			for what, secret := range map[string][]byte{"login name": inLoginPacket(user, false), "password": inLoginPacket(password, true)} {
				if bytes.Contains(server.clear.Bytes(), secret) {
					t.Errorf("the %s was sent unencrypted", what)
				}
				if sent := bytes.Contains(server.decrypted.Bytes(), secret); sent != c.loginSent {
					t.Errorf("the %s was sent inside TLS: %v, want %v", what, sent, c.loginSent)
				}
			}
			if !c.loginSent && server.decrypted.Len() > 0 {
				t.Errorf("%d bytes followed a refused certificate", server.decrypted.Len())
			}
			if c.loginSent && server.decrypted.Bytes()[0] != packetLogin {
				t.Errorf("the first encrypted packet has type %#x, want a login", server.decrypted.Bytes()[0])
			}
		})
	}
}
