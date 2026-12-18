package testkit

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// PostgreSQL test containers. They are created, labelled and removed exactly
// like the SQL Server ones in docker.go (same name prefix, labels, run id and
// 127.0.0.1 binding), and every method of Container works on them. Only the
// image, its environment and the oracle connection differ.

const (
	ImagePostgres17 = "postgres:17"
	ImagePostgres13 = "postgres:13"
)

// PostgresOptions configure a PostgreSQL container.
type PostgresOptions struct {
	Image string // ImagePostgres17 when empty
	Tag   string // part of the name, for people reading `docker ps`
	// TLS, when set, is the server's certificate; the server then offers TLS.
	// Without it the server has none (the image's default).
	TLS *Leaf
	// ServerArgs are passed to the server, such as "-c", "max_connections=200".
	ServerArgs []string
	Port       int    // 0 picks a free port
	Password   string // the postgres superuser's; empty makes a random one
}

// The image starts as root and runs the server as the user postgres, which
// accepts a key file only when that user owns it and nobody else may read it.
// Files copied in belong to root, so the key and certificate are installed
// with the right owner before the image's own entry point starts. They are
// copied into /tmp, because docker cp makes no directory in a container that
// has not started.
const (
	postgresCertFile = "/tmp/troth-tls.crt"
	postgresKeyFile  = "/tmp/troth-tls.key"
	postgresTLSSetup = "install -m 600 -o postgres -g postgres " + postgresKeyFile + " /tmp/server.key && " +
		"install -m 644 -o postgres -g postgres " + postgresCertFile + " /tmp/server.crt && exec docker-entrypoint.sh postgres " +
		"-c ssl=on -c ssl_cert_file=/tmp/server.crt -c ssl_key_file=/tmp/server.key"
)

// StartPostgres creates and starts a PostgreSQL container labelled with this
// run's id, publishing port 5432 on 127.0.0.1 only. It does not wait for the
// engine; call WaitPostgresReady.
func StartPostgres(ctx context.Context, options PostgresOptions) (*Container, error) {
	if options.Image == "" {
		options.Image = ImagePostgres17
	}
	port := options.Port
	if port == 0 {
		free, err := FreePort()
		if err != nil {
			return nil, err
		}
		port = free
	}
	password := options.Password
	if password == "" {
		password = Password()
	}
	container := &Container{
		Name:     NamePrefix + options.Tag + "-" + randomTag(),
		Image:    options.Image,
		Port:     port,
		Password: password,
	}
	args := []string{"create", "--name", container.Name, "--label", Label, "--label", RunLabelKey + "=" + RunID,
		"-e", "POSTGRES_PASSWORD=" + container.Password,
		"-p", "127.0.0.1:" + strconv.Itoa(port) + ":5432", options.Image}
	files := map[string][]byte{}
	if options.TLS != nil {
		files[postgresCertFile] = options.TLS.CertPEM
		files[postgresKeyFile] = options.TLS.KeyPEM
		command := postgresTLSSetup
		for _, arg := range options.ServerArgs {
			command += " " + shellQuoted(arg)
		}
		args = append(args, "sh", "-c", command)
	} else if len(options.ServerArgs) > 0 {
		args = append(args, append([]string{"postgres"}, options.ServerArgs...)...)
	}
	id, err := runDocker(ctx, args...)
	if err != nil {
		return nil, err
	}
	container.id = strings.TrimSpace(id)
	rememberCreated(container.id)
	if err := container.copyFiles(ctx, files); err != nil {
		container.Remove(context.Background())
		return nil, err
	}
	if _, err := runDocker(ctx, "start", container.id); err != nil {
		container.Remove(context.Background())
		return nil, err
	}
	return container, nil
}

// shellQuoted quotes one word for sh.
func shellQuoted(word string) string {
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

// PostgresAdminConfig is the oracle's driver configuration: a login without
// TLS, which the image's pg_hba.conf accepts from any address. It is used only
// against test containers.
func PostgresAdminConfig(addr, user, password, database string) (*pgx.ConnConfig, error) {
	host, port, found := strings.Cut(addr, ":")
	if !found {
		return nil, fmt.Errorf("address %q has no port", addr)
	}
	config, err := pgx.ParseConfig("host=" + host + " port=" + port + " sslmode=disable connect_timeout=5")
	if err != nil {
		return nil, err
	}
	config.User, config.Password, config.Database = user, password, database
	config.RuntimeParams = map[string]string{"application_name": "troth-test-oracle"}
	return config, nil
}

// PostgresAdmin opens the superuser oracle connection to a PostgreSQL
// container. An empty database means "postgres".
func (c *Container) PostgresAdmin(ctx context.Context, database string) (*pgx.Conn, error) {
	return c.PostgresAs(ctx, "postgres", c.Password, database)
}

// PostgresAs opens a connection as another role, for tests of restricted
// logins.
func (c *Container) PostgresAs(ctx context.Context, user, password, database string) (*pgx.Conn, error) {
	if _, err := c.target(); err != nil {
		return nil, err
	}
	if database == "" {
		database = "postgres"
	}
	config, err := PostgresAdminConfig(c.Addr(), user, password, database)
	if err != nil {
		return nil, err
	}
	return pgx.ConnectConfig(ctx, config)
}

// WaitPostgresReady waits until the superuser can log in over TCP and run a
// statement. The image first starts a server that listens on no TCP port to
// initialise the data directory, so a refused connection only means "not yet".
func (c *Container) WaitPostgresReady(ctx context.Context, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var last error
	for {
		attemptCtx, cancelAttempt := context.WithTimeout(ctx, 5*time.Second)
		conn, err := c.PostgresAdmin(attemptCtx, "")
		if err == nil {
			var one int
			err = conn.QueryRow(attemptCtx, "SELECT 1").Scan(&one)
			conn.Close(context.Background())
		}
		cancelAttempt()
		if err == nil {
			return nil
		}
		last = err
		select {
		case <-ctx.Done():
			return fmt.Errorf("container %s not ready: %v", c.Name, last)
		case <-time.After(500 * time.Millisecond):
		}
	}
}
