package core

import (
	"fmt"

	m "troth/internal/model"
)

// This file holds the publication gate of section 5.3. Every rule that decides
// whether a finished read may change what is shown lives in judge, and nowhere
// else. The gate is a pure function: the core captures a ticket before any I/O,
// reads gateNow under its lock when the read ends, and applies the verdict.

type unitKind int

const (
	kindNames unitKind = iota + 1
	kindDetail
	kindSource
)

func (k unitKind) String() string {
	switch k {
	case kindNames:
		return "names and edges"
	case kindDetail:
		return "detail"
	case kindSource:
		return "source"
	}
	return "unit"
}

// unitRef names one unit. For names the key is zero.
type unitRef struct {
	profile  m.ProfileID
	database m.DatabaseID
	kind     unitKind
	key      m.ObjectKey
}

// ticket is everything a request records before its first I/O.
type ticket struct {
	unit          unitRef
	seq           uint64 // per unit, increasing
	session       uint64 // connection session number
	revision      int    // of what is remembered of the database
	principal     string // principal of the connection when requested
	namesRevision uint64 // name-list revision when requested
	validity      uint64 // the database's validity generation when requested
	epoch         uint64 // the unit's wanted-epoch; bumped when the unit is closed or dropped
	expect        *m.Object
	ref           m.DatabaseRef
	conn          m.Conn // the connection of the captured session; used, never compared
}

// gateNow is the current state, read under the core lock when a read ends.
type gateNow struct {
	session      uint64
	revision     int
	principal    string
	validity     uint64
	epoch        uint64
	cancelled    bool   // nobody waits any more, or the core is closing
	lastFinished uint64 // highest seq of a request for this unit that has finished
	// lookup finds an object in the current name list. nil when none is held.
	lookup func(m.ObjectKey) (m.Object, bool)
}

type problemKind int

const (
	problemIdentity  problemKind = iota + 1 // the evidence shows another database
	problemPrincipal                        // the principal changed or differs
	problemInvalid                          // header and trailer disagree in another way
)

type evidenceProblem struct {
	kind     problemKind
	identity string // api.IdentityState for problemIdentity
	reason   string
}

// outcome is what one attempt produced, already checked by pure functions.
type outcome struct {
	err          error            // adapter or validation failure
	evidence     *evidenceProblem // from checkStamps
	mismatch     string           // non-empty when the passes differ or the content is inconsistent
	attemptsLeft bool
	returned     *m.Object // detail and source: the object as read
}

type verdict int

const (
	vDiscard   verdict = iota + 1 // no effect of any kind
	vRetry                        // read again, visibly
	vIdentity                     // move the database to changed or cannot verify
	vPrincipal                    // attach nothing; visibility must be probed again
	vFail                         // current and failed: previous unit stays, marked stale
	vExhausted                    // passes kept differing: as vFail, and inconsistent
	vMoved                        // attach nothing; moved or renamed since the names were read
	vPublish                      // replace the whole unit
)

func (decision verdict) String() string {
	return [...]string{"", "discard", "retry", "identity", "principal", "fail", "exhausted", "moved", "publish"}[decision]
}

type gate struct{}

// judge applies the rules in order; the first that matches decides.
func (gate) judge(captured ticket, now gateNow, result outcome) (verdict, string) {
	// Rule 1: the world the request was made in has gone.
	switch {
	case now.cancelled:
		return vDiscard, "the request was cancelled"
	case captured.session != now.session:
		return vDiscard, "the connection was replaced during the read"
	case captured.revision != now.revision:
		return vDiscard, "what is remembered of the database, or its environment, changed during the read"
	case captured.principal != now.principal:
		return vDiscard, "the login's principal changed during the read"
	case captured.validity != now.validity:
		return vDiscard, "the database's identity, certificate or visibility was found invalid during the read"
	case captured.epoch != now.epoch:
		return vDiscard, "the unit was closed or dropped during the read"
	}
	// Rule 2: a later request for this unit already finished, success or failure.
	if captured.seq < now.lastFinished {
		return vDiscard, "a later read of this unit already finished"
	}
	if result.err != nil {
		return vFail, result.err.Error()
	}
	// R1: the evidence must be the remembered database, the same session throughout.
	if problem := result.evidence; problem != nil {
		switch problem.kind {
		case problemIdentity:
			return vIdentity, problem.reason
		case problemPrincipal:
			return vPrincipal, problem.reason
		default:
			return vFail, problem.reason
		}
	}
	// Section 5.2: passes that differ are read again, up to the limit.
	if result.mismatch != "" {
		if result.attemptsLeft {
			return vRetry, result.mismatch
		}
		return vExhausted, result.mismatch
	}
	// Rule 3: detail and source must still match the current name list.
	if captured.unit.kind == kindDetail || captured.unit.kind == kindSource {
		if result.returned == nil || captured.expect == nil {
			return vFail, "the read returned no object identity"
		}
		returned := *result.returned
		if returned.Key != captured.expect.Key {
			return vMoved, fmt.Sprintf("the server answered for a different object (%s.%s)", returned.Schema, returned.Name)
		}
		if now.lookup == nil {
			return vMoved, "the name list is no longer held"
		}
		current, ok := now.lookup(returned.Key)
		if !ok {
			return vMoved, "the object is not in the current name list"
		}
		if current.Schema != returned.Schema || current.Name != returned.Name {
			return vMoved, fmt.Sprintf("the server reports %s.%s; the name list has %s.%s", returned.Schema, returned.Name, current.Schema, current.Name)
		}
	}
	// Rule 4.
	return vPublish, ""
}
