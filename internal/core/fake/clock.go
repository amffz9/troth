package fake

import (
	"sync"
	"time"
)

// Clock is shared with the core in tests so that intervals are comparable.
type Clock interface{ Now() time.Time }

// TickClock advances by one millisecond on every call. Safe for concurrent use.
type TickClock struct {
	mu sync.Mutex
	t  time.Time
}

func NewTickClock() *TickClock {
	return &TickClock{t: time.Date(2026, 12, 16, 14, 0, 0, 0, time.UTC)}
}

func (c *TickClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(time.Millisecond)
	return c.t
}

// Advance moves the clock forward.
func (c *TickClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}
