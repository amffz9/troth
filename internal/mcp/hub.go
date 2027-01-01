package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"sync"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// The sentences an assistant gets instead of an answer. None of them names a
// database or an object, so a refusal tells nothing about what exists.
const (
	refusalOff       = "Troth is not sharing database structure with assistants. The user can turn this on in Troth."
	refusalNotShared = "That database is not shared with assistants. list_databases gives the ones that are; the user can share more in Troth."
	refusalChanged   = "What Troth holds of that database changed while this was being answered. Ask again."
	refusalBusy      = "Too many calls are being answered for this session. Try again shortly."
	notRunning       = "Troth is not running."
	sessionEnded     = "The user ended this session in Troth. Restart this MCP server to connect again."
	notConfirmed     = "Troth cannot confirm that the database answering under this name is the one the user shared. The user can check it in Troth."
)

const (
	maxSessions = 16
	maxInflight = 8
	maxRecent   = 100
)

// Config sets up a Hub.
type Config struct {
	Structure Structure
	// Dir is the private config folder, where mcp-permissions.json is kept.
	// Empty keeps the switch and approvals in memory only.
	Dir string
	Now func() time.Time
	// Command is the program and arguments that start `troth mcp` for this
	// Troth, which the settings offer to copy.
	Command []string
}

// Hub is the desktop side: it implements api.MCP for the window, admits
// sessions from `troth mcp`, and answers their calls.
type Hub struct {
	structure Structure
	dir       string
	now       func() time.Time
	command   []string

	mu          sync.Mutex
	perm        permissions
	problem     string // the permissions file cannot be used
	stopped     *api.MCPStop
	sessions    map[api.MCPSessionID]*session
	nextSession int
	// suggestions wait for the person, the oldest first; see suggest.go.
	suggestions    []suggestion
	lastSuggestion int
	subs           map[int]func(api.MCPEvent)
	nextSub        int
	closed         bool

	cancelCore func()
	signal     chan struct{}
	done       chan struct{}
}

var _ api.MCP = (*Hub)(nil)

// NewHub reads the permissions file. A file that cannot be used leaves MCP
// off, with the reason in the state; the file is left as it is.
func NewHub(cfg Config) *Hub {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	h := &Hub{structure: cfg.Structure, dir: cfg.Dir, now: cfg.Now, command: cfg.Command, sessions: map[api.MCPSessionID]*session{},
		subs: map[int]func(api.MCPEvent){}, signal: make(chan struct{}, 1), done: make(chan struct{})}
	perm, err := loadPermissions(cfg.Dir)
	if err != nil {
		h.problem = err.Error()
		perm = permissions{Version: permissionsVersion, Databases: []approval{}}
	}
	h.perm = perm
	h.cancelCore = cfg.Structure.Subscribe(func(event api.Event) {
		if event.Query != "" {
			return // the progress of a query changes nothing that is held
		}
		select {
		case h.signal <- struct{}{}:
		default:
		}
	})
	go h.forward()
	return h
}

// forward passes on that what is held changed, outside the core's callback.
func (h *Hub) forward() {
	for {
		select {
		case <-h.done:
			return
		case <-h.signal:
			h.mu.Lock()
			shared := len(h.perm.Databases) > 0
			h.mu.Unlock()
			if shared {
				h.emit("catalog")
			}
		}
	}
}

// Close ends every session without a word: to the assistant, Troth has gone.
func (h *Hub) Close() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	var conns []io.Closer
	for id, s := range h.sessions {
		s.ended = true
		conns = append(conns, s.conn)
		delete(h.sessions, id)
	}
	h.mu.Unlock()
	h.cancelCore()
	close(h.done)
	for _, c := range conns {
		c.Close()
	}
}

func (h *Hub) emit(reason string) {
	h.mu.Lock()
	subs := make([]func(api.MCPEvent), 0, len(h.subs))
	for _, fn := range h.subs {
		subs = append(subs, fn)
	}
	h.mu.Unlock()
	for _, fn := range subs {
		fn(api.MCPEvent{Reason: reason})
	}
}

func (h *Hub) SubscribeMCP(fn func(api.MCPEvent)) (cancel func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	id := h.nextSub
	h.nextSub++
	h.subs[id] = fn
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.subs, id)
	}
}

func indexHeld(helds []api.MCPHeld) map[ref]api.MCPHeld {
	out := make(map[ref]api.MCPHeld, len(helds))
	for _, held := range helds {
		out[ref{held.Profile, held.Database}] = held
	}
	return out
}

func (h *Hub) MCPState(ctx context.Context) api.MCPState {
	h.mu.Lock()
	state := api.MCPState{Enabled: h.perm.Enabled, Problem: h.problem, Command: h.command, Databases: []api.MCPDatabase{}, Sessions: []api.MCPSession{}}
	if h.stopped != nil {
		stop := *h.stopped
		state.Stopped = &stop
	}
	approvals := slices.Clone(h.perm.Databases)
	for _, s := range h.sessions {
		state.Sessions = append(state.Sessions, s.view())
	}
	h.mu.Unlock()
	state.Connected = len(state.Sessions) > 0
	sort.Slice(state.Sessions, func(i, j int) bool { return state.Sessions[i].Since.Before(state.Sessions[j].Since) })

	helds := h.structure.MCPDatabases()
	state.Suggestions = h.waitingSuggestions(helds)
	held := indexHeld(helds)
	for _, a := range approvals {
		db := api.MCPDatabase{Profile: a.Profile, Database: a.Database, Connection: a.Connection, Name: a.Name, Approved: a.Approved}
		now, ok := held[ref{a.Profile, a.Database}]
		switch {
		case !ok:
			db.Missing = true
			db.Problem = "Troth no longer has this database."
		case now.Identity != a.Identity:
			db.Connection, db.Name = now.Connection, now.Name
			db.IdentityChanged = true
			db.Problem = "Another database is remembered under this name than the one approved. Approve it again to share it."
		default:
			db.Connection, db.Name = now.Connection, now.Name
			switch {
			case !now.Known || now.Problem != "":
				db.Problem = now.Problem
			case !state.Enabled:
				db.Problem = "MCP is off."
			default:
				db.Shared = true
			}
		}
		state.Databases = append(state.Databases, db)
	}
	sort.Slice(state.Databases, func(i, j int) bool {
		a, b := state.Databases[i], state.Databases[j]
		if a.Connection != b.Connection {
			return a.Connection < b.Connection
		}
		return a.Name < b.Name
	})
	return state
}

var errPermissionsFile = errors.New("the MCP permissions file cannot be used; fix or remove it and start Troth again")

func (h *Hub) SetMCPEnabled(ctx context.Context, enabled bool) (api.MCPState, error) {
	h.mu.Lock()
	if h.problem != "" {
		h.mu.Unlock()
		return h.MCPState(ctx), errPermissionsFile
	}
	if h.perm.Enabled == enabled {
		h.mu.Unlock()
		return h.MCPState(ctx), nil
	}
	h.perm.Enabled = enabled
	err := savePermissions(h.dir, h.perm)
	var ending []*session
	if enabled {
		if err != nil {
			h.perm.Enabled = false // not on unless it is written down
		} else {
			h.stopped = nil
		}
	} else {
		// Off in memory even if the file could not be written: when in
		// doubt, refuse.
		h.stopped = &api.MCPStop{At: h.now(), Reason: "Turned off in Troth."}
		for _, s := range h.sessions {
			ending = append(ending, s)
		}
	}
	h.mu.Unlock()
	for _, s := range ending {
		h.end(s, "off", refusalOff)
	}
	settle(ending)
	h.emit("switch")
	if err != nil && !enabled {
		return h.MCPState(ctx), fmt.Errorf("MCP is off now, but the permissions file could not be written, so it will be on again when Troth next starts: %w", err)
	}
	if err != nil {
		return h.MCPState(ctx), fmt.Errorf("the MCP permissions file could not be written: %w", err)
	}
	return h.MCPState(ctx), nil
}

func (h *Hub) ApproveMCPDatabase(ctx context.Context, profile m.ProfileID, database m.DatabaseID) (api.MCPState, error) {
	now, ok := indexHeld(h.structure.MCPDatabases())[ref{profile, database}]
	if !ok {
		return h.MCPState(ctx), errors.New("Troth has no such database")
	}
	if !now.Known || now.Identity == "" {
		return h.MCPState(ctx), errors.New("Troth does not know yet which database answers under this name; connect to it first")
	}
	h.mu.Lock()
	if h.problem != "" {
		h.mu.Unlock()
		return h.MCPState(ctx), errPermissionsFile
	}
	before := slices.Clone(h.perm.Databases)
	a := approval{Profile: profile, Database: database, Identity: now.Identity, Connection: now.Connection, Name: now.Name, Approved: h.now().UTC()}
	h.perm.Databases = slices.DeleteFunc(h.perm.Databases, func(x approval) bool { return x.Profile == profile && x.Database == database })
	if len(h.perm.Databases) >= maxApprovals {
		h.perm.Databases = before
		h.mu.Unlock()
		return h.MCPState(ctx), errors.New("too many databases are approved")
	}
	h.perm.Databases = append(h.perm.Databases, a)
	err := savePermissions(h.dir, h.perm)
	if err != nil {
		h.perm.Databases = before
	}
	h.mu.Unlock()
	if err != nil {
		return h.MCPState(ctx), fmt.Errorf("the MCP permissions file could not be written: %w", err)
	}
	h.emit("approvals")
	return h.MCPState(ctx), nil
}

func (h *Hub) RevokeMCPDatabase(ctx context.Context, profile m.ProfileID, database m.DatabaseID) (api.MCPState, error) {
	h.mu.Lock()
	kept := slices.DeleteFunc(slices.Clone(h.perm.Databases), func(x approval) bool { return x.Profile == profile && x.Database == database })
	if len(kept) == len(h.perm.Databases) {
		h.mu.Unlock()
		return h.MCPState(ctx), nil
	}
	// Revoked in memory even if the file cannot be written.
	h.perm.Databases = kept
	err := savePermissions(h.dir, h.perm)
	h.mu.Unlock()
	settle(h.open())
	h.emit("approvals")
	if err != nil {
		return h.MCPState(ctx), fmt.Errorf("the database is revoked now, but the permissions file could not be written, so it will be approved again when Troth next starts: %w", err)
	}
	return h.MCPState(ctx), nil
}

func (h *Hub) EndMCPSession(ctx context.Context, id api.MCPSessionID) error {
	h.mu.Lock()
	s, ok := h.sessions[id]
	h.mu.Unlock()
	if !ok {
		return errors.New("there is no such session")
	}
	h.end(s, "ended", sessionEnded)
	settle([]*session{s})
	return nil
}

// session is one `troth mcp` on the link.
type session struct {
	id                              api.MCPSessionID
	client, clientVersion, protocol string
	since                           time.Time
	calls                           int
	lastTool                        string
	lastAt                          time.Time
	recent                          []api.MCPCall

	conn io.ReadWriteCloser
	out  *lineWriter
	// wmu makes the last check of an answer and its writing one step, so
	// that nothing is written after the session ended or MCP went off.
	wmu      sync.Mutex
	ended    bool // under Hub.mu
	inflight int  // under Hub.mu
}

func (s *session) view() api.MCPSession {
	v := api.MCPSession{ID: s.id, Client: s.client, ClientVersion: s.clientVersion, Protocol: s.protocol, Since: s.since,
		Calls: s.calls, LastTool: s.lastTool, Recent: slices.Clone(s.recent)}
	if !s.lastAt.IsZero() {
		at := s.lastAt
		v.LastAt = &at
	}
	if v.Recent == nil {
		v.Recent = []api.MCPCall{}
	}
	return v
}

// admit opens a session for a proxy's hello, or says why not. The session
// comes with its write lock held; the caller releases it after the hello.
func (h *Hub) admit(hello ClientHello, conn io.ReadWriteCloser) (*session, string, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.closed:
		return nil, "closing", notRunning
	case h.problem != "":
		return nil, "off", "MCP is off in Troth: its permissions file could not be read."
	case !h.perm.Enabled:
		return nil, "off", refusalOff
	case len(h.sessions) >= maxSessions:
		return nil, "busy", "Too many assistant sessions are open in Troth."
	}
	h.nextSession++
	s := &session{id: api.MCPSessionID(fmt.Sprintf("s%d", h.nextSession)), client: clip(hello.Client, 128),
		clientVersion: clip(hello.ClientVersion, 64), protocol: clip(hello.Protocol, 32), since: h.now(),
		conn: conn, out: &lineWriter{w: conn}}
	// Held until the hello is written, so that nothing comes before it.
	s.wmu.Lock()
	h.sessions[s.id] = s
	return s, "", ""
}

func clip(s string, n int) string {
	s, _ = cut(s, n)
	return s
}

// settle waits until no answer that passed its last check before a change
// is still being written, so that the change holds for everything written
// after the call that made it returns. A proxy that does not read is cut off
// after two seconds.
func settle(sessions []*session) {
	for _, s := range sessions {
		timer := time.AfterFunc(2*time.Second, func() { s.conn.Close() })
		s.wmu.Lock()
		s.wmu.Unlock()
		timer.Stop()
	}
}

// open lists the sessions there are now.
func (h *Hub) open() []*session {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]*session, 0, len(h.sessions))
	for _, s := range h.sessions {
		out = append(out, s)
	}
	return out
}

// end closes a session after telling the proxy why. A proxy that does not
// read is cut off after two seconds.
func (h *Hub) end(s *session, reason, message string) {
	h.mu.Lock()
	if s.ended {
		h.mu.Unlock()
		return
	}
	s.ended = true
	delete(h.sessions, s.id)
	h.mu.Unlock()
	h.emit("sessions")
	go func() {
		timer := time.AfterFunc(2*time.Second, func() { s.conn.Close() })
		s.wmu.Lock()
		_ = s.out.write(linkMessage{Ended: &linkEnded{Reason: reason, Message: message}})
		s.wmu.Unlock()
		timer.Stop()
		s.conn.Close()
	}()
}

// dropped forgets a session whose connection went away.
func (h *Hub) dropped(s *session) {
	h.mu.Lock()
	gone := !s.ended
	s.ended = true
	delete(h.sessions, s.id)
	h.mu.Unlock()
	s.conn.Close()
	if gone {
		h.emit("sessions")
	}
}

// serve reads a session's calls until the connection ends.
func (h *Hub) serve(s *session, r *lineReader) {
	defer h.dropped(s)
	for {
		line, err := r.next()
		if err != nil {
			return
		}
		var req linkRequest
		if json.Unmarshal(line, &req) != nil || req.ID == 0 {
			return // not a proxy of this Troth
		}
		h.mu.Lock()
		busy := s.inflight >= maxInflight
		if !busy {
			s.inflight++
		}
		h.mu.Unlock()
		if busy {
			s.wmu.Lock()
			_ = s.out.write(linkMessage{ID: req.ID, Result: ptr(errorResult(refusalBusy))})
			s.wmu.Unlock()
			continue
		}
		go func() {
			defer func() {
				h.mu.Lock()
				s.inflight--
				h.mu.Unlock()
			}()
			h.call(s, req)
		}()
	}
}

func ptr[T any](v T) *T { return &v }

// call answers one tool call. The answer is built from a snapshot of the
// approvals and of what is held, and checked against both again just before
// it is written: an approval revoked, MCP turned off, the session ended, or a
// database changed meanwhile, and the call is refused instead.
func (h *Hub) call(s *session, req linkRequest) {
	h.mu.Lock()
	enabled, ended := h.perm.Enabled && h.problem == "", s.ended
	approvals := slices.Clone(h.perm.Databases)
	h.mu.Unlock()
	if ended {
		return
	}
	var out outcome
	if !enabled {
		out = refusal(refusalOff)
	} else {
		sc := newScope(approvals, h.structure.MCPDatabases())
		out = answer(context.Background(), h.structure, sc, req.Tool, req.Arguments)
	}

	s.wmu.Lock()
	defer s.wmu.Unlock()
	h.mu.Lock()
	ended, enabled = s.ended, h.perm.Enabled && h.problem == ""
	approvals = slices.Clone(h.perm.Databases)
	h.mu.Unlock()
	if ended {
		return
	}
	switch {
	case !enabled:
		out = refusal(refusalOff)
	case len(out.touched) > 0:
		if why := stillTheSame(out.touched, newScope(approvals, h.structure.MCPDatabases())); why != "" {
			out = refusal(why)
		}
	}
	if out.suggestion != nil { // a refusal has none
		if why := h.keepSuggestion(s, *out.suggestion); why != "" {
			out = refusal(why)
		}
	}
	// Counted before it is written, so the count is never behind what the
	// assistant has seen.
	h.mu.Lock()
	s.calls++
	s.lastTool, s.lastAt = req.Tool, h.now()
	s.recent = append(s.recent, api.MCPCall{Tool: req.Tool, Database: out.label, At: s.lastAt, Refused: out.refused})
	if len(s.recent) > maxRecent {
		s.recent = slices.Delete(s.recent, 0, len(s.recent)-maxRecent)
	}
	h.mu.Unlock()
	_ = s.out.write(linkMessage{ID: req.ID, Result: &out.result})
	h.emit("calls")
}

// stillTheSame says why an answer built on touched may not be given now, or
// "".
func stillTheSame(touched []*entry, now *scope) string {
	for _, before := range touched {
		after, ok := now.byRef[before.ref]
		if !ok {
			return refusalNotShared
		}
		if after.held.Generation != before.held.Generation || after.held.Identity != before.held.Identity ||
			after.held.Known != before.held.Known || after.held.Problem != before.held.Problem {
			return refusalChanged
		}
	}
	return ""
}
