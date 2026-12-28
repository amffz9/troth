package fake

import (
	"sort"
	"strings"
	"sync"
	"time"

	m "troth/internal/model"
)

// Server is one fake SQL Server instance.
type Server struct {
	mu          sync.Mutex
	clock       Clock
	name        string
	principal   string
	password    string
	sysadmin    bool
	cert        string
	openErr     error
	dbs         []*DB
	nextID      int
	nextSession int
	conns       map[*conn]bool
	pauses      map[string][]*Pause
	hooks       map[string][]*pointHook
	failNext    map[string][]*m.Error
	failAt      map[string][]*m.Error
	calls       []string
	hist        map[int][]Version
	plant       func([]m.NamedColumn) []m.NamedColumn
}

func NewServer(clock Clock, name, principal, password string) *Server {
	return &Server{clock: clock, name: name, principal: principal, password: password, cert: "c0ffee" + name,
		conns: map[*conn]bool{}, pauses: map[string][]*Pause{}, hooks: map[string][]*pointHook{}, failNext: map[string][]*m.Error{},
		failAt: map[string][]*m.Error{}, hist: map[int][]Version{}, nextID: 100}
}

func (s *Server) lock() { s.mu.Lock() }

func (s *Server) unlock() { s.mu.Unlock() }

// AddDB adds a listed, online database. guid "" means the database has none.
func (s *Server) AddDB(name, guid, created string) *DB {
	s.lock()
	defer s.unlock()
	database := &DB{s: s, name: name, guid: guid, guidVisible: true, created: created, state: "ONLINE", coverage: m.CoverageFull, listed: true,
		schemas: map[int]string{1: "dbo"}, objs: map[int]*fakeObject{}, fks: map[int]*foreignKey{}}
	s.dbs = append(s.dbs, database)
	return database
}

// dbByName finds a database as SQL Server does by default: by its name as
// written, or else without regard to capitals.
func (s *Server) dbByName(name string) *DB {
	for _, database := range s.dbs {
		if database.name == name {
			return database
		}
	}
	for _, database := range s.dbs {
		if strings.EqualFold(database.name, name) {
			return database
		}
	}
	return nil
}

func (s *Server) SetPrincipal(principal string) { s.lock(); s.principal = principal; s.unlock() }

// SetName changes the server name, as a container recreated on the same data
// volume gets a new host name.
func (s *Server) SetName(name string) { s.lock(); s.name = name; s.unlock() }

func (s *Server) SetSysadmin(on bool) { s.lock(); s.sysadmin = on; s.unlock() }

func (s *Server) SetCert(certificate string) { s.lock(); s.cert = certificate; s.unlock() }

// SetOpenError makes Open fail with e until cleared with nil.
func (s *Server) SetOpenError(failure *m.Error) {
	s.lock()
	defer s.unlock()
	s.openErr = nil
	if failure != nil {
		s.openErr = failure
	}
}

// SetOpenFailure makes Open fail with any error, as a driver might, until
// cleared with nil.
func (s *Server) SetOpenFailure(err error) { s.lock(); s.openErr = err; s.unlock() }

// OpenConns counts connections that are open and not closed.
func (s *Server) OpenConns() int { s.lock(); defer s.unlock(); return len(s.conns) }

// FailNext makes the next call of op ("server", "probe", "names", "detail",
// "source", "resolve", "second") fail with e; "op@Name" narrows it to one
// database. Queue several for several calls.
func (s *Server) FailNext(op string, failure *m.Error) {
	s.lock()
	s.failNext[op] = append(s.failNext[op], failure)
	s.unlock()
}

// SetLocked makes every read that covers the object time out, as if another
// session held a lock on it.
func (s *Server) SetLocked(id int, on bool) {
	s.lock()
	defer s.unlock()
	if object, _ := s.findObj(id); object != nil {
		object.locked = on
	}
}

// FailAt makes the next read that reaches point fail there with e.
func (s *Server) FailAt(point string, failure *m.Error) {
	s.lock()
	s.failAt[point] = append(s.failAt[point], failure)
	s.unlock()
}

// PlantSecondSource rewrites what SecondSource returns (to plant an error).
func (s *Server) PlantSecondSource(plant func([]m.NamedColumn) []m.NamedColumn) {
	s.lock()
	s.plant = plant
	s.unlock()
}

// Calls returns the log of adapter calls ("op db").
func (s *Server) Calls() []string {
	s.lock()
	defer s.unlock()
	return append([]string(nil), s.calls...)
}

func (s *Server) ResetCalls() { s.lock(); s.calls = nil; s.unlock() }

// ResetSessions gives every open connection a new session id (a reset).
func (s *Server) ResetSessions() {
	s.lock()
	defer s.unlock()
	for conn := range s.conns {
		s.nextSession++
		conn.session = s.nextSession
	}
}

// Version is one recorded state of an object.
type Version struct {
	At      time.Time
	Present bool
	DBIdent string // the database's GUID, or "name:" + name without one
	Schema  string
	Name    string
}

func (s *Server) record(object *fakeObject, database *DB, present bool) {
	version := Version{At: s.clock.Now(), Present: present}
	if present {
		version.DBIdent, version.Schema, version.Name = database.ident(), database.schemas[object.schemaID], object.name
	}
	s.hist[object.id] = append(s.hist[object.id], version)
}

func (s *Server) recordDB(database *DB) {
	ids := make([]int, 0, len(database.objs))
	for id := range database.objs {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for _, id := range ids {
		s.record(database.objs[id], database, true)
	}
}

// WasAt reports whether the object was present in the database with the
// given identity, schema and name at some moment in [from, to].
func (s *Server) WasAt(id int, dbIdent, schema, name string, from, to time.Time) bool {
	s.lock()
	defer s.unlock()
	versions := s.hist[id]
	for i, version := range versions {
		start := version.At
		end := time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
		if i+1 < len(versions) {
			end = versions[i+1].At
		}
		// The version holds during [start, end).
		if !start.After(to) && end.After(from) && version.Present && version.DBIdent == dbIdent && version.Schema == schema && version.Name == name {
			return true
		}
	}
	return false
}
