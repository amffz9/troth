package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"troth/internal/platform"
	"troth/internal/update"
)

// Troth runs in the background, and is one file that the user replaces by
// downloading another. So a newer one is often started while an older one
// runs. It would only bring the older one's window forward, and the user would
// go on with that without knowing. This file is how the newer takes over.

// runningFile says which Troth runs. It is there as long as that one runs.
const runningFile = "running.json"

// build tells two builds of Troth apart.
type build struct {
	Version string `json:"version"`
	// CommitTime is when the commit it was built from was made (RFC 3339), or
	// "" for a build from outside a git checkout.
	CommitTime string `json:"commitTime,omitempty"`
}

func thisBuild() build {
	info := programInfo(false)
	return build{Version: info.Version, CommitTime: info.CommitTime}
}

// runningCopy is what runningFile holds.
type runningCopy struct {
	build
	// ID is another one each time Troth starts. A copy that crashed leaves its
	// file behind, and by this the next is not taken for it.
	ID string `json:"id"`
}

func thisCopy() runningCopy { return runningCopy{build: thisBuild(), ID: rand.Text()} }

// newerThan compares the versions, and for the same version the commits: main
// carries the number of the release that is being prepared.
func (b build) newerThan(other build) bool {
	if b.Version != other.Version {
		return update.IsNewer(b.Version, other.Version)
	}
	own, ownErr := time.Parse(time.RFC3339, b.CommitTime)
	others, othersErr := time.Parse(time.RFC3339, other.CommitTime)
	return ownErr == nil && othersErr == nil && own.After(others)
}

// sayRunning writes down that this copy runs, until the returned function is
// called.
func sayRunning(configDir string, running runningCopy) (stop func(), err error) {
	path := filepath.Join(configDir, runningFile)
	data, err := json.Marshal(running)
	if err != nil {
		return func() {}, err
	}
	return func() { _ = os.Remove(path) }, os.WriteFile(path, data, 0o600)
}

// whatRuns reads what sayRunning wrote. It is not known while that is only
// half written.
func whatRuns(configDir string) (running runningCopy, isKnown bool) {
	data, err := os.ReadFile(filepath.Join(configDir, runningFile))
	if err != nil {
		return runningCopy{}, false
	}
	return running, json.Unmarshal(data, &running) == nil
}

const (
	// saysWithin is how long the running copy gets to write down what it is: it
	// may be starting too.
	saysWithin = time.Second
	// endsWithin is how long it gets to end. It may ask the user something
	// first, about an open transaction for example.
	endsWithin = time.Minute
)

// secondCopy is a Troth that the user started while another one runs.
type secondCopy struct {
	name, configDir string
	own             build
	onWish          func(platform.Wish)
	ask             func(question string) (yes bool)
	tell            func(message string)
}

// takeOver ends the running copy if this one is newer and the user agrees, and
// returns the slot it had. Without an instance and an error, the running copy
// is to go on.
func (c secondCopy) takeOver() (*platform.Instance, error) {
	running, isKnown := runningCopy{}, false
	for deadline := time.Now().Add(saysWithin); !isKnown && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if inst, first, err := platform.AcquireInstance(c.name, c.configDir, c.onWish); err != nil || first {
			return inst, err // the other one has just ended
		}
		running, isKnown = whatRuns(c.configDir)
	}
	if !isKnown {
		c.tell("An older Troth is running, so this one (" + c.own.Version + ") does not start.\n\n" +
			"To go on with this one, quit the older from its icon by the clock, then start this one again.")
		return nil, nil
	}
	if !c.own.newerThan(running.build) || !c.ask(takeOverQuestion(c.own, running.build)) {
		return nil, nil
	}
	platform.LetOthersComeForward() // it may have to ask something
	isAsked := false
	for deadline := time.Now().Add(endsWithin); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if inst, first, err := platform.AcquireInstance(c.name, c.configDir, c.onWish); err != nil || first {
			return inst, err
		}
		if now, isKnown := whatRuns(c.configDir); isKnown && now.ID != running.ID {
			return c.takeOver() // the user was asked about another one
		}
		if !isAsked {
			isAsked = platform.TellFirst(c.name, c.configDir, platform.WishQuit(running.ID)) == nil
		}
	}
	return nil, errors.New("the older Troth is still running; quit it from its icon, then start this one again")
}

func takeOverQuestion(own, running build) string {
	older, newer := running.Version, own.Version
	if older == newer { // two builds of one version
		older += " (built from " + shortTime(running.CommitTime) + ")"
		newer += " (built from " + shortTime(own.CommitTime) + ")"
	}
	return "Troth " + older + " is running, and this is a newer one, " + newer + ".\n\n" +
		"Quit the older and go on with this one? Its connections and queries end. It asks first if a transaction is open or a statement runs."
}

// shortTime writes the time of a commit for people.
func shortTime(commitTime string) string {
	at, err := time.Parse(time.RFC3339, commitTime)
	if err != nil {
		return commitTime
	}
	return at.Local().Format("2006-01-02 15:04")
}
