package shell

import "sync"

// Activation carries "bring the window forward" from a second copy of the
// program to the window. The request can come while the program is still
// starting; it is then remembered and carried out once the window is ready.
// The zero value is ready to use.
type Activation struct {
	mu        sync.Mutex
	bring     func() // set once the window can come forward
	requested bool   // a request came before that
}

// Request brings the window forward now, or as soon as there is one.
func (a *Activation) Request() {
	a.mu.Lock()
	bring := a.bring
	if bring == nil {
		a.requested = true
	}
	a.mu.Unlock()
	if bring != nil {
		bring()
	}
}

// ready says the window can come forward, and carries out a waiting request.
func (a *Activation) ready(bring func()) {
	a.mu.Lock()
	a.bring = bring
	waiting := a.requested
	a.requested = false
	a.mu.Unlock()
	if waiting {
		bring()
	}
}
