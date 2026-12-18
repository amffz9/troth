package mysql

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

// TLS is always asked for and always set from the profile (§3.1, row F10),
// as in the SQL Server adapter. The driver uses the tls.Config in its
// configuration as it is, after the server's greeting and before anything of
// the login is sent: the TLS handshake comes first, and only then the user
// name and the answer to the password challenge. A refused certificate
// therefore ends the login before any of it leaves this machine.
//
//   - verify: chain to the roots (system, or Options.RootCAs) and name;
//   - pin-first-use: the leaf's SHA-256 must equal the profile's PinnedCert,
//     or, when that is empty, the first one seen in this Conn, which the
//     core reports for the user to remember;
//   - trust-unverified: any certificate, with the description saying so.
//
// The standard check is switched off (InsecureSkipVerify) only because
// VerifyConnection replaces it; a refusal then comes from our own code and
// is positive evidence for ErrTLS (§2 R2).
//
// A server that does not offer TLS at all is refused under verify and
// pin-first-use, before anything of the login is sent (the driver's ErrNoTLS).
// Only trust-unverified lets the login go on unencrypted, and TLSState then
// says so. Even then the password is not sent where someone posing as the
// server could read it: cleartext and old-password authentication stay off,
// and the server's RSA key is never asked for (session.go, plainkey.go).
// Over TLS with a certificate that is not verified, the password does reach
// whoever holds that certificate when the server asks for it in full
// (caching_sha2_password after a cache miss); only verify and pin prevent it.

type tlsPolicy struct {
	mode   model.TLSPolicy
	pinned string // lower-case hex SHA-256; empty means first use
}

// tlsConfigFor returns the configuration of one login, whose check reports
// to that login's attempt.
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

// allowsPlaintext reports whether a server without TLS may be used at all.
func (p tlsPolicy) allowsPlaintext() bool { return p.mode == model.TLSTrustAnyway }

// tlsState describes one session's connection in plain words (§3.1).
func (t *transport) tlsState(link linkEvidence) string {
	if link.tlsVersion == 0 {
		return "NOT encrypted: the server does not offer TLS; allowed only because the profile trusts unverified connections. The password is not sent, but statements and rows can be read on the way"
	}
	version := tls.VersionName(link.tlsVersion)
	switch t.policy.mode {
	case model.TLSVerify:
		return fmt.Sprintf("encrypted (%s); certificate chain and name %q verified", version, t.tlsName)
	case model.TLSPinFirstUse:
		if t.policy.pinned == "" {
			return fmt.Sprintf("encrypted (%s); certificate not verified by any authority; accepted on first use and must be remembered", version)
		}
		return fmt.Sprintf("encrypted (%s); certificate matches the remembered SHA-256; not verified by any authority", version)
	case model.TLSTrustAnyway:
		return fmt.Sprintf("encrypted (%s); certificate NOT verified, trusted by explicit choice", version)
	}
	return ""
}
