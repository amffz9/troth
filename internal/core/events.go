package core

import (
	"sort"

	"troth/internal/api"
	m "troth/internal/model"
)

// Subscribe registers fn for change notices. Notices are delivered in order by
// one goroutine, without locks held, so fn may call the core's methods. fn
// must not call Close: Close waits for the delivery in progress to return,
// and from inside it would wait for itself. After cancel returns, fn is not
// called again, except for a call already in progress.
func (c *Core) Subscribe(callback func(api.Event)) (cancel func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := c.nextSubscriber
	c.nextSubscriber++
	c.subscribers[id] = callback
	return func() {
		c.mu.Lock()
		delete(c.subscribers, id)
		c.mu.Unlock()
	}
}

// emitLocked queues a change notice for the dispatcher.
func (c *Core) emitLocked(profileID m.ProfileID, databaseID m.DatabaseID, key *m.ObjectKey) {
	var copied *m.ObjectKey
	if key != nil {
		heldKey := *key
		copied = &heldKey
	}
	c.queueLocked(api.Event{Profile: profileID, Database: databaseID, Key: copied})
}

func (c *Core) queueLocked(event api.Event) {
	c.pending = append(c.pending, event)
	select {
	case c.wake <- struct{}{}:
	default: // a signal is already pending
	}
}

// dispatch delivers events, in order, outside every lock and every operation,
// until Close stops it.
func (c *Core) dispatch() {
	defer close(c.dispatchDone)
	for {
		select {
		case <-c.stopDispatch:
			return
		case <-c.wake:
		}
		c.mu.Lock()
		events := c.pending
		c.pending = nil
		c.mu.Unlock()
		for _, event := range events {
			c.deliver(event)
		}
	}
}

// deliver calls every subscriber, oldest first, that is still subscribed
// when its turn comes.
func (c *Core) deliver(event api.Event) {
	c.mu.Lock()
	ids := make([]int, 0, len(c.subscribers))
	for id := range c.subscribers {
		ids = append(ids, id)
	}
	c.mu.Unlock()
	sort.Ints(ids)
	for _, id := range ids {
		c.mu.Lock()
		callback, subscribed := c.subscribers[id]
		c.mu.Unlock()
		if subscribed {
			callback(event)
		}
	}
}
