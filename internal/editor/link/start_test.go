package link

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"troth/internal/editor/lsp"
)

func touch(t *testing.T, path string) string {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// The program to start is the caller if it is Troth, else the one Troth
// wrote down when it ran last. A path that is no longer there is passed over.
func TestFindProgram(t *testing.T) {
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("ProgramFiles", "")
	t.Setenv("PATH", "")
	dir := t.TempDir()
	if got, ok := FindProgram(dir, ""); ok {
		t.Fatalf("found %s where there is nothing", got)
	}
	recorded := touch(t, filepath.Join(dir, "troth-recorded.exe"))
	if err := os.WriteFile(filepath.Join(dir, programFile), []byte(recorded+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := FindProgram(dir, ""); got != recorded {
		t.Errorf("found %q, want the recorded %q", got, recorded)
	}
	own := touch(t, filepath.Join(dir, "troth-own.exe"))
	if got, _ := FindProgram(dir, own); got != own {
		t.Errorf("found %q, want the caller %q", got, own)
	}
	os.Remove(recorded)
	if got, ok := FindProgram(dir, ""); ok {
		t.Errorf("found %q though the recorded program is gone", got)
	}
}

// The editor asks the proxy to start Troth, and is told in a sentence when
// that cannot be done. The request is never passed on.
func TestProxyStartsTheProgram(t *testing.T) {
	tr := newTroth(t)
	started := 0
	var fail error
	e, _ := startProxy(t, ProxyConfig{Dial: tr.dial, Retry: 20 * time.Millisecond, Version: "test", Start: func() error {
		started++
		return fail
	}})
	var init lsp.InitializeResult
	e.call("initialize", initParams(true), &init)

	var got StartResult
	e.call(StartMethod, map[string]any{}, &got)
	if !got.Started || started != 1 {
		t.Fatalf("start: %+v after %d starts", got, started)
	}
	fail = errNotInstalled
	e.call(StartMethod, map[string]any{}, &got)
	if got.Started || got.Reason != errNotInstalled.Error() || !got.NotInstalled {
		t.Fatalf("no program: %+v", got)
	}
	fail, got = errors.New("It could not be started."), StartResult{}
	e.call(StartMethod, map[string]any{}, &got)
	if got.Started || got.Reason == "" || got.NotInstalled {
		t.Fatalf("a start that fails: %+v", got)
	}
}

// An editor that opens starts Troth by itself if the user lets it: once, and
// not again after Troth was there, for then the user has quit it.
func TestProxyStartsTrothUnasked(t *testing.T) {
	dir := t.TempDir()
	for _, may := range []bool{false, true} {
		if err := LetEditorsStart(dir, may); err != nil {
			t.Fatal(err)
		}
		tr := newTroth(t)
		var starts atomic.Int32
		e, _ := startProxy(t, ProxyConfig{Dial: tr.dial, Retry: 10 * time.Millisecond, StartsUnasked: func() bool { return mayStart(dir) },
			Start: func() error {
				starts.Add(1)
				tr.up.Store(true)
				return nil
			}})
		e.call("initialize", initParams(true), nil)
		e.notify("initialized", map[string]any{})
		if !may {
			time.Sleep(100 * time.Millisecond)
			if starts.Load() != 0 {
				t.Error("started although the user does not let it")
			}
			continue
		}
		e.until("running", statusNote("running"))
		tr.stop()
		e.until("not-running", statusNote("not-running"))
		time.Sleep(100 * time.Millisecond)
		if got := starts.Load(); got != 1 {
			t.Errorf("started %d times, want once", got)
		}
	}
	if err := LetEditorsStart(dir, false); err != nil || mayStart(dir) {
		t.Errorf("taken back: %v", err)
	}
}
