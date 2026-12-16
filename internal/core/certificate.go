package core

import (
	"context"
	"errors"

	"troth/internal/api"
	"troth/internal/config"
	m "troth/internal/model"
)

// By default a connection remembers the server's certificate (section 3.1). A
// SQL Server without a certificate of its own makes a new one every time it
// starts, so a restarted container presents a certificate that does not match.
// The adapter then refuses before the login is sent. This file holds what
// happens next: the two certificates are shown, and only the user can accept
// the new one. Accepting says nothing about the databases behind it; their
// evidence is compared with their approvals after the next connect as always.

// noteRefusedCertificateLocked keeps the certificate a refusal reported, so
// that it can be shown and accepted.
func (profile *profileState) noteRefusedCertificateLocked(err error) {
	profile.refusedCert = ""
	var modelErr *m.Error
	if !errors.As(err, &modelErr) || modelErr.Kind != m.ErrTLS {
		return
	}
	remembers := profile.settings.TLSPolicy == m.TLSPinFirstUse && profile.settings.PinnedCert != ""
	if remembers && modelErr.PresentedCert != profile.settings.PinnedCert {
		profile.refusedCert = modelErr.PresentedCert
	}
}

// certificateChangeLocked is the change waiting for the user, or nil.
func (profile *profileState) certificateChangeLocked() *api.CertificateChange {
	if profile.refusedCert == "" {
		return nil
	}
	return &api.CertificateChange{Remembered: profile.settings.PinnedCert, Presented: profile.refusedCert}
}

// AcceptCertificate remembers the certificate that was refused, in place of
// the old one. presented must be the one the user was shown. It does not connect.
func (c *Core) AcceptCertificate(ctx context.Context, profileID m.ProfileID, presented string) (api.ConnectionView, error) {
	if err := c.enter(); err != nil {
		return api.ConnectionView{}, err
	}
	defer c.leave()
	c.mu.Lock()
	profile, err := c.profLocked(profileID)
	c.mu.Unlock()
	if err != nil {
		return api.ConnectionView{}, err
	}
	profile.operationMu.Lock()
	defer profile.operationMu.Unlock()

	view, entry, err := c.rememberCertificate(profile, presented)
	if err != nil {
		return view, err
	}
	c.appendLog("A new certificate was accepted", entry)
	return view, nil
}

// rememberCertificate stores the accepted certificate and returns the log
// entry that records it.
func (c *Core) rememberCertificate(profile *profileState, presented string) (api.ConnectionView, config.LogEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.stillCurrentLocked(profile); err != nil {
		return api.ConnectionView{}, config.LogEntry{}, err
	}
	if presented == "" || presented != profile.refusedCert {
		return c.connectionViewLocked(profile), config.LogEntry{},
			errors.New("the certificate changed since it was shown; connect again and review it")
	}
	settings := config.CloneProfile(profile.settings)
	settings.PinnedCert = presented
	if err := c.store.PutProfile(settings); err != nil {
		return c.connectionViewLocked(profile), config.LogEntry{}, errors.New("the new certificate could not be stored, so it was not accepted")
	}
	entry := config.LogEntry{At: c.clock.Now(), Profile: settings.ID, Action: config.ActionPinCert,
		OldCertificate: profile.settings.PinnedCert, NewCertificate: presented}
	profile.settings = settings
	profile.refusedCert = ""
	profile.transport = api.Disconnected
	profile.since = c.clock.Now()
	profile.message = "the new certificate was accepted; connect to check the databases behind it"
	c.emitLocked(settings.ID, "", nil)
	return c.connectionViewLocked(profile), entry, nil
}
