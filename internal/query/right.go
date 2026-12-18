package query

import (
	"context"
	"slices"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// Rights describe the login for the query bar. The read-only statement
// checks and careful sessions apply regardless of the login's privileges.
type rightsKey struct {
	profile    m.ProfileID
	session    uint64
	generation uint64
	database   m.DatabaseID
	principal  string
}

func keyOf(target Target) rightsKey {
	return rightsKey{target.Ref.Profile, target.Session, target.Generation, target.Ref.ID, target.Principal}
}

type rightsChecked struct {
	rights  []string // what the login may do besides reading; empty: nothing
	problem string   // why that could not be found out
}

const (
	wordsEnforced = "Read-only, enforced by the server"
	wordsAllowed  = "Read-only requested, server permits writes"
	// wordsSession: the login could write, and the
	// session is read-only at the server besides the gate.
	wordsSession = "Read-only session requested, the login could write"
)

// right says whether a tab may run now. The caller holds e.mu.
func (e *Engine) right(target Target) api.QueryRight {
	right := api.QueryRight{ReadOnly: target.ReadOnly, Rights: []string{}}
	if target.Unusable != "" {
		right.Reason = target.Unusable
		return right
	}
	if !right.ReadOnly {
		right.Allow = true
		return right
	}
	key := keyOf(target)
	checked := e.rights[key]
	if checked == nil {
		right.Reason = "Finding out what this login may do here."
		return right
	}
	if checked.problem == "" && len(checked.rights) == 0 {
		right.Allow, right.Words = true, wordsEnforced
		return right
	}
	right.Rights = slices.Clone(checked.rights)
	right.Allow, right.Warn, right.Words = true, true, wordsAllowed
	if target.dialect().ServerReadOnly() {
		right.Words = wordsSession
	}
	if checked.problem != "" {
		right.Words = "Read-only in Troth, login permissions unknown"
		right.Rights = nil
	}
	return right
}

// rightsWithin is how long the login and the question about rights may take.
const rightsWithin = 30 * time.Second

// checkRightsLocked begins to find out what the login may do in a read-only
// database, unless that is known or under way. The caller holds e.mu.
func (e *Engine) checkRightsLocked(tab *tab, target Target) {
	key := keyOf(target)
	if !target.ReadOnly || target.Unusable != "" || e.rights[key] != nil || tab.busy != idle || e.closed {
		return
	}
	ctx, cancel := context.WithTimeout(e.root, rightsWithin)
	tab.busy, tab.cancel = checkingRights, cancel
	e.work.Go(func() {
		defer cancel()
		found := &rightsChecked{}
		session, err := e.acquire(ctx, tab, target)
		if err == nil {
			found.rights, err = session.Rights(ctx)
		}
		if err != nil {
			found.problem = wordsOf(err)
		}
		e.mu.Lock()
		if tab.busy != checkingRights || ctx.Err() == context.Canceled {
			e.mu.Unlock() // the tab was moved or closed
			return
		}
		tab.busy, tab.cancel = idle, nil
		if err == nil || e.rights[key] == nil {
			e.rights[key] = found // another tab's answer is not replaced by a failure
		}
		others := e.tabsOfLocked(target.Ref.Profile, target.Ref.ID, tab)
		e.mu.Unlock()
		if session != nil && isLost(err) {
			e.dropSession(tab, session)
			e.host.SessionLost(target)
		}
		e.changed(tab)
		for _, other := range others {
			e.changed(other)
		}
	})
}

// tabsOfLocked returns the other tabs of a database. The caller holds e.mu.
func (e *Engine) tabsOfLocked(profile m.ProfileID, database m.DatabaseID, except *tab) []*tab {
	var tabs []*tab
	for _, id := range e.order {
		if tab := e.tabs[id]; tab != except && tab.profile == profile && tab.database == database {
			tabs = append(tabs, tab)
		}
	}
	return tabs
}
