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
	settings      m.Profile
	password      string // typed this session and not saved; memory only
	conn          m.Conn
	session       uint64
	transport     api.Transport
	since         time.Time
	message       string
	needsPassword bool
	server        *m.ServerInfo
	certProblem   string
	refusedCert   string // the certificate last refused in place of the remembered one
	principalNote string
	listProblem   string // why the last server list was not used
	databases     map[m.DatabaseID]*databaseState
	operationMu   sync.Mutex // serialises connect, refresh and approve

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
	name                string // name sessions are opened in
	approval            *config.Approval
	observed            *m.DatabaseEvidence
	comparison          evidenceComparison
	availability        api.Availability
	engineState         string
	availabilityMessage string
	coverage            m.Coverage
	namesRevision       uint64
	names               *unitState
	details             map[m.ObjectKey]*unitState
	sources             map[m.ObjectKey]*unitState
	displayed           map[m.ObjectKey]bool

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

	introspection        *introspection // the run in progress, if any
	introspectionNote    string         // why the last run ended early
	introspectionStopped bool           // by the user
}

// unitsOf returns the held details or sources.
func (database *databaseState) unitsOf(kind unitKind) map[m.ObjectKey]*unitState {
	if kind == kindSource {
		return database.sources
	}
	return database.details
}

func newDBState(databaseID m.DatabaseID, name string) *databaseState {
	return &databaseState{id: databaseID, name: name, availability: api.AvailUnknown, coverage: m.CoverageUnproven,
		comparison: evidenceComparison{identity: api.NotApproved, group: api.GroupNew}, details: map[m.ObjectKey]*unitState{},
		sources: map[m.ObjectKey]*unitState{}, displayed: map[m.ObjectKey]bool{}}
}

func (database *databaseState) approvalRev() int {
	if database.approval == nil {
		return 0
	}
	return database.approval.Revision
}

func (database *databaseState) env() m.Environment {
	if database.approval == nil {
		return m.EnvUnset
	}
	return database.approval.Environment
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
