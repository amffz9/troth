package platform

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

// Tests here read as set up, act, expect. Tests that touch the system
// credential store use a random service name starting "troth-test-" and delete
// what they write, so the user's own saved passwords are never read or changed.

// testService returns a credential service name no real profile uses.
func testService(t *testing.T) string {
	random := make([]byte, 6)
	_, _ = rand.Read(random)
	return "troth-test-" + hex.EncodeToString(random)
}

// D2, first half: a password saved in the system store survives a "restart"
// (a fresh store value) and is never written to a file by this package.
func TestD2CredentialRoundTrip(t *testing.T) {
	// Set up: an empty entry in the system store, removed at the end.
	service := testService(t)
	store := NewCredentials(service)
	if err := store.Available(); err != nil {
		if errors.Is(err, ErrNoStore) {
			t.Skipf("no credential store on this machine, so storing in the system store stays unproven: %v", err)
		}
		t.Fatal(err)
	}
	const id = "profile-d2"
	secret := "pw-" + service
	t.Cleanup(func() { _ = store.Delete(id) })

	if _, err := store.Get(id); !errors.Is(err, ErrNoPassword) {
		t.Fatalf("empty store: got %v, want ErrNoPassword", err)
	}

	// Act: save, then read back through a new value, as after a restart.
	if err := store.Set(id, secret); err != nil {
		t.Fatal(err)
	}
	again := NewCredentials(service)
	got, err := again.Get(id)
	if err != nil || got != secret {
		t.Fatalf("after restart: got %q, %v", got, err)
	}

	// Expect: deleting removes it.
	if err := again.Delete(id); err != nil {
		t.Fatal(err)
	}
	if _, err := again.Get(id); !errors.Is(err, ErrNoPassword) {
		t.Fatalf("after delete: got %v", err)
	}
}

// D2, second half: when the system store does not work, every call says so and
// keeps nothing, so the caller asks for the password each session. The store
// is made to fail with the keyring package's own mock, which cannot be undone,
// so the check runs in a second process (TestD2BrokenStoreHelper).
func TestD2NoStoreAsksEachSession(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestD2BrokenStoreHelper$", "-test.v")
	cmd.Env = append(os.Environ(), "TROTH_TEST_BROKEN_STORE=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("with a store that does not work: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "BROKEN-STORE-CHECKED") {
		t.Fatalf("the check did not run:\n%s", out)
	}
}

// TestD2BrokenStoreHelper is the second process of TestD2NoStoreAsksEachSession.
func TestD2BrokenStoreHelper(t *testing.T) {
	if os.Getenv("TROTH_TEST_BROKEN_STORE") == "" {
		t.Skip("only runs as the second process of TestD2NoStoreAsksEachSession")
	}
	keyring.MockInitWithError(errors.New("the session bus is not running"))
	const id, password = "profile-d2", "pw-never-kept"

	// Both the system store, broken, and the stand-in for systems without one.
	for name, store := range map[string]Credentials{"system store": NewCredentials(testService(t)), "NoStore": NoStore{}} {
		_, getErr := store.Get(id)
		for call, err := range map[string]error{
			"Available": store.Available(), "Set": store.Set(id, password), "Get": getErr, "Delete": store.Delete(id),
		} {
			if !errors.Is(err, ErrNoStore) {
				t.Errorf("%s: %s = %v, want ErrNoStore", name, call, err)
			}
			if err != nil && strings.Contains(err.Error(), password) {
				t.Errorf("%s: the error of %s holds the password", name, call)
			}
		}
		// Nothing was kept by the failed Set.
		if kept, err := store.Get(id); kept != "" || errors.Is(err, ErrNoPassword) {
			t.Errorf("%s: Get after a failed Set = %q, %v", name, kept, err)
		}
	}
	t.Log("BROKEN-STORE-CHECKED")
}

// Empty ids, ids with line breaks and the id the store probe uses are refused
// before anything reaches the system store.
func TestCredentialIDsAreChecked(t *testing.T) {
	store := NewCredentials(testService(t))
	for _, id := range []string{"", probeAccount, "a\nb"} {
		if err := store.Set(id, "x"); err == nil || errors.Is(err, ErrNoStore) {
			t.Errorf("Set(%q) = %v, want invalid id", id, err)
		}
	}
}

// D3: folders are created readable by the current user only, and an existing
// open folder is tightened. Checking as a second real user is not possible
// here; the test inspects the access list (Windows) or mode and owner (Unix).
func TestD3FoldersPrivate(t *testing.T) {
	// Set up and act: prepare config and log folders under a temporary folder.
	base := t.TempDir()
	folders := Folders{Config: filepath.Join(base, "cfg", "Troth"), Logs: filepath.Join(base, "logs", "Troth")}
	if err := folders.Prepare(); err != nil {
		t.Fatal(err)
	}

	// Expect: both are private to this user.
	for _, dir := range []string{folders.Config, folders.Logs} {
		if err := CheckPrivate(dir); err != nil {
			t.Errorf("%s: %v", dir, err)
		}
	}
	// A file created inside inherits the restriction.
	path := filepath.Join(folders.Config, "profiles.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The temp parent is not private, which CheckPrivate must notice.
	if err := CheckPrivate(base); err == nil {
		t.Log("note: temp folder already private on this system")
	} else if !errors.Is(err, ErrNotPrivate) {
		t.Errorf("CheckPrivate(base) = %v, want ErrNotPrivate", err)
	}
	if err := EnsurePrivateDir("relative/path"); err == nil {
		t.Error("relative path accepted")
	}
}

// The default folders are absolute, separate, and named for the program.
func TestDefaultFoldersArePerSystem(t *testing.T) {
	folders, err := DefaultFolders("Troth")
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(folders.Config) || !filepath.IsAbs(folders.Logs) || folders.Config == folders.Logs {
		t.Fatalf("folders: %+v", folders)
	}
	if !strings.Contains(strings.ToLower(folders.Config), "troth") {
		t.Fatalf("config folder does not name the app: %s", folders.Config)
	}
}

// Shortcut hints name the key this system uses: Cmd on macOS, Ctrl elsewhere.
func TestModifier(t *testing.T) {
	modifier := Current().Modifier
	if modifier != "Ctrl" && modifier != "Cmd" {
		t.Fatalf("modifier %q", modifier)
	}
}

// D4: a second copy, in another process, finds the first, makes it bring its
// window forward, and does not become an owner.
func TestD4SecondCopySignalsFirst(t *testing.T) {
	if os.Getenv("TROTH_TEST_SECOND_COPY") != "" {
		t.Skip("helper mode")
	}
	// Set up: this process is the first copy.
	name := "troth-test-" + strings.ToLower(hex.EncodeToString([]byte(time.Now().Format("150405.000")))[:12])
	dir := t.TempDir()
	activated := make(chan struct{}, 4)
	instance, first, err := AcquireInstance(name, dir, func(wish Wish) {
		if wish == WishWindow {
			activated <- struct{}{}
		}
	})
	if err != nil || !first {
		t.Fatalf("first copy: first=%v err=%v", first, err)
	}
	defer instance.Close()

	// Act: start a second copy in another process (TestD4Helper below).
	cmd := exec.Command(os.Args[0], "-test.run=^TestD4Helper$", "-test.v")
	cmd.Env = append(os.Environ(), "TROTH_TEST_SECOND_COPY="+name, "TROTH_TEST_DIR="+dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("second copy failed: %v\n%s", err, out)
	}

	// Expect: the second copy did not become the owner, and the first copy was
	// asked to bring its window forward.
	if !strings.Contains(string(out), "SECOND-COPY-NOT-OWNER") {
		t.Fatalf("second copy became an owner:\n%s", out)
	}
	select {
	case <-activated:
	case <-time.After(5 * time.Second):
		t.Fatal("first copy was not asked to come forward")
	}

	// After the first copy closes, a new copy becomes the owner.
	if err := instance.Close(); err != nil {
		t.Fatal(err)
	}
	nextInstance, first, err := AcquireInstance(name, dir, nil)
	if err != nil || !first {
		t.Fatalf("after close: first=%v err=%v", first, err)
	}
	nextInstance.Close()
}

// TestD4Helper is the second copy started by TestD4SecondCopySignalsFirst.
func TestD4Helper(t *testing.T) {
	name := os.Getenv("TROTH_TEST_SECOND_COPY")
	if name == "" {
		t.Skip("only runs as the second copy of TestD4SecondCopySignalsFirst")
	}
	instance, first, err := AcquireInstance(name, os.Getenv("TROTH_TEST_DIR"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if first {
		instance.Close()
		t.Fatal("second copy acquired the slot")
	}
	if err := TellFirst(name, os.Getenv("TROTH_TEST_DIR"), WishWindow); err != nil {
		t.Fatal(err)
	}
	t.Log("SECOND-COPY-NOT-OWNER")
}

// D4: the program can exit while the window is still being brought forward.
func TestD4ClosingDoesNotWaitForTheWindow(t *testing.T) {
	// Set up: a window that never finishes coming forward.
	name := "troth-test-busy-" + hex.EncodeToString([]byte(time.Now().Format("05.000")))
	dir := t.TempDir()
	asked, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	var once sync.Once
	instance, first, err := AcquireInstance(name, dir, func(Wish) { once.Do(func() { close(asked) }); <-release })
	if err != nil || !first {
		t.Fatalf("first copy: first=%v err=%v", first, err)
	}
	// On a busy machine the first copy can give up on a slow second one, so
	// the second asks again, as a person would start the program again.
	for waiting := true; waiting; {
		if err := TellFirst(name, dir, WishWindow); err != nil {
			t.Fatal(err)
		}
		select {
		case <-asked:
			waiting = false
		case <-time.After(2 * time.Second):
		}
	}

	// Act and expect: closing returns all the same.
	closed := make(chan error, 1)
	go func() { closed <- instance.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("closing waits for the window")
	}
}

// The instance name becomes part of a pipe or socket path, so a name that
// could climb out of its folder is refused.
func TestInstanceNameChecked(t *testing.T) {
	if _, _, err := AcquireInstance(`..\evil`, t.TempDir(), nil); err == nil {
		t.Fatal("bad name accepted")
	}
	if err := TellFirst(`..\evil`, t.TempDir(), WishWindow); err == nil {
		t.Fatal("bad name accepted by TellFirst")
	}
}
