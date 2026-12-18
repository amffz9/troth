package mysql

import (
	"crypto/rand"
	"crypto/rsa"
	"sync"

	mysqldrv "github.com/go-sql-driver/mysql"
)

// Without TLS, caching_sha2_password (when the server's cache misses) and
// sha256_password encrypt the password to the server's RSA key, which the
// driver asks the server for over the same connection. Whoever poses as the
// server then hands over a key of their own and reads the password. The
// driver has no setting that refuses this, but it uses a key it is given
// instead of asking. Under trust-unverified it is given this one, whose
// private half was never kept: the password it encrypts can be read by
// nobody, and the server refuses the login. mysql_native_password and
// client_ed25519, which never send the password, are not affected; over TLS
// the driver does not use the key.

const unreadableKeyName = "troth-unreadable"

var registerUnreadableKey = sync.OnceValue(func() error {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return err
	}
	mysqldrv.RegisterServerPubKey(unreadableKeyName, &key.PublicKey)
	return nil
})
