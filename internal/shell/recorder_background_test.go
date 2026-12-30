package shell

import (
	"context"
	"encoding/json"
	"testing"
)

// The recorder as the program's choices about the background.

func (r *recorder) StaysRunning() (stays, chosen bool) { return true, false }
func (r *recorder) SetStaysRunning(stays bool) error {
	return r.note("SetStaysRunning", stays)
}

// recordedSignIn is apart, because its method names are not its own.
type recordedSignIn struct{ *recorder }

func (recordedSignIn) Possible() bool { return true }
func (recordedSignIn) On() bool       { return false }
func (r recordedSignIn) Set(on bool) error {
	return r.note("SetSignIn", on)
}

func init() {
	dispatchCases["background"] = dispatchCase{args: `null`, reply: `"staysRunning":true`}
	dispatchCases["setStaysRunning"] = dispatchCase{args: `{"on":true}`, call: "SetStaysRunning(true)", reply: `"staysRunningChosen":false`, fails: true}
	dispatchCases["setStartsAtSignIn"] = dispatchCase{args: `{"on":true}`, call: "SetSignIn(true)", reply: `"canStartAtSignIn":true`, fails: true}
}

// chosen is a choice kept in memory.
type chosen struct{ stays *bool }

func (c *chosen) StaysRunning() (bool, bool) {
	if c.stays == nil {
		return true, false
	}
	return *c.stays, true
}
func (c *chosen) SetStaysRunning(stays bool) error { c.stays = &stays; return nil }

// The choice that closing the window quits Troth is the program's own: it
// counts for a window whose page says nothing about it.
func TestClosingFollowsTheChoice(t *testing.T) {
	bridge := NewBridge(&recorder{}, Info{})
	bridge.Attach(Services{Background: &chosen{}})
	bridge.windowOpened(func() {})
	if !bridge.staysRunning() {
		t.Fatal("Troth would end with its window before anybody chose that")
	}
	if reply := bridge.Invoke(context.Background(), "setStaysRunning", json.RawMessage(`{"on":false}`)); reply.Error != "" {
		t.Fatal(reply.Error)
	}
	if bridge.staysRunning() {
		t.Fatal("Troth would go on although the user chose otherwise")
	}
}
