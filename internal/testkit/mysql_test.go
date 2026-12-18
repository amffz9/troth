package testkit

import (
	"context"
	"strings"
	"testing"
)

// A MySQL or MariaDB container is labelled with this run, published on
// 127.0.0.1 only, gets a root password of its own and nothing of SQL
// Server's environment.
func TestStartMySQLArguments(t *testing.T) {
	for _, c := range []struct{ image, variable string }{
		{ImageMySQL84, "MYSQL_ROOT_PASSWORD="},
		{ImageMariaDB11, "MARIADB_ROOT_PASSWORD="},
	} {
		fake := installFakeDocker(t)
		fake.answers["create"] = "id-" + c.image + "\n"
		container, err := StartMySQL(context.Background(), MySQLOptions{Image: c.image, Tag: "unit", Port: 23306, ServerArgs: []string{"--skip-ssl"}})
		if err != nil {
			t.Fatal(err)
		}
		create := strings.Join(fake.calls[0], " ")
		for _, want := range []string{
			"--label " + Label, "--label " + RunLabelKey + "=" + RunID, "-p 127.0.0.1:23306:3306",
			c.variable + container.Password, c.image + " --skip-ssl",
		} {
			if !strings.Contains(create, want) {
				t.Errorf("%s: %q missing from %q", c.image, want, create)
			}
		}
		if strings.Contains(create, "ACCEPT_EULA") || strings.Contains(create, "MSSQL") {
			t.Errorf("%s: SQL Server settings in %q", c.image, create)
		}
		if !strings.HasPrefix(container.Name, NamePrefix+"unit-") || container.Password == "" {
			t.Errorf("%s: container %+v", c.image, container)
		}
		if commands := fake.commands(); commands[len(commands)-1] != "start id-"+c.image {
			t.Errorf("%s: not started by its id: %v", c.image, commands)
		}
		if err := container.Remove(context.Background()); err != nil {
			t.Errorf("%s: remove: %v", c.image, err)
		}
	}
}

// The oracle's configuration trusts the test container's certificate but
// keeps the driver's other defaults.
func TestMySQLAdminConfig(t *testing.T) {
	config := MySQLAdminConfig("127.0.0.1:1", "root", "pw", "")
	if config.TLS == nil || !config.MultiStatements || config.AllowCleartextPasswords || config.AllowAllFiles {
		t.Errorf("unexpected oracle configuration %+v", config)
	}
}
