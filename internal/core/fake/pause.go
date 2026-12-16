package fake

import (
	"context"
	"sync"

	m "troth/internal/model"
)

// Pause is a one-shot stop at a named point.
type Pause struct {
	reached chan struct{}
	release chan struct{}
	once    sync.Once
	ronce   sync.Once
}

// Reached is closed when a read arrives at the point.
func (p *Pause) Reached() <-chan struct{} { return p.reached }

// Release lets the paused read continue.
func (p *Pause) Release() { p.ronce.Do(func() { close(p.release) }) }

// Pause makes the next read that reaches point stop there.
func (s *Server) Pause(point string) *Pause {
	pause := &Pause{reached: make(chan struct{}), release: make(chan struct{})}
	s.lock()
	s.pauses[point] = append(s.pauses[point], pause)
	s.unlock()
	return pause
}

type pointHook struct{ fn func() }

// Hook runs fn every time a read reaches point. It returns a remover.
func (s *Server) Hook(point string, interfere func()) func() {
	hook := &pointHook{interfere}
	s.lock()
	s.hooks[point] = append(s.hooks[point], hook)
	s.unlock()
	return func() {
		s.lock()
		defer s.unlock()
		hooks := s.hooks[point]
		for i, other := range hooks {
			if other == hook {
				s.hooks[point] = append(hooks[:i], hooks[i+1:]...)
				return
			}
		}
	}
}

// Cut kills every open connection, as a network drop would.
func (s *Server) Cut() {
	s.lock()
	var conns []*conn
	for conn := range s.conns {
		conns = append(conns, conn)
	}
	s.unlock()
	for _, conn := range conns {
		conn.kill()
	}
}

// waitAt runs the hooks of a point, waits at a queued pause and returns a
// queued failure. dead, when not nil, ends the wait as a lost connection.
func (s *Server) waitAt(ctx context.Context, name, databaseName string, dead <-chan struct{}) error {
	s.lock()
	var hooks []*pointHook
	hooks = append(hooks, s.hooks[name]...)
	hooks = append(hooks, s.hooks[name+"@"+databaseName]...)
	var pause *Pause
	for _, point := range []string{name + "@" + databaseName, name} {
		if pauses := s.pauses[point]; len(pauses) > 0 {
			pause = pauses[0]
			s.pauses[point] = pauses[1:]
			break
		}
	}
	var fail *m.Error
	for _, point := range []string{name + "@" + databaseName, name} {
		if failures := s.failAt[point]; len(failures) > 0 {
			failure := *failures[0]
			fail = &failure
			s.failAt[point] = failures[1:]
			break
		}
	}
	s.unlock()
	for _, hook := range hooks {
		hook.fn()
	}
	if pause != nil {
		pause.once.Do(func() { close(pause.reached) })
		select {
		case <-pause.release:
		case <-ctx.Done():
			return ctxErr(ctx)
		case <-dead:
			return errLost
		}
	}
	if fail != nil {
		return fail
	}
	return nil
}
