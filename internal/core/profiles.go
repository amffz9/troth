package core

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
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

// SaveConnection validates and stores a profile. The core owns PinnedCert: a
// value sent in is ignored and the stored one kept.
func (c *Core) SaveConnection(ctx context.Context, in api.ProfileInput) (api.ConnectionView, error) {
	settings, err := normaliseProfile(in.Profile)
	if err != nil {
		return api.ConnectionView{}, err
	}

	if err := c.enter(); err != nil {
		return api.ConnectionView{}, err
	}
	defer c.leave()
	// Before anyone else asks for a stored password, the store is brought in
	// line with the new settings.
	c.credentialMu.Lock()
	defer c.credentialMu.Unlock()
	c.mu.Lock()
	if settings.ID == "" {
		settings.ID = m.ProfileID(newID("p"))
	}
	profile, existed := c.profiles[settings.ID]
	routeChanged, otherAddress, otherAccount := false, false, false
	if existed {
		settings.PinnedCert = ""
		if settings.TLSPolicy == m.TLSPinFirstUse {
			settings.PinnedCert = profile.settings.PinnedCert
		}
		routeChanged = !sameRoute(profile.settings, settings)
		otherAccount = accountOf(profile.settings) != accountOf(settings)
		otherAddress = otherAccount || profile.settings.Port != settings.Port
		if profile.settings.Host != settings.Host {
			settings.PinnedCert = "" // it was the other server's
		}
	} else {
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
	if profile.settings.RefreshMode != settings.RefreshMode || profile.settings.OnlyLoadNamed != settings.OnlyLoadNamed ||
		(settings.OnlyLoadNamed && !slices.Equal(profile.settings.NamedDatabases, settings.NamedDatabases)) {
		// An automatic read in flight may not be wanted any more.
		for _, database := range profile.databases {
			database.invalidateLocked()
		}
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
	if otherAddress {
		c.dropStructureLocked(profile)
	}
	engine, _ := m.EngineOf(settings.Engine)
	usesPassword := !settings.WindowsAuth && !engine.FileBased
	if !usesPassword {
		in.Password, in.SavePassword = "", false
		profile.needsPassword = false
	}
	if otherAccount || !usesPassword || in.RemoveStoredPassword {
		profile.password = ""
	}
	if in.Password != "" {
		profile.password = in.Password
		profile.needsPassword = false
	}
	c.mu.Unlock()
	passwordErr := c.updateStoredPassword(settings.ID, in, otherAccount)
	c.mu.Lock()
	if passwordErr == nil {
		switch {
		case in.RemoveStoredPassword:
			profile.storedPassword = false
			if usesPassword && in.Password == "" {
				profile.needsPassword = true
			}
		case in.Password != "":
			profile.storedPassword = in.SavePassword
		case otherAccount:
			profile.storedPassword = false
		}
	}
	c.emitLocked(settings.ID, "", nil)
	view := c.connectionViewLocked(profile)
	c.mu.Unlock()
	if toClose != nil {
		toClose.Close()
	}
	return view, passwordErr
}

// normaliseProfile checks a profile as typed and fills in its defaults.
func normaliseProfile(settings m.Profile) (m.Profile, error) {
	settings.Label = strings.TrimSpace(settings.Label)
	if settings.Label == "" || settings.Colour == "" || settings.Glyph == "" {
		return settings, errors.New("a label, a colour and a glyph are required")
	}
	engine, known := m.EngineOf(settings.Engine)
	if !known {
		return settings, fmt.Errorf("the engine %q is not known to this version", settings.Engine)
	}
	settings.Engine = engine.ID
	if settings.WindowsAuth {
		if engine.ID != m.EngineSQLServer || runtime.GOOS != "windows" {
			return settings, errors.New("Windows authentication requires SQL Server on a Windows client")
		}
		settings.User = ""
	}
	var err error
	if engine.FileBased {
		settings, err = normaliseFile(settings)
	} else {
		settings, err = normaliseRoute(settings)
	}
	if err != nil {
		return settings, err
	}
	settings.Tag = strings.TrimSpace(settings.Tag)
	if err := config.ValidTag(settings.Tag); err != nil {
		return settings, err
	}
	switch settings.RefreshMode {
	case "":
		settings.RefreshMode = m.RefreshOnFocus
	case m.RefreshManual, m.RefreshOnFocus:
	default:
		return settings, fmt.Errorf("unknown catalog refresh mode %q", settings.RefreshMode)
	}
	if settings.IdleMinutes < 0 || settings.IdleMinutes > m.MaxIdleMinutes {
		return settings, fmt.Errorf("the idle time must be between 1 and %d minutes, or empty to stay connected", m.MaxIdleMinutes)
	}
	settings.Principal = "" // version 0.1 stored it
	settings.NamedDatabases = namedDatabases(settings.NamedDatabases)
	return settings, nil
}

// normaliseRoute checks the address, the login and the certificate policy of a
// connection to a server.
func normaliseRoute(settings m.Profile) (m.Profile, error) {
	host, err := validateHost(settings.Host)
	if err != nil {
		return settings, err
	}
	settings.Host, settings.File = host, ""
	if settings.Port < 1 || settings.Port > 65535 {
		return settings, errors.New("the port must be between 1 and 65535")
	}
	if !settings.WindowsAuth && settings.User == "" {
		return settings, errors.New("a login is required")
	}
	settings.TLSPolicy, err = tlsPolicyFor(settings.TLSPolicy)
	if err != nil {
		return settings, err
	}
	return settings, nil
}

// normaliseFile checks a connection that is a file. It has no address, login
// or certificate. The path must be whole, so that it does not depend on the
// folder the program was started in.
func normaliseFile(settings m.Profile) (m.Profile, error) {
	file := strings.TrimSpace(settings.File)
	if file == "" {
		return settings, errors.New("a file is required")
	}
	if !filepath.IsAbs(file) {
		return settings, errors.New("give the whole path of the file, from the drive or the root folder")
	}
	settings.File = filepath.Clean(file)
	settings.Host, settings.Port, settings.User = "", 0, ""
	settings.TLSName, settings.TLSPolicy, settings.PinnedCert = "", "", ""
	return settings, nil
}

// namedDatabases returns the names typed, exactly as typed: a SQL Server name
// can contain commas and spaces. Empty fields and repeated names are left out.
func namedDatabases(typed []string) []string {
	var names []string
	for _, name := range typed {
		if strings.TrimSpace(name) != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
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

// sameRoute reports whether two versions of a profile reach the same server
// as the same login.
func sameRoute(a, b m.Profile) bool {
	return a.Engine == b.Engine && a.File == b.File &&
		a.Host == b.Host && a.Port == b.Port && a.WindowsAuth == b.WindowsAuth && a.User == b.User && a.TLSName == b.TLSName && a.TLSPolicy == b.TLSPolicy
}

// dropStructureLocked forgets what was read at the address or with the login a
// profile had before. It must not be found under the profile's name afterwards.
func (c *Core) dropStructureLocked(profile *profileState) {
	profile.refusedCert = ""
	for _, database := range profile.databases {
		c.dropUnitsLocked(database)
	}
}

// DeleteConnection disconnects, removes the profile, its databases and its
// stored password. The profile and its databases go in one write; the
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
	c.credentialMu.Lock()
	defer c.credentialMu.Unlock()
	if err := c.creds.Delete(profileID); err != nil {
		return errors.New("the connection was deleted, but the credential store could not remove its stored password, which may still be stored there")
	}
	return nil
}

// logRemovals writes one "remove" entry per database, with the
// evidence that was remembered.
func (c *Core) logRemovals(profileID m.ProfileID, removed []config.KnownDatabase, principal string, now time.Time) {
	var entries []config.LogEntry
	for _, known := range removed {
		old := config.CloneEvidence(known.Evidence)
		entries = append(entries, config.LogEntry{At: now, Profile: profileID, DB: known.DB, Action: config.ActionRemove, Revision: known.Revision,
			Principal: principal, OldEvidence: &old, OldAccess: known.Access})
	}
	if len(entries) > 0 {
		c.appendLog("A connection was removed", entries...)
	}
}
