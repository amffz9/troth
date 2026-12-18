package core

import (
	"errors"

	"troth/internal/api"
	m "troth/internal/model"
)

// account is whom a password belongs to. A password for one account is never
// sent to another, also when the profile is edited while it is on its way.
// Another port alone is the same account: a recreated container usually comes
// back on another port.
type account struct {
	host, user  string
	windowsAuth bool
	engine      string
}

func accountOf(settings m.Profile) account {
	return account{settings.Host, settings.User, settings.WindowsAuth, settings.Engine}
}

// Discover credentials saved by previous runs without holding up settings or
// explorer reads while the credential store responds.
func (c *Core) discoverStoredPasswords(profiles []m.Profile, creds Credentials) {
	if len(profiles) == 0 || c.enter() != nil {
		return
	}
	go func() {
		defer c.leave()
		for _, settings := range profiles {
			if c.root.Err() != nil {
				return
			}
			engine, _ := m.EngineOf(settings.Engine)
			if settings.WindowsAuth || engine.FileBased {
				continue
			}
			c.credentialMu.Lock()
			_, found, err := creds.Get(settings.ID)
			c.mu.Lock()
			profile := c.profiles[settings.ID]
			if profile != nil && accountOf(profile.settings) == accountOf(settings) && err == nil && profile.storedPassword != found {
				profile.storedPassword = found
				c.emitLocked(settings.ID, "", nil)
			}
			c.mu.Unlock()
			c.credentialMu.Unlock()
		}
	}()
}

var errAccountChanged = errors.New("the connection's host or login was changed meanwhile; connect again")

// passwordFor finds the password to open with: the one typed now, the one
// kept for this session, or the stored one. When there is none it returns ""
// and the connection view that asks for one.
func (c *Core) passwordFor(profile *profileState, wanted account, typed string) (string, api.ConnectionView, error) {
	c.mu.Lock()
	if err := c.stillCurrentLocked(profile); err != nil {
		c.mu.Unlock()
		return "", api.ConnectionView{}, err
	}
	password := typed
	if password == "" && accountOf(profile.settings) == wanted {
		password = profile.password
	}
	profileID := profile.settings.ID
	c.mu.Unlock()
	if password != "" {
		return password, api.ConnectionView{}, nil
	}

	stored, found, err := c.storedPassword(profileID, wanted)
	if err == errAccountChanged {
		return "", api.ConnectionView{}, err
	}
	if err == nil && found {
		return stored, api.ConnectionView{}, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	profile.needsPassword = true
	if err != nil {
		profile.message = "the credential store is not available; enter the password for this session"
	} else {
		profile.message = "a password is needed"
	}
	return "", c.connectionViewLocked(profile), nil
}

// storedPassword reads the password stored for a profile, if the profile still
// has the account it is wanted for. Called without c.mu.
func (c *Core) storedPassword(profileID m.ProfileID, wanted account) (password string, found bool, err error) {
	c.credentialMu.Lock()
	defer c.credentialMu.Unlock()
	c.mu.Lock()
	profile, err := c.profLocked(profileID)
	changed := err == nil && accountOf(profile.settings) != wanted
	c.mu.Unlock()
	if err != nil {
		return "", false, err
	}
	if changed {
		return "", false, errAccountChanged
	}
	password, found, err = c.creds.Get(profileID)
	c.mu.Lock()
	if err == nil && c.profiles[profileID] == profile && profile.storedPassword != found {
		profile.storedPassword = found
		c.emitLocked(profileID, "", nil)
	}
	c.mu.Unlock()
	return password, found, err
}

// updateStoredPassword brings the credential store in line with a profile just
// saved. The caller holds credentialMu, and not c.mu. A failure is returned: the
// user must know where the password is (review 42).
func (c *Core) updateStoredPassword(profileID m.ProfileID, in api.ProfileInput, otherAccount bool) error {
	switch {
	case in.RemoveStoredPassword:
		if err := c.creds.Delete(profileID); err != nil {
			return errors.New("the credential store could not remove the saved password; it may still be stored there")
		}
	case in.Password != "" && in.SavePassword:
		if err := c.creds.Set(profileID, in.Password); err != nil {
			return errors.New("the credential store could not save the password; it is kept for this session only")
		}
	case in.Password != "":
		if err := c.creds.Delete(profileID); err != nil {
			return errors.New("the password is kept for this session only, but the credential store could not remove a password stored earlier; it may still be stored there")
		}
	case otherAccount:
		if err := c.creds.Delete(profileID); err != nil {
			return errors.New("the credential store could not remove the password of the host or login used before; it may still be stored there")
		}
	}
	return nil
}
