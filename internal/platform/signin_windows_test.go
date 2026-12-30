package platform

import (
	"fmt"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

// testSignIn returns an entry in a part of the registry that starts nothing.
func testSignIn(t *testing.T, program string) SignIn {
	t.Helper()
	root := fmt.Sprintf(`Software\troth-test-%d`, time.Now().UnixNano())
	keys := signInKeys{run: root + `\Run`, approved: root + `\Approved`}
	t.Cleanup(func() {
		for _, path := range []string{keys.run, keys.approved, root} {
			_ = registry.DeleteKey(registry.CURRENT_USER, path)
		}
	})
	return SignIn{name: "Troth", program: program, keys: keys}
}

func TestSignInEntry(t *testing.T) {
	entry := testSignIn(t, `C:\Old place\troth.exe`)
	if entry.On() {
		t.Fatal("on before anybody turned it on")
	}
	if err := entry.FollowProgram(); err != nil || entry.On() {
		t.Fatalf("a start of the program made an entry (%v)", err)
	}

	if err := entry.Set(true); err != nil {
		t.Fatal(err)
	}
	if command, _ := entry.command(); !entry.On() || command != `"C:\Old place\troth.exe" --background` {
		t.Fatalf("on %v, command %s", entry.On(), command)
	}

	// The user goes on with a copy in another folder.
	moved := entry
	moved.program = `D:\New\troth.exe`
	if err := moved.FollowProgram(); err != nil {
		t.Fatal(err)
	}
	if command, _ := moved.command(); command != `"D:\New\troth.exe" --background` {
		t.Fatalf("the entry still starts %s", command)
	}

	if err := moved.Set(false); err != nil {
		t.Fatal(err)
	}
	if command, _ := moved.command(); moved.On() || command != "" {
		t.Fatalf("on %v, command %q after it was turned off", moved.On(), command)
	}
}

// What the user turned off in Windows' own list is off, stays off when the
// program moves, and is on again once the user turns it on in Troth.
func TestSignInTurnedOffInWindows(t *testing.T) {
	entry := testSignIn(t, `C:\troth.exe`)
	if err := entry.Set(true); err != nil {
		t.Fatal(err)
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, entry.keys.approved, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer key.Close()
	if err := key.SetBinaryValue(entry.name, []byte{3, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8}); err != nil {
		t.Fatal(err)
	}
	if entry.On() {
		t.Fatal("on although Windows has it turned off")
	}
	entry.program = `D:\troth.exe`
	if err := entry.FollowProgram(); err != nil || entry.On() {
		t.Fatalf("a move of the program turned it on (%v)", err)
	}
	if err := entry.Set(true); err != nil || !entry.On() {
		t.Fatalf("it stays off after it was turned on (%v)", err)
	}
}
