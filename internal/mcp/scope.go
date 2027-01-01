package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"time"

	"troth/internal/api"
)

// scope is what one call may see: the approved databases that are still the
// database approved. Nothing else is looked up by handle, listed or searched.
type scope struct {
	entries  []*entry // by connection label, then name
	byHandle map[string]*entry
	byRef    map[ref]*entry
}

type entry struct {
	ref      ref
	handle   string
	held     api.MCPHeld
	approved time.Time
}

// available reports whether its held structure may be given now.
func (e *entry) available() bool { return e.held.Known && e.held.Problem == "" }

// label is how the window's call list names it.
func (e *entry) label() string { return e.held.Connection + " / " + e.held.Name }

// handle is the name an assistant uses for a database: opaque and stable,
// from the entry's ids.
func handle(r ref) string {
	sum := sha256.Sum256([]byte(string(r.Profile) + "\x00" + string(r.Database)))
	return "db_" + hex.EncodeToString(sum[:6])
}

// named are the approved databases with this name, capitals aside.
func (sc *scope) named(name string) []*entry {
	var found []*entry
	for _, e := range sc.entries {
		if strings.EqualFold(e.held.Name, name) {
			found = append(found, e)
		}
	}
	return found
}

func newScope(approvals []approval, helds []api.MCPHeld) *scope {
	sc := &scope{byHandle: map[string]*entry{}, byRef: map[ref]*entry{}}
	held := indexHeld(helds)
	for _, a := range approvals {
		r := ref{a.Profile, a.Database}
		now, ok := held[r]
		if !ok || now.Identity == "" || now.Identity != a.Identity {
			continue // gone, or another database accepted under the entry
		}
		e := &entry{ref: r, handle: handle(r), held: now, approved: a.Approved}
		sc.entries = append(sc.entries, e)
		sc.byHandle[e.handle] = e
		sc.byRef[r] = e
	}
	sort.Slice(sc.entries, func(i, j int) bool {
		a, b := sc.entries[i].held, sc.entries[j].held
		if a.Connection != b.Connection {
			return a.Connection < b.Connection
		}
		return a.Name < b.Name
	})
	return sc
}
