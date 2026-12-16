package testkit

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// fakeDocker records every docker command and answers from a script.
type fakeDocker struct {
	calls   [][]string
	answers map[string]string // first argument -> output
}

func installFakeDocker(t *testing.T) *fakeDocker {
	fake := &fakeDocker{answers: map[string]string{}}
	previous := runDocker
	runDocker = func(_ context.Context, args ...string) (string, error) {
		fake.calls = append(fake.calls, args)
		return fake.answers[args[0]], nil
	}
	t.Cleanup(func() { runDocker = previous })
	return fake
}

func (f *fakeDocker) commands() []string {
	var out []string
	for _, call := range f.calls {
		out = append(out, strings.Join(call, " "))
	}
	return out
}

// A handle this run did not create is refused before docker is called, even
// when it names a real container.
func TestForgedHandleRefused(t *testing.T) {
	fake := installFakeDocker(t)
	ctx := context.Background()
	forged := &Container{Name: "production", id: "production"}

	attempts := map[string]error{
		"Remove":     forged.Remove(ctx),
		"Stop":       forged.Stop(ctx),
		"StartAgain": forged.StartAgain(ctx),
		"Restart":    forged.Restart(ctx),
		"Pause":      forged.Pause(ctx),
		"Unpause":    forged.Unpause(ctx),
		"CopyIn":     forged.CopyIn(ctx, "a", "/b"),
	}
	_, attempts["Exec"] = forged.Exec(ctx, "ls")
	_, attempts["Replace"] = Replace(ctx, forged, StartOptions{})

	for method, err := range attempts {
		if err == nil {
			t.Errorf("%s accepted a forged handle", method)
		}
	}
	if len(fake.calls) != 0 {
		t.Fatalf("docker was called: %v", fake.commands())
	}
}

// Methods act on the id captured at creation, not on the editable name.
func TestMethodsUseCreatedID(t *testing.T) {
	fake := installFakeDocker(t)
	fake.answers["create"] = "abc123\n"
	container, err := Start(context.Background(), StartOptions{Tag: "unit", Port: 1})
	if err != nil {
		t.Fatal(err)
	}
	container.Name = "someone-else"

	if err := container.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := container.Remove(context.Background()); err != nil {
		t.Fatal(err)
	}

	commands := strings.Join(fake.commands(), "\n")
	for _, want := range []string{"--label " + RunLabelKey + "=" + RunID, "start abc123", "stop -t 5 abc123", "rm -f -v abc123"} {
		if !strings.Contains(commands, want) {
			t.Errorf("missing %q in:\n%s", want, commands)
		}
	}
	if strings.Contains(commands, "someone-else") {
		t.Errorf("a command used the edited name:\n%s", commands)
	}
	if err := container.Stop(context.Background()); err == nil {
		t.Error("a removed container's handle was still accepted")
	}
}

func listing(lines ...string) string { return strings.Join(lines, "\n") }

func psLine(id, name, run string, age time.Duration) string {
	return fmt.Sprintf("%s\t%s\t%s\t%s", id, name, run, time.Now().Add(-age).UTC().Format("2006-01-02 15:04:05 -0700 MST"))
}

// RemoveRun removes only this run's containers; another run started at the
// same time keeps its own.
func TestRemoveRunLeavesOtherRuns(t *testing.T) {
	fake := installFakeDocker(t)
	fake.answers["ps"] = listing(
		psLine("mine1", "troth-test-2022-a", RunID, time.Minute),
		psLine("other1", "troth-test-2022-b", "otherrun", time.Minute),
		psLine("user1", "users-db", RunID, time.Minute),
	)

	removed, err := RemoveRun(context.Background())

	if err != nil || strings.Join(removed, ",") != "troth-test-2022-a" {
		t.Fatalf("removed %v (%v)", removed, err)
	}
	for _, command := range fake.commands() {
		if strings.HasPrefix(command, "rm") && !strings.Contains(command, "mine1") {
			t.Errorf("removed something else: %s", command)
		}
	}
}

// RemoveStale removes other runs' containers only once they are older than
// the limit, and never this run's.
func TestRemoveStaleOnlyOld(t *testing.T) {
	fake := installFakeDocker(t)
	fake.answers["ps"] = listing(
		psLine("mine", "troth-test-mine", RunID, 10*time.Hour),
		psLine("crashed", "troth-test-crashed", "oldrun", StaleAfter+time.Hour),
		psLine("running", "troth-test-running", "liverun", 10*time.Minute),
	)

	removed, err := RemoveStale(context.Background(), StaleAfter)

	if err != nil || strings.Join(removed, ",") != "troth-test-crashed" {
		t.Fatalf("removed %v (%v)", removed, err)
	}
}

// Container ports stay out of the range used for outgoing connections.
func TestFreePortRange(t *testing.T) {
	for i := 0; i < 20; i++ {
		port, err := FreePort()
		if err != nil || port < lowestPort || port >= highestPort {
			t.Fatalf("port %d (%v)", port, err)
		}
	}
}
