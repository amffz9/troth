package core

import (
	"sync"
	"time"

	"troth/internal/api"
	"troth/internal/config"
	m "troth/internal/model"
)

// profState is one profile and its connection.
type profileState struct {
	settings       m.Profile
	password       string // typed this session and not saved; memory only
	storedPassword bool
	conn           m.Conn
	session        uint64
	transport      api.Transport
	since          time.Time
	message        string
	needsPassword  bool
	server         *m.ServerInfo
	refusedCert    string // the certificate last refused in place of the remembered one
	listProblem    string // why the last server list was not used
	databases      map[m.DatabaseID]*databaseState
	operationMu    sync.Mutex // serialises connect, refresh and accept
	lastUse        time.Time  // when the user last asked something of it (idle.go)

	// Server reads are ordered like unit reads: a result is discarded when a
	// later server read has already finished (review 24).
	serverSeq      uint64
	serverFinished uint64
}

func newProfState(settings m.Profile, now time.Time) *profileState {
	return &profileState{settings: settings, transport: api.Disconnected, since: now, databases: map[m.DatabaseID]*databaseState{}}
}

func (profile *profileState) principal() string {
	if profile.server == nil {
		return ""
	}
	return profile.server.Principal
}

// dbState is one registry entry.
type databaseState struct {
	id                  m.DatabaseID
	name                string                // name sessions are opened in
	opening             int                   // how often it waits for, or is in, openDatabasesLocked
	known               *config.KnownDatabase // what is remembered of it; nil before the first sight
	observed            *m.DatabaseEvidence
	comparison          evidenceComparison
	availability        api.Availability
	engineState         string
	availabilityMessage string
	coverage            m.Coverage
	namesRevision       uint64
	generation          uint64 // advances when everything held is thrown away (dropUnitsLocked)
	names               *unitState
	details             map[m.ObjectKey]*unitState
	sources             map[m.ObjectKey]*unitState
	displayed           map[m.ObjectKey]bool
	detailsLoad         *detailsLoad // the LoadDetails in progress, if any (loaddetails.go)
	keepsDetails        bool         // the user had all details read, so none is evicted (evictLocked)

	// validity advances whenever identity, certificate trust, principal or
	// visibility is found invalid. Reads and Verify findings captured under an
	// older value are discarded (review 12).
	validity uint64

	// Probes are ordered: a result is discarded when a later probe of the
	// same database has already finished (review 24).
	probeSeq      uint64
	probeFinished uint64

	// Verify runs are ordered: findings of an older run never replace a newer run's.
	verifySeq     uint64
	verifyApplied uint64
}

func newDBState(databaseID m.DatabaseID, name string) *databaseState {
	return &databaseState{id: databaseID, name: name, availability: api.AvailUnknown, coverage: m.CoverageUnproven,
		comparison: evidenceComparison{identity: api.Unknown}, details: map[m.ObjectKey]*unitState{},
		sources: map[m.ObjectKey]*unitState{}, displayed: map[m.ObjectKey]bool{}}
}

func (database *databaseState) knownRevision() int {
	if database.known == nil {
		return 0
	}
	return database.known.Revision
}

// readOnly reports whether queries may only read in a database: its own
// setting, or else the connection's.
func (profile *profileState) readOnly(database *databaseState) bool {
	if database.known != nil && database.known.Access != m.AccessInherit {
		return database.known.Access == m.AccessReadOnly
	}
	return !profile.settings.AllowChanges
}

// tagOf returns the word shown beside a database: its own, or else the
// connection's. It decides nothing.
func (profile *profileState) tagOf(database *databaseState) string {
	if database.known != nil && database.known.Tag != "" {
		return database.known.Tag
	}
	return profile.settings.Tag
}

// names reports whether the user named this database in the settings.
func (profile *profileState) names(databaseName string) bool {
	return m.NamesDatabase(profile.settings.NamedDatabases, databaseName)
}

func (database *databaseState) ref(profileID m.ProfileID) m.DatabaseRef {
	return m.DatabaseRef{Profile: profileID, ID: database.id, Name: database.name}
}

// lookup finds an object in the current name list.
func (database *databaseState) lookup(key m.ObjectKey) (m.Object, bool) {
	if database.names == nil || database.names.names == nil {
		return m.Object{}, false
	}
	i, ok := database.names.index[key]
	if !ok {
		return m.Object{}, false
	}
	return database.names.names.Objects[i], true
}

// invalidateLocked advances the database's validity, so reads and Verify
// findings captured before it cannot be published.
func (database *databaseState) invalidateLocked() { database.validity++ }
