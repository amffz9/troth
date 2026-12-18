package query

import (
	"time"

	m "troth/internal/model"
)

// Activity says whether a connection's query tabs have work that a
// disconnect would end (a statement running, a change of a row under way, a
// transaction open, which also holds changed rows not yet committed) and
// when a run of one of them last began or ended. It does not call the host,
// so the host may hold its own lock.
func (e *Engine) Activity(profile m.ProfileID) (busy bool, last time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, tab := range e.tabs {
		if tab.profile != profile {
			continue
		}
		if tab.busy != idle || tab.transaction != nil {
			busy = true
		}
		if r := tab.run; r != nil {
			if r.began.After(last) {
				last = r.began
			}
			if r.ended != nil && r.ended.After(last) {
				last = *r.ended
			}
		}
	}
	return busy, last
}
