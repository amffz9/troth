package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"troth/internal/platform"
)

func TestWhichBuildIsNewer(t *testing.T) {
	const early, late = "2026-12-01T10:00:00Z", "2026-12-01T12:00:00+01:00" // an hour later
	for _, test := range []struct {
		one, than build
		want      bool
	}{
		{build{"0.10.0", early}, build{"0.9.0", late}, true},
		{build{"0.9.0", late}, build{"0.10.0", early}, false},
		{build{"0.7.0", late}, build{"0.7.0", early}, true},
		{build{"0.7.0", early}, build{"0.7.0", late}, false},
		{build{"0.7.0", early}, build{"0.7.0", early}, false},
		{build{"0.7.0", late}, build{"0.7.0", ""}, false}, // not known, so nothing is asked
	} {
		if got := test.one.newerThan(test.than); got != test.want {
			t.Errorf("%v newer than %v: %v", test.one, test.than, got)
		}
	}
}

// A second copy takes the running one's place only if it is newer and the user
// agrees; otherwise the running one goes on and hears nothing of it.
func TestTakingOver(t *testing.T) {
	older, own := build{Version: "0.7.0"}, build{Version: "0.8.0"}
	for _, test := range []struct {
		name     string
		running  *build // nil for one that does not say what it is
		agrees   bool
		asks     bool
		tells    bool
		takeOver bool
	}{
		{"an older one, and the user agrees", &older, true, true, false, true},
		{"an older one, and the user does not", &older, false, true, false, false},
		{"the same", &own, true, false, false, false},
		{"one from before they said what they are", nil, true, false, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Set up: a running copy that ends when it is asked to.
			dir, name := t.TempDir(), unusedInstanceName()
			var running *platform.Instance
			heard := make(chan platform.Wish, 4)
			running, first, err := platform.AcquireInstance(name, dir, func(wish platform.Wish) {
				heard <- wish
				if wish == platform.WishQuit("first") {
					running.Close()
				}
			})
			if err != nil || !first {
				t.Fatal(first, err)
			}
			defer running.Close()
			if test.running != nil {
				stop, err := sayRunning(dir, runningCopy{*test.running, "first"})
				if err != nil {
					t.Fatal(err)
				}
				defer stop()
			}
			var asked, told string
			second := secondCopy{name: name, configDir: dir, own: own,
				ask:  func(question string) bool { asked = question; return test.agrees },
				tell: func(message string) { told = message }}

			// Act.
			inst, err := second.takeOver()

			// Expect.
			if err != nil {
				t.Fatal(err)
			}
			if inst != nil {
				defer inst.Close()
			}
			if (inst != nil) != test.takeOver {
				t.Errorf("took over: %v", inst != nil)
			}
			if (asked != "") != test.asks || test.asks && !(strings.Contains(asked, "0.7.0") && strings.Contains(asked, "0.8.0")) {
				t.Errorf("asked: %q", asked)
			}
			if (told != "") != test.tells {
				t.Errorf("told: %q", told)
			}
			select {
			case wish := <-heard:
				if !test.takeOver {
					t.Errorf("the running copy was told %q", wish)
				}
			case <-time.After(200 * time.Millisecond):
			}
		})
	}
}

// A copy that ends by itself just then leaves its place to the second.
func TestTakingOverFromOneThatEnds(t *testing.T) {
	dir, name := t.TempDir(), unusedInstanceName()
	running, _, err := platform.AcquireInstance(name, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(200*time.Millisecond, func() { running.Close() })
	second := secondCopy{name: name, configDir: dir, tell: func(message string) { t.Error(message) }}
	inst, err := second.takeOver()
	if err != nil || inst == nil {
		t.Fatalf("%v, %v", inst, err)
	}
	inst.Close()
}

// Only the copy that the user was asked about ends. If another has taken its
// place meanwhile, or had not written down yet what it is, that is compared anew.
func TestTakingOverAsksAboutTheCopyThatRuns(t *testing.T) {
	dir, name := t.TempDir(), unusedInstanceName()
	own := build{Version: "0.8.0"}
	if _, err := sayRunning(dir, runningCopy{build{Version: "0.7.0"}, "crashed"}); err != nil {
		t.Fatal(err)
	}
	running, _, err := platform.AcquireInstance(name, dir, func(wish platform.Wish) {
		if wish == platform.WishQuit("running") {
			t.Error("a copy as new as the second was told to end")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer running.Close()
	second := secondCopy{name: name, configDir: dir, own: own, tell: func(message string) { t.Error(message) },
		ask: func(string) bool {
			_, err := sayRunning(dir, runningCopy{own, "running"})
			return err == nil
		}}
	if inst, err := second.takeOver(); inst != nil || err != nil {
		t.Fatalf("%v, %v", inst, err)
	}
}

// What is half written is read again.
func TestTakingOverWaitsForWhatRuns(t *testing.T) {
	dir, name := t.TempDir(), unusedInstanceName()
	path := filepath.Join(dir, runningFile)
	if err := os.WriteFile(path, []byte(`{"version":"0.`), 0o600); err != nil {
		t.Fatal(err)
	}
	running, _, err := platform.AcquireInstance(name, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer running.Close()
	time.AfterFunc(200*time.Millisecond, func() { _, _ = sayRunning(dir, runningCopy{build{Version: "0.7.0"}, "first"}) })
	var asked string
	second := secondCopy{name: name, configDir: dir, own: build{Version: "0.8.0"},
		tell: func(message string) { t.Error(message) },
		ask:  func(question string) bool { asked = question; return false }}
	if _, err := second.takeOver(); err != nil || !strings.Contains(asked, "0.7.0") {
		t.Fatalf("asked %q, %v", asked, err)
	}
}
