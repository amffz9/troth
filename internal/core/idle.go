package core

import (
	"fmt"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// A connection can end itself after some minutes without use
// (Profile.IdleMinutes), so that a server does not keep a session for
// somebody who has gone. It is off unless asked for. It never ends work: not
// while a query runs or a row is being changed, and not while a transaction
// is open, because the server would roll that back, and with it rows changed
// but not committed. The password stays as it was (saved, or typed for this
// session), so connecting again asks for nothing.

// idleCheckEvery is how often connections are looked at. An idle time is in
// whole minutes, so a connection ends at most this much later than set.
const idleCheckEvery = 30 * time.Second

// watchIdle looks for idle connections until the core closes. It is not
// counted in c.wg, which tests wait on for the work of a call to end: this
// goroutine never ends before Close.
func (c *Core) watchIdle() {
	go func() {
		ticker := time.NewTicker(idleCheckEvery)
		defer ticker.Stop()
		for {
			select {
			case <-c.root.Done():
				return
			case <-ticker.C:
				c.disconnectIdle()
			}
		}
	}()
}

// touch records that the user asked something of a connection. Reads the
// program makes by itself, such as a refresh on focus, are not use.
func (c *Core) touch(profileID m.ProfileID) {
	now := c.clock.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if profile, ok := c.profiles[profileID]; ok {
		profile.lastUse = now
	}
}

// disconnectIdle ends every connection that has been idle for longer than
// its setting allows.
func (c *Core) disconnectIdle() {
	now := c.clock.Now()
	var toClose []m.Conn
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	for _, profile := range c.profiles {
		minutes := profile.settings.IdleMinutes
		if minutes <= 0 || profile.conn == nil || profile.transport != api.Connected {
			continue
		}
		busy, ran := c.Engine.Activity(profile.settings.ID)
		last := latest(profile.since, profile.lastUse, ran)
		if busy || now.Sub(last) < time.Duration(minutes)*time.Minute {
			continue
		}
		why := fmt.Sprintf("not used for %d minutes, as its settings ask; connecting again needs no password", minutes)
		if conn := c.disconnectLocked(profile, why); conn != nil {
			toClose = append(toClose, conn)
		}
	}
	c.mu.Unlock()
	for _, conn := range toClose {
		conn.Close()
	}
}

func latest(times ...time.Time) time.Time {
	var last time.Time
	for _, t := range times {
		if t.After(last) {
			last = t
		}
	}
	return last
}
