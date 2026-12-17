package query

import (
	"context"
	"fmt"
	"slices"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// On live, two things stand between a query and the data. The gate lets only
// statements pass that read (refuse.go), but it cannot look into functions,
// views and triggers. Only a login that may not write is certain. So Troth asks
// the server what the login may do there, and if that is more than reading,
// nothing runs until the user allows it.

// liveKey is what a finding or a permission about live belongs to. When any of
// it changes, both are void.
type liveKey struct {
	session     uint64
	generation  uint64
	database    m.DatabaseID
	principal   string
	environment m.Environment
}

func keyOf(target Target) liveKey {
	return liveKey{target.Session, target.Generation, target.Ref.ID, target.Principal, target.Environment}
}

type rightsChecked struct {
	key     liveKey
	rights  []string // what the login may do besides reading; empty: nothing
	problem string   // why that could not be found out
}

type allowance struct{ key liveKey }

const (
	wordsEnforced = "Read-only, enforced by the server"
	wordsAllowed  = "Read-only requested, server permits writes"
)

// right says whether the tab may run now. The caller holds e.mu.
func (t *tab) right(target Target) api.QueryRight {
	right := api.QueryRight{Live: isLive(target.Environment), Rights: []string{}}
	if target.Unusable != "" {
		right.Reason = target.Unusable
		return right
	}
	if !right.Live {
		right.Allow = true
		if target.OnLiveServer {
			right.Words, right.Warn = fmt.Sprintf("%s, but on a live server", target.Environment), true
		}
		return right
	}
	key := keyOf(target)
	checked := t.checked
	if checked == nil || checked.key != key {
		right.Reason = fmt.Sprintf("Finding out what %s may do here.", target.User)
		return right
	}
	if checked.problem == "" && len(checked.rights) == 0 {
		right.Allow, right.Words = true, wordsEnforced
		return right
	}
	right.Rights = slices.Clone(checked.rights)
	if t.allowed != nil && t.allowed.key == key {
		right.Allow, right.Words, right.Warn = true, wordsAllowed, true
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

// checkRightsLocked begins to find out what the login may do on live, unless
// that is known or under way. The caller holds e.mu.
func (e *Engine) checkRightsLocked(tab *tab, target Target) {
	known := tab.checked != nil && tab.checked.key == keyOf(target)
	if !isLive(target.Environment) || target.Unusable != "" || known || tab.busy != idle || e.closed {
		return
	}
	ctx, cancel := context.WithTimeout(e.root, rightsWithin)
	tab.busy, tab.cancel = checkingRights, cancel
	e.work.Go(func() {
		defer cancel()
		found := &rightsChecked{key: keyOf(target)}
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
		tab.checked = found
		e.mu.Unlock()
		if session != nil && isLost(err) {
			e.dropSession(tab, session)
			e.host.SessionLost(target)
		}
		e.changed(tab)
	})
}

func (e *Engine) AllowOnLive(ctx context.Context, id api.QueryID) (api.QueryView, error) {
	target, tab, err := e.find(id)
	if err != nil {
		return api.QueryView{}, err
	}
	defer e.mu.Unlock()
	right := tab.right(target)
	if !right.MayAllow && !right.Allow {
		return tab.view(target), fmt.Errorf("this cannot be allowed now: %s", right.Reason)
	}
	if right.MayAllow {
		tab.allowed = &allowance{key: keyOf(target)}
	}
	return tab.view(target), nil
}
