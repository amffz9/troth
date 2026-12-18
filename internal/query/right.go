package query

import (
	"context"
	"fmt"
	"slices"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// In a read-only database two things stand between a query and the data. The
// gate lets only statements pass that read (refuse.go), but it cannot look
// into functions, views and triggers. Only a login that may not write is
// certain. So Troth asks the server what the login may do there, and if that
// is more than reading, nothing runs until the user allows it. Both are asked
// once for each login to a connection, and hold for every tab.
//
// On PostgreSQL, MySQL and SQLite there is a third layer: a session of a
// read-only database is opened read-only (model.QueryOptions.Careful), and
// the gate refuses what would switch that off. It is Troth's own setting,
// though, not a limit of the login, so the rights are still asked; the query
// bar says which layers hold.

// rightsKey is what a finding or a permission belongs to. When any of it
// changes, both are void.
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
	// wordsSession: the login could write, the user allowed reading, and the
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
		right.Reason = fmt.Sprintf("Finding out what %s may do here.", target.User)
		return right
	}
	if checked.problem == "" && len(checked.rights) == 0 {
		right.Allow, right.Words = true, wordsEnforced
		return right
	}
	right.Rights = slices.Clone(checked.rights)
	if e.allowed[key] {
		right.Allow, right.Words, right.Warn = true, wordsAllowed, true
		if target.dialect().ServerReadOnly() {
			right.Words = wordsSession
		}
		return right
	}
	right.MayAllow = true
	right.Reason = fmt.Sprintf("%s can change data here, so nothing runs yet.", target.User)
	if checked.problem != "" {
		right.Reason = fmt.Sprintf("It is not known whether %s can change data here, so nothing runs yet. %s", target.User, checked.problem)
		right.Rights = []string{}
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

// AllowQueries lets reading statements run in a read-only database although
// the login could change data there. It holds for every tab of the database
// until the connection ends.
func (e *Engine) AllowQueries(ctx context.Context, id api.QueryID) (api.QueryView, error) {
	target, tab, err := e.find(id)
	if err != nil {
		return api.QueryView{}, err
	}
	right := e.right(target)
	if !right.MayAllow && !right.Allow {
		defer e.mu.Unlock()
		return tab.view(e, target), fmt.Errorf("this cannot be allowed now: %s", right.Reason)
	}
	if right.MayAllow {
		e.allowed[keyOf(target)] = true
	}
	view := tab.view(e, target)
	others := e.tabsOfLocked(target.Ref.Profile, target.Ref.ID, tab)
	e.mu.Unlock()
	for _, other := range others {
		e.changed(other)
	}
	return view, nil
}
