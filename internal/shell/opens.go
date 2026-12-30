package shell

import (
	"context"
	"time"

	"troth/internal/api"
)

// What an editor asks the window to show happens once, and no view that the
// window fetches again could bring it back. So it is kept, in memory only,
// until the window says that it took it: a window that is still starting, or
// lost contact for a moment, gets it with its next batch of events.

const (
	// mostOpens is how many wait at once; a further one is refused, and the
	// editor is told that it was not shown.
	mostOpens = 16
	// opensWithin is how long one waits. Later it would only surprise.
	opensWithin = 2 * time.Minute
)

// WantedOpen is one request to show something. The window can get it more
// than once, always with the same number.
type WantedOpen struct {
	ID   uint64         `json:"id"`
	Open api.EditorOpen `json:"open"`
	at   time.Time
}

type tookEditorOpenArgs struct {
	ID uint64 `json:"id"`
}

func init() {
	methods["tookEditorOpen"] = takes(func(_ context.Context, b *Bridge, args tookEditorOpenArgs) (any, error) {
		b.tookOpen(args.ID)
		return nil, nil
	})
}

// wantOpened keeps a request and wakes the window. It reports false when too
// many wait already.
func (b *Bridge) wantOpened(open api.EditorOpen) bool {
	b.mu.Lock()
	if len(b.waitingOpensLocked()) >= mostOpens {
		b.mu.Unlock()
		return false
	}
	b.lastOpen++
	b.opens = append(b.opens, WantedOpen{ID: b.lastOpen, Open: open, at: time.Now()})
	b.mu.Unlock()
	b.add(seqEvent{Opens: true})
	return true
}

// waitingOpensLocked forgets the requests that waited too long and returns a
// copy of the others, the oldest first.
func (b *Bridge) waitingOpensLocked() []WantedOpen {
	for len(b.opens) > 0 && time.Since(b.opens[0].at) > opensWithin {
		b.opens = b.opens[1:]
	}
	return append([]WantedOpen(nil), b.opens...)
}

func (b *Bridge) tookOpen(id uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, wanted := range b.opens {
		if wanted.ID == id {
			b.opens = append(b.opens[:i:i], b.opens[i+1:]...)
			return
		}
	}
}
