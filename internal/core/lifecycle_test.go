package core

import (
	"context"
	"sync"
	"testing"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

func TestRefreshModeIsIndependentOfWriteAccess(t *testing.T) {
	f := newFixture(t, m.EnvUnset)
	f.loadNames(f.profileID, f.billingID)
	f.clock.Advance(2 * f.limits.FocusRefreshAge)
	for _, tc := range []struct {
		env          m.Environment
		mode         m.RefreshMode
		selectedOnly bool
		want         bool
	}{
		{m.EnvLive, m.RefreshDefault, false, false},
		{m.EnvLive, m.RefreshOnFocus, false, true},
		{m.EnvLive, m.RefreshOnFocus, true, false},
		{m.EnvDev, m.RefreshManual, false, false},
		{m.EnvDev, m.RefreshDefault, false, true},
	} {
		settings := f.connectionView(f.profileID).Profile
		settings.Environment, settings.RefreshMode = tc.env, tc.mode
		settings.OnlyLoadNamed = tc.selectedOnly
		if _, err := f.core.SaveConnection(f.ctx, api.ProfileInput{Profile: settings}); err != nil {
			t.Fatal(err)
		}
		f.core.mu.Lock()
		p := f.core.profiles[f.profileID]
		due := f.core.dueForAutoRefreshLocked(p, p.databases[f.billingID], f.clock.Now())
		f.core.mu.Unlock()
		if due != tc.want {
			t.Errorf("%+v: due = %v", tc, due)
		}
	}
}

// No goroutine outlives Close, even with a read stuck at a pause.
func TestCloseEndsEveryRead(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.catalog.Pause("names:between-passes") // never released
	closing := inBackground(func() error { _, err := f.core.LoadNames(context.Background(), f.profileID, f.billingID); return err })
	time.Sleep(20 * time.Millisecond)
	finished := inBackground(func() error { return f.core.Close() })
	receive(t, finished)
	receive(t, closing)
	if _, err := f.core.LoadNames(f.ctx, f.profileID, f.billingID); err != ErrClosed {
		t.Fatalf("after Close: %v", err)
	}
}

// Review 29: Every caller of Close waits for shutdown to finish.
func TestConcurrentCloseWaits(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	blocking := make(chan struct{})
	var once sync.Once
	entered := make(chan struct{})
	f.core.Subscribe(func(api.Event) {
		once.Do(func() { close(entered); <-blocking })
	})
	f.loadNames(f.profileID, f.billingID)
	receive(t, entered)

	firstClose := inBackground(func() error { return f.core.Close() })
	secondClose := inBackground(func() error { return f.core.Close() })
	select {
	case <-secondClose:
		t.Fatal("a second Close returned while the dispatcher was still running")
	case <-firstClose:
		t.Fatal("Close returned while the dispatcher was still running")
	case <-time.After(50 * time.Millisecond):
	}
	close(blocking)
	receive(t, firstClose)
	receive(t, secondClose)
}

// Review 26: A subscriber may call the core's methods from its callback, and after
// its cancel returns it is not called again.
func TestCallbackMayCallCore(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	calledBack := make(chan int, 100)
	var cancel func()
	cancel = f.core.Subscribe(func(api.Event) {
		calledBack <- len(f.core.Connections(context.Background()))
		cancel()
	})

	f.loadNames(f.profileID, f.billingID)
	if connections := receive(t, calledBack); connections != 1 {
		t.Fatalf("the callback read the core: %d connections", connections)
	}
	f.loadNames(f.profileID, f.billingID)
	f.core.Close() // waits for every delivery

	if len(calledBack) != 0 {
		t.Fatalf("a cancelled subscriber was called %d more times", len(calledBack))
	}
}

// 17 and the queued automatic refresh: a refresh queued on a dev database
// does no I/O if the database becomes live before it runs.
func TestQueuedAutomaticRefreshRechecksEnvironment(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	f.clock.Advance(2 * f.limits.FocusRefreshAge)
	reached, release := make(chan struct{}), make(chan struct{})
	finished := make(chan struct{})
	f.core.mu.Lock()
	f.core.beforeAutoRead = func() { reached <- struct{}{}; <-release }
	f.core.afterAutoRead = func() { close(finished) }
	f.core.mu.Unlock()

	f.core.FocusGained(f.ctx)
	receive(t, reached)
	if err := f.core.SetEnvironment(f.ctx, f.profileID, f.billingID, m.EnvLive); err != nil {
		t.Fatal(err)
	}
	before := countCalls(f.catalog, "names")
	close(release)
	receive(t, finished)

	if after := countCalls(f.catalog, "names"); after != before {
		t.Fatalf("a queued automatic refresh read a database that had become live (%d reads)", after-before)
	}
}
