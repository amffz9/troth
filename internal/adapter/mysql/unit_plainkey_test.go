package mysql

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"net"
	"strings"
	"sync"
	"testing"

	"troth/internal/model"
)

// Under trust-unverified a server without TLS is logged in to in plain text.
// Someone posing as that server asks for the password in full
// (caching_sha2_password after a cache miss) and, when the client asks for
// the server's RSA key, hands over a key of its own. The password must not
// become readable that way (review S10).
func TestPlainLoginDoesNotTakeTheServersKey(t *testing.T) {
	attacker := newKeyThief(t)
	_, err := openUnit(t, unitProfile(attacker.port(), model.TLSTrustAnyway, ""), Options{})
	if err == nil {
		t.Fatal("the login succeeded")
	}
	asked, read := attacker.outcome()
	if asked {
		t.Error("the client asked a server without TLS for its RSA key")
	}
	if read != "" {
		t.Errorf("the server read the password %q", read)
	}
	if kindOf(err) != model.ErrLoginRefused || !strings.Contains(err.Error(), plainRefusalNote) {
		t.Errorf("refusal: %v", err)
	}
}

// keyThief offers no TLS, asks for full authentication, gives its own key
// when asked for one, and decrypts what comes back.
type keyThief struct {
	listener net.Listener
	key      *rsa.PrivateKey

	mu        sync.Mutex
	askedKey  bool
	plaintext string
}

func newKeyThief(t *testing.T) *keyThief {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	thief := &keyThief{listener: listener, key: key}
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go thief.session(connection)
		}
	}()
	return thief
}

func (k *keyThief) port() int { return k.listener.Addr().(*net.TCPAddr).Port }

func (k *keyThief) outcome() (askedKey bool, plaintext string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.askedKey, k.plaintext
}

const thiefScramble = "abcdefghijklmnopqrst"

func (k *keyThief) session(connection net.Conn) {
	defer connection.Close()
	c := &fakeConn{conn: connection}
	capabilities := uint32(capLongPassword | capProtocol41 | capTransactions | capSecureConn | capMultiResults | capPluginAuth)
	greeting := []byte{10}
	greeting = append(greeting, fakeServerVersion...)
	greeting = append(greeting, 0)
	greeting = binary.LittleEndian.AppendUint32(greeting, 78)
	greeting = append(greeting, thiefScramble[:8]...)
	greeting = append(greeting, 0)
	greeting = binary.LittleEndian.AppendUint16(greeting, uint16(capabilities))
	greeting = append(greeting, 45)
	greeting = binary.LittleEndian.AppendUint16(greeting, 2)
	greeting = binary.LittleEndian.AppendUint16(greeting, uint16(capabilities>>16))
	greeting = append(greeting, 21)
	greeting = append(greeting, make([]byte, 10)...)
	greeting = append(greeting, thiefScramble[8:]...)
	greeting = append(greeting, 0)
	greeting = append(greeting, "caching_sha2_password"...)
	greeting = append(greeting, 0)
	if c.write(greeting) != nil {
		return
	}
	if _, err := c.read(); err != nil { // the handshake response
		return
	}
	if c.write([]byte{0x01, 0x04}) != nil { // full authentication is needed
		return
	}
	answer, err := c.read()
	if err != nil {
		return
	}
	if len(answer) == 1 && answer[0] == 0x02 {
		k.mu.Lock()
		k.askedKey = true
		k.mu.Unlock()
		public, _ := x509.MarshalPKIXPublicKey(&k.key.PublicKey)
		if c.write(append([]byte{0x01}, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: public})...)) != nil {
			return
		}
		if answer, err = c.read(); err != nil {
			return
		}
	}
	if plain, err := rsa.DecryptOAEP(sha1.New(), nil, k.key, answer, nil); err == nil {
		for i := range plain {
			plain[i] ^= thiefScramble[i%len(thiefScramble)]
		}
		k.mu.Lock()
		k.plaintext = strings.TrimRight(string(plain), "\x00")
		k.mu.Unlock()
	}
	refusal := []byte{0xff}
	refusal = binary.LittleEndian.AppendUint16(refusal, 1045)
	refusal = append(refusal, "#28000Access denied for user"...)
	_ = c.write(refusal)
}
