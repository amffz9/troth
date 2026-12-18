package testkit

import (
	"context"
	"strings"
	"testing"
)

// A PostgreSQL container is labelled with this run, published on 127.0.0.1
// only, and given its generated password; it is then started by its id.
func TestStartPostgresLabelsAndBinding(t *testing.T) {
	fake := installFakeDocker(t)
	fake.answers["create"] = "pgid"
	container, err := StartPostgres(context.Background(), PostgresOptions{Image: ImagePostgres13, Tag: "pg13", Port: 25432})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { forgetCreated("pgid") })
	commands := fake.commands()
	if len(commands) != 2 {
		t.Fatalf("commands %q", commands)
	}
	create := commands[0]
	for _, want := range []string{"--label " + Label, "--label " + RunLabelKey + "=" + RunID, "-e POSTGRES_PASSWORD=" + container.Password,
		"-p 127.0.0.1:25432:5432", ImagePostgres13, "--name " + NamePrefix + "pg13-"} {
		if !strings.Contains(create, want) {
			t.Errorf("create lacks %q: %s", want, create)
		}
	}
	if commands[1] != "start pgid" {
		t.Errorf("start command %q", commands[1])
	}
	if container.Password == "" || container.Image != ImagePostgres13 || container.Port != 25432 {
		t.Errorf("container %+v", container)
	}
}

// With a certificate the files are copied in before the start, and the
// server is told to use them.
func TestStartPostgresWithTLS(t *testing.T) {
	fake := installFakeDocker(t)
	fake.answers["create"] = "pgtls"
	ca, err := NewCA()
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := ca.Issue("db.test", []string{"db.test"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := StartPostgres(context.Background(), PostgresOptions{TLS: leaf, ServerArgs: []string{"-c", "max_connections=50"}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { forgetCreated("pgtls") })
	commands := fake.commands()
	if len(commands) != 4 {
		t.Fatalf("commands %q", commands)
	}
	if !strings.Contains(commands[0], ImagePostgres17+" sh -c install") || !strings.Contains(commands[0], "-c ssl=on") ||
		!strings.Contains(commands[0], "'max_connections=50'") {
		t.Errorf("create %s", commands[0])
	}
	copied := commands[1] + "\n" + commands[2]
	if !strings.Contains(copied, "pgtls:"+postgresCertFile) || !strings.Contains(copied, "pgtls:"+postgresKeyFile) {
		t.Errorf("copies %s", copied)
	}
	if commands[3] != "start pgtls" {
		t.Errorf("start command %q", commands[3])
	}
}

// The oracle of a handle this run did not create is refused.
func TestPostgresAdminRefusesForgedHandle(t *testing.T) {
	forged := &Container{Name: "production", id: "production", Port: 5432}
	if _, err := forged.PostgresAdmin(context.Background(), ""); err == nil {
		t.Fatal("a forged handle was given an oracle connection")
	}
}

func TestShellQuoted(t *testing.T) {
	if got := shellQuoted("it's"); got != `'it'\''s'` {
		t.Errorf("got %s", got)
	}
}
