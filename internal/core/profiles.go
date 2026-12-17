package core

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"troth/internal/api"
	"troth/internal/config"
	m "troth/internal/model"
)

// Connections lists every profile, sorted by label.
func (c *Core) Connections(ctx context.Context) []api.ConnectionView {
	c.mu.Lock()
	defer c.mu.Unlock()
	var views []api.ConnectionView
	for _, profile := range c.profiles {
		views = append(views, c.connectionViewLocked(profile))
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].Profile.Label != views[j].Profile.Label {
			return views[i].Profile.Label < views[j].Profile.Label
		}
		return views[i].Profile.ID < views[j].Profile.ID
	})
	return views
}

// SaveConnection validates and stores a profile. The core owns Principal and
// PinnedCert: values sent in are ignored and the stored ones kept.
func (c *Core) SaveConnection(ctx context.Context, in api.ProfileInput) (api.ConnectionView, error) {
	settings, err := normaliseProfile(in.Profile)
	if err != nil {
		return api.ConnectionView{}, err
	}

	if err := c.enter(); err != nil {
		return api.ConnectionView{}, err
	}
	defer c.leave()
	c.mu.Lock()
	if settings.ID == "" {
		settings.ID = m.ProfileID(newID("p"))
	}
	if owner := c.markerOwnerLocked(settings); owner != "" {
		c.mu.Unlock()
		return api.ConnectionView{}, fmt.Errorf("the colour and glyph are already used by %q", owner)
	}
	profile, existed := c.profiles[settings.ID]
	routeChanged, otherAddress, otherAccount := false, false, false
	if existed {
		settings.Principal = profile.settings.Principal
		settings.PinnedCert = ""
		if settings.TLSPolicy == m.TLSPinFirstUse {
			settings.PinnedCert = profile.settings.PinnedCert
		}
		routeChanged = !sameRoute(profile.settings, settings)
		otherAccount = profile.settings.Host != settings.Host || profile.settings.User != settings.User
		otherAddress = otherAccount || profile.settings.Port != settings.Port
		if profile.settings.Host != settings.Host {
			settings.PinnedCert = "" // it was the other server's
		}
	} else {
		settings.Principal = ""
		settings.PinnedCert = ""
	}
	if err := c.store.PutProfile(settings); err != nil {
		c.mu.Unlock()
		return api.ConnectionView{}, err
	}
	if !existed {
		profile = newProfState(settings, c.clock.Now())
		c.profiles[settings.ID] = profile
	}
	profile.settings = settings
	// A route change ends the current session, also while a connection is
	// being opened: the opening then finds its session replaced and closes
	// what it opened (review 1).
	connectingOrConnected := profile.conn != nil || profile.transport == api.Connecting
	var toClose m.Conn
	if routeChanged && connectingOrConnected {
		toClose = c.disconnectLocked(profile, "the connection settings changed")
	}
	var credentialErr error
	if otherAddress {
		c.dropStructureLocked(profile)
	}
	if otherAccount {
		credentialErr = c.forgetPasswordLocked(profile)
	}
	if in.Password != "" {
		credentialErr = c.keepPasswordLocked(profile, in.Password, in.SavePassword)
	}
	c.emitLocked(settings.ID, "", nil)
	view := c.connectionViewLocked(profile)
	c.mu.Unlock()
	if toClose != nil {
		toClose.Close()
	}
	return view, credentialErr
}

// normaliseProfile checks a profile as typed and fills in its defaults.
func normaliseProfile(settings m.Profile) (m.Profile, error) {
	host, err := validateHost(settings.Host)
	if err != nil {
		return settings, err
	}
	settings.Host = host
	settings.Label = strings.TrimSpace(settings.Label)
	if settings.Label == "" || settings.Colour == "" || settings.Glyph == "" {
		return settings, errors.New("a label, a colour and a glyph are required")
	}
	if settings.Engine == "" {
		settings.Engine = "sqlserver"
	}
	if settings.Engine != "sqlserver" {
		return settings, fmt.Errorf("engine %q is not supported in this version", settings.Engine)
	}
	if settings.Port == 0 {
		settings.Port = 1433
	}
	if settings.Port < 1 || settings.Port > 65535 {
		return settings, errors.New("the port must be between 1 and 65535")
	}
	if settings.User == "" {
		return settings, errors.New("a login is required")
	}
	settings.TLSPolicy, err = tlsPolicyFor(settings.TLSPolicy)
	if err != nil {
		return settings, err
	}
	if settings.TLSName == "" && net.ParseIP(host) == nil {
		settings.TLSName = host
	}
	settings.NamedDatabases = cloneStrings(settings.NamedDatabases)
	return settings, nil
}

// ErrLocalhost is returned for the address "localhost" (section 3.1).
var ErrLocalhost = errors.New(`the address "localhost" is refused because a different listener on the other address family can answer it; use 127.0.0.1`)

// validateHost trims an address and refuses "localhost" and text that is not
// an address (section 3.1).
func validateHost(host string) (string, error) {
	host = strings.TrimSpace(host)
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if host == "" {
		return "", errors.New("an address is required")
	}
	if strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") {
		return "", ErrLocalhost
	}
	if strings.ContainsAny(host, " /\\;=") {
		return "", fmt.Errorf("%q is not an address", host)
	}
	return host, nil
}

// tlsPolicyFor fills in the default policy: the certificate is remembered on
// first use, wherever the server is. Servers with a self-signed or expired
// certificate are common, and a remembered one still shows when another server
// answers (section 3.1).
func tlsPolicyFor(policy m.TLSPolicy) (m.TLSPolicy, error) {
	switch policy {
	case "":
		return m.TLSPinFirstUse, nil
	case m.TLSVerify, m.TLSPinFirstUse, m.TLSTrustAnyway:
		return policy, nil
	default:
		return policy, fmt.Errorf("unknown TLS policy %q", policy)
	}
}

// markerOwnerLocked returns the label of another profile that already uses
// this colour and glyph, or "". A marker identifies one connection on screen.
func (c *Core) markerOwnerLocked(settings m.Profile) string {
	for _, other := range c.profiles {
		sameMarker := other.settings.Colour == settings.Colour && other.settings.Glyph == settings.Glyph
		if other.settings.ID != settings.ID && sameMarker {
			return other.settings.Label
		}
	}
	return ""
}

// sameRoute reports whether two versions of a profile reach the same server
// as the same login.
func sameRoute(a, b m.Profile) bool {
	return a.Host == b.Host && a.Port == b.Port && a.User == b.User && a.TLSName == b.TLSName && a.TLSPolicy == b.TLSPolicy
}

// dropStructureLocked forgets what was read at the address or with the login a
// profile had before. It must not be found under the profile's name afterwards.
func (c *Core) dropStructureLocked(profile *profileState) {
	profile.refusedCert = ""
	for _, database := range profile.databases {
		c.dropUnitsLocked(database)
	}
}

// forgetPasswordLocked removes the password of the host and login a profile had
// before, which must not be sent to the new ones. Another port alone keeps it:
// a recreated container usually comes back on another port.
func (c *Core) forgetPasswordLocked(profile *profileState) error {
	profile.password = ""
	if err := c.creds.Delete(profile.settings.ID); err != nil {
		return errors.New("the credential store could not remove the password of the address or login used before; it may still be stored there")
	}
	return nil
}

// keepPasswordLocked keeps a typed password for this session and saves it in,
// or removes it from, the credential store. A store failure is returned: the
// user must know where the password is (review 42).
func (c *Core) keepPasswordLocked(profile *profileState, password string, save bool) error {
	var credentialErr error
	if save {
		if err := c.creds.Set(profile.settings.ID, password); err != nil {
			credentialErr = errors.New("the credential store could not save the password; it is kept for this session only")
		}
	} else if err := c.creds.Delete(profile.settings.ID); err != nil {
		credentialErr = errors.New("the password is kept for this session only, but the credential store could not remove a password stored earlier; it may still be stored there")
	}
	profile.password = password
	profile.needsPassword = false
	return credentialErr
}

// DeleteConnection disconnects, removes the profile, its approvals and its
// stored password. The profile and its approvals go in one write; the
// removals are logged after it.
func (c *Core) DeleteConnection(ctx context.Context, profileID m.ProfileID) error {
	if err := c.enter(); err != nil {
		return err
	}
	defer c.leave()
	c.mu.Lock()
	profile, err := c.profLocked(profileID)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	removed, err := c.store.DeleteProfile(profileID)
	if err != nil {
		c.mu.Unlock()
		return fmt.Errorf("the connection could not be deleted: %w", err)
	}
	toClose := c.disconnectLocked(profile, "the connection was deleted")
	for _, database := range profile.databases {
		c.dropUnitsLocked(database)
	}
	delete(c.profiles, profileID)
	c.emitLocked(profileID, "", nil)
	principal := profile.principal()
	now := c.clock.Now()
	c.mu.Unlock()
	if toClose != nil {
		toClose.Close()
	}

	c.logRemovals(profileID, removed, principal, now)
	if err := c.creds.Delete(profileID); err != nil {
		return errors.New("the connection was deleted, but the credential store could not remove its stored password, which may still be stored there")
	}
	return nil
}

// logRemovals writes one "remove" entry per deleted approval, with the
// evidence it had approved.
func (c *Core) logRemovals(profileID m.ProfileID, removed []config.Approval, principal string, now time.Time) {
	var entries []config.LogEntry
	for _, approval := range removed {
		old := config.CloneEvidence(approval.Evidence)
		entries = append(entries, config.LogEntry{At: now, Profile: profileID, DB: approval.DB, Action: config.ActionRemove, Revision: approval.Revision,
			Principal: principal, OldEvidence: &old, OldEnvironment: approval.Environment})
	}
	if len(entries) > 0 {
		c.appendLog("A connection's approvals were removed", entries...)
	}
}
