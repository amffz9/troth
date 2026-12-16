package mssql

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

// TLS is always on and always set from the profile (§3.1, row F10). The
// driver uses the tls.Config given in msdsn.Config.TLSConfig as it is (it
// only clones it to set DynamicRecordSizingDisabled), so the certificate
// check below is the only one made, for every policy:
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

type tlsPolicy struct {
	mode   model.TLSPolicy
	pinned string // lower-case hex SHA-256; empty means first use
}

func (t *transport) tlsConfig() *tls.Config {
	return &tls.Config{
		ServerName:                  t.tlsName,
		InsecureSkipVerify:          true, // replaced by VerifyConnection, for every policy
		MinVersion:                  tls.VersionTLS12,
		DynamicRecordSizingDisabled: true,
		VerifyConnection:            t.verifyConnection,
	}
}

// verifyConnection runs the policy check and records its result against the
// login in progress.
func (t *transport) verifyConnection(state tls.ConnectionState) error {
	err := t.checkCertificate(state)
	if attempt := t.attemptInProgress(); attempt != nil {
		leafHash := ""
		if len(state.PeerCertificates) > 0 {
			leafHash = certSHA256(state.PeerCertificates[0])
		}
		attempt.recordTLSCheck(leafHash, state.Version, err)
	}
	return err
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

// tlsState describes one session's accepted connection in plain words
// (§3.1).
func (t *transport) tlsState(link linkEvidence) (description string) {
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
