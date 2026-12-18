package postgres

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"troth/internal/model"
)

// TLS is asked for on every login and checked by the profile's policy (§3.1,
// row F10), as in the SQL Server adapter. pgconn sends PostgreSQL's
// SSLRequest, and on 'S' wraps the socket with the tls.Config given here; the
// handshake runs before the startup message, so a refused certificate means
// that neither the login name nor any password was sent. The check below is
// the only one made:
//
//   - verify: chain to the roots (system, or Options.RootCAs) and name;
//   - pin-first-use: the leaf's SHA-256 must equal the profile's PinnedCert,
//     or, when that is empty, the first one seen in this Conn, which the core
//     reports for the user to remember;
//   - trust-unverified: any certificate, with the description saying so.
//
// The standard check is switched off (InsecureSkipVerify) only because
// VerifyConnection replaces it; a refusal then comes from our own code and is
// positive evidence for ErrTLS (§2 R2).
//
// A server that answers the SSLRequest with 'N' has no TLS. That is refused
// under verify and pin-first-use; under trust-unverified the login is made
// again without TLS (transport.go), and the TLS state says so. That login
// never sends the password: a server that asks for it in clear text or as an
// MD5 hash is refused, and SCRAM proves it without sending it. Someone in the
// middle still sees every statement and row, and could try to guess the
// password from the SCRAM exchange. Over TLS with a certificate that is not
// verified, a server that asks for the password in clear text gets it, and so
// does whoever holds that certificate; only verify and pin prevent that.

type tlsPolicy struct {
	mode   model.TLSPolicy
	pinned string // lower-case hex SHA-256; empty means first use
}

// tlsConfigFor returns the configuration for one login. Its check records
// its result against that login's attempt, so nothing needs to be shared
// between logins that run at the same time.
func (t *transport) tlsConfigFor(attempt *loginAttempt) *tls.Config {
	return &tls.Config{
		ServerName:         t.tlsName,
		InsecureSkipVerify: true, // replaced by VerifyConnection, for every policy
		MinVersion:         tls.VersionTLS12,
		VerifyConnection: func(state tls.ConnectionState) error {
			err := t.checkCertificate(state)
			leafHash := ""
			if len(state.PeerCertificates) > 0 {
				leafHash = certSHA256(state.PeerCertificates[0])
			}
			attempt.recordTLSCheck(leafHash, state.Version, err)
			return err
		},
	}
}

func certSHA256(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(sum[:])
}

func (t *transport) checkCertificate(state tls.ConnectionState) error {
	if len(state.PeerCertificates) == 0 {
		return errors.New("the server presented no certificate")
	}
	leaf := state.PeerCertificates[0]
	leafHash := certSHA256(leaf)
	t.mu.Lock()
	defer t.mu.Unlock()
	switch t.policy.mode {
	case model.TLSVerify:
		intermediates := x509.NewCertPool()
		for _, cert := range state.PeerCertificates[1:] {
			intermediates.AddCert(cert)
		}
		options := x509.VerifyOptions{DNSName: t.tlsName, Intermediates: intermediates, Roots: t.rootCAs}
		if _, err := leaf.Verify(options); err != nil {
			return fmt.Errorf("certificate not verified for %q: %v", t.tlsName, err)
		}
	case model.TLSPinFirstUse:
		expected := strings.ToLower(t.policy.pinned)
		if expected == "" {
			expected = t.firstUsePin
		}
		if expected != "" && expected != leafHash {
			return fmt.Errorf("certificate SHA-256 %s differs from the pinned %s", leafHash, expected)
		}
		if t.firstUsePin == "" {
			t.firstUsePin = leafHash
		}
	case model.TLSTrustAnyway:
	default:
		return errors.New("no TLS policy set")
	}
	return nil
}

// tlsState describes one session's connection in plain words (§3.1).
func (t *transport) tlsState(link linkEvidence) (description string) {
	if link.plain {
		return "NOT encrypted: the server does not offer TLS; allowed only because the profile trusts unverified connections. The password is not sent, but statements and rows can be read on the way"
	}
	version := tls.VersionName(link.tlsVersion)
	switch t.policy.mode {
	case model.TLSVerify:
		description = fmt.Sprintf("encrypted (%s); certificate chain and name %q verified", version, t.tlsName)
	case model.TLSPinFirstUse:
		if t.policy.pinned == "" {
			description = fmt.Sprintf("encrypted (%s); certificate not verified by any authority; accepted on first use and must be remembered", version)
		} else {
			description = fmt.Sprintf("encrypted (%s); certificate matches the remembered SHA-256; not verified by any authority", version)
		}
	case model.TLSTrustAnyway:
		description = fmt.Sprintf("encrypted (%s); certificate NOT verified, trusted by explicit choice", version)
	}
	return description
}
