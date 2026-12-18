package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"troth/internal/api"
	"troth/internal/config"
	m "troth/internal/model"
)

// What Troth remembers of a server: its certificate, and the evidence of every
// database it saw there. The first sight is remembered without a question.
// From then on every read is compared with it (evidence.go), and a database
// that turns out to be another one waits for the user (AcceptDatabases).

// rememberLocked stores what a server read showed for the first time: the
// certificate, new databases, and small changes of databases that are certainly
// the same (a rename, a GUID that became visible). Everything goes in one write.
func (c *Core) rememberLocked(profile *profileState) {
	now := c.clock.Now()
	settings := config.CloneProfile(profile.settings)
	var change config.Change
	var entries []config.LogEntry
	firstCertificate := settings.TLSPolicy == m.TLSPinFirstUse && settings.PinnedCert == "" && profile.server.CertSHA256 != ""
	if firstCertificate {
		settings.PinnedCert = profile.server.CertSHA256
		change.Profile = &settings
		entries = append(entries, config.LogEntry{At: now, Profile: settings.ID, Action: config.ActionPinCert,
			Principal: profile.principal(), NewCertificate: settings.PinnedCert})
	}
	for _, database := range profile.databases {
		if !worthRemembering(profile, database) {
			continue
		}
		known := nextKnown(profile, database, now)
		change.Databases = append(change.Databases, known)
		entries = append(entries, knownLogEntry(now, config.ActionRemember, database, known))
	}
	if len(entries) == 0 {
		return
	}
	if err := c.store.Commit(change); err != nil {
		c.warnings = append(c.warnings, fmt.Sprintf("What was seen on %s at %s could not be stored, so its new databases cannot be used: %v", profile.settings.Label, timeText(now), err))
		return
	}
	profile.settings = settings
	for _, known := range change.Databases {
		c.installKnownLocked(profile, known)
	}
	c.logInBackgroundLocked("New databases were remembered", entries...)
}

// worthRemembering reports whether a database's evidence is to be stored
// without asking: it is complete, and nothing speaks against it.
func worthRemembering(profile *profileState, database *databaseState) bool {
	if database.observed == nil || config.ValidEvidence(*database.observed) != nil {
		return false
	}
	if database.known == nil {
		return !leftOutSystemDatabase(profile, database.name)
	}
	return database.comparison.update || isRenamed(database.known.Evidence, *database.observed)
}

func isRenamed(known, observed m.DatabaseEvidence) bool {
	sameGUID := known.GUID != nil && observed.GUID != nil && *known.GUID == *observed.GUID
	return sameGUID && known.Name != observed.Name
}

// leftOutSystemDatabase reports one of the engine's own databases. They are
// used only if the user named them in the connection's settings.
func leftOutSystemDatabase(profile *profileState, name string) bool {
	engine, _ := m.EngineOf(profile.settings.Engine)
	return engine.IsSystemDatabase(name) && !profile.names(name)
}

// nextKnown is the next revision of what is remembered of a database, from the
// evidence observed now. Its own settings stay.
func nextKnown(profile *profileState, database *databaseState, now time.Time) config.KnownDatabase {
	known := config.KnownDatabase{Profile: profile.settings.ID, DB: database.id, Revision: database.knownRevision() + 1,
		Evidence: config.CloneEvidence(*database.observed), Principal: profile.principal(), Since: now}
	if database.known != nil {
		known.Access, known.Tag = database.known.Access, database.known.Tag
	}
	return known
}

// installKnownLocked puts a stored record to use. A database with another name
// or another GUID takes nothing along that was read before.
func (c *Core) installKnownLocked(profile *profileState, known config.KnownDatabase) {
	database := profile.databases[known.DB]
	if database.known != nil && !sameDatabase(database.known.Evidence, known.Evidence) {
		c.dropUnitsLocked(database)
	}
	database.known = &known
	database.availability = api.AvailUnknown
	c.recomputeIdentityLocked(profile, database)
}

// knownLogEntry records the complete old and new evidence, so the log alone
// tells what was remembered when (review 40).
func knownLogEntry(at time.Time, action string, database *databaseState, known config.KnownDatabase) config.LogEntry {
	entry := config.LogEntry{At: at, Profile: known.Profile, DB: known.DB, Action: action, Revision: known.Revision,
		Principal: known.Principal, NewAccess: known.Access, Differences: append([]string(nil), database.comparison.diffs...)}
	newEvidence := config.CloneEvidence(known.Evidence)
	entry.NewEvidence = &newEvidence
	if database.known != nil {
		old := config.CloneEvidence(database.known.Evidence)
		entry.OldEvidence = &old
		entry.OldAccess = database.known.Access
	}
	return entry
}

// differenceLocked describes a changed database for the window, or returns nil
// when there is nothing the user could accept now: accepting needs evidence
// that a current connection has seen.
func (profile *profileState) differenceLocked(database *databaseState) *api.DatabaseDifference {
	connected := profile.transport == api.Connected && profile.server != nil
	if !connected || database.known == nil || database.observed == nil || !database.comparison.canAccept {
		return nil
	}
	return &api.DatabaseDifference{
		Before:      config.CloneEvidence(database.known.Evidence),
		BeforeSince: database.known.Since,
		Now:         config.CloneEvidence(*database.observed),
		Differences: append([]string(nil), database.comparison.diffs...),
		Token:       evidenceToken(database.observed, profile.server.CertSHA256, profile.server.Principal),
	}
}

// AcceptDatabases makes the databases that answer now the remembered ones. All
// items are checked first; if one is refused, nothing is accepted.
func (c *Core) AcceptDatabases(ctx context.Context, profileID m.ProfileID, items []api.AcceptItem) (api.ConnectionView, error) {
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

	view, entries, err := c.accept(profile, items)
	if err != nil {
		return view, err
	}
	// The log is written after the commit, so it never records something that
	// did not happen. If it cannot be written the change stands, and Warnings
	// says so (review 11).
	c.appendLog("Another database was accepted", entries...)
	return view, nil
}

func (c *Core) accept(profile *profileState, items []api.AcceptItem) (api.ConnectionView, []config.LogEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.stillCurrentLocked(profile); err != nil {
		return api.ConnectionView{}, nil, err
	}
	if err := acceptRefusal(profile, items); err != nil {
		return c.connectionViewLocked(profile), nil, err
	}
	now := c.clock.Now()
	var change config.Change
	var entries []config.LogEntry
	for _, item := range items {
		database := profile.databases[item.ID]
		known := nextKnown(profile, database, now)
		change.Databases = append(change.Databases, known)
		entries = append(entries, knownLogEntry(now, config.ActionAccept, database, known))
	}
	if err := c.store.Commit(change); err != nil {
		return c.connectionViewLocked(profile), nil, fmt.Errorf("nothing was accepted: the change could not be stored: %w", err)
	}
	var accepted []m.DatabaseID
	for _, known := range change.Databases {
		c.installKnownLocked(profile, known)
		accepted = append(accepted, known.DB)
	}
	c.emitLocked(profile.settings.ID, "", nil)
	c.openDatabasesLocked(profile, accepted)
	return c.connectionViewLocked(profile), entries, nil
}

// acceptRefusal says why the items cannot be accepted as asked, or nil.
func acceptRefusal(profile *profileState, items []api.AcceptItem) error {
	if len(items) == 0 {
		return errors.New("nothing selected")
	}
	var refusals []string
	seen := map[m.DatabaseID]bool{}
	for _, item := range items {
		database, ok := profile.databases[item.ID]
		if !ok {
			refusals = append(refusals, fmt.Sprintf("%s: no such database", item.ID))
			continue
		}
		difference := profile.differenceLocked(database)
		switch {
		case seen[item.ID]:
			refusals = append(refusals, database.name+": listed twice")
		case difference == nil:
			refusals = append(refusals, database.name+": there is no difference to accept on a current connection")
		case item.Token == "" || item.Token != difference.Token:
			refusals = append(refusals, database.name+": the evidence changed since it was shown; look at it again")
		}
		seen[item.ID] = true
	}
	if len(refusals) > 0 {
		return errors.New("nothing was accepted: " + strings.Join(refusals, "; "))
	}
	return nil
}

// SetDatabaseSettings sets what a database has of its own: whether queries may
// change data there, and its tag. An empty value follows the connection. It
// is a new revision of what is remembered.
func (c *Core) SetDatabaseSettings(ctx context.Context, profileID m.ProfileID, databaseID m.DatabaseID, settings api.DatabaseSettings) error {
	settings.Tag = strings.TrimSpace(settings.Tag)
	if !settings.Access.Valid() {
		return fmt.Errorf("unknown access setting %q", settings.Access)
	}
	if err := config.ValidTag(settings.Tag); err != nil {
		return err
	}
	entry, err := c.setDatabaseSettings(profileID, databaseID, settings)
	if entry != nil {
		c.appendLog("A database's settings were changed", *entry)
	}
	return err
}

func (c *Core) setDatabaseSettings(profileID m.ProfileID, databaseID m.DatabaseID, settings api.DatabaseSettings) (*config.LogEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	profile, database, err := c.dbLocked(profileID, databaseID)
	if err != nil {
		return nil, err
	}
	if database.known == nil {
		return nil, errors.New("nothing is known of this database yet; connect first")
	}
	known := config.CloneDatabase(*database.known)
	if known.Access == settings.Access && known.Tag == settings.Tag {
		return nil, nil
	}
	oldAccess, oldTag := known.Access, known.Tag
	known.Revision++
	known.Access, known.Tag = settings.Access, settings.Tag
	if err := c.store.Commit(config.Change{Databases: []config.KnownDatabase{known}}); err != nil {
		return nil, fmt.Errorf("the settings were not changed: %w", err)
	}
	database.known = &known
	c.emitLocked(profileID, databaseID, nil)
	var differences []string
	if oldAccess != known.Access {
		differences = append(differences, fmt.Sprintf("queries %s -> %s", exceptionWord(oldAccess), exceptionWord(known.Access)))
	}
	if oldTag != known.Tag {
		differences = append(differences, "tag changed") // a tag is the user's text, and the log holds none
	}
	return &config.LogEntry{At: c.clock.Now(), Profile: profileID, DB: databaseID, Action: config.ActionSettings, Revision: known.Revision,
		Principal: profile.principal(), OldAccess: oldAccess, NewAccess: known.Access, Differences: differences}, nil
}

func accessWord(readOnly bool) string {
	if readOnly {
		return "read-only"
	}
	return "changes allowed"
}

func exceptionWord(access m.Access) string {
	switch access {
	case m.AccessReadOnly:
		return "read-only"
	case m.AccessWritable:
		return "changes allowed"
	}
	return "as the connection"
}
