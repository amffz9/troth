package testkit

import (
	"context"
	"crypto/tls"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	mysqldrv "github.com/go-sql-driver/mysql"
)

// MySQL and MariaDB test containers. They are created, labelled and removed
// exactly like the SQL Server ones in docker.go (same name prefix, labels,
// run id and 127.0.0.1 binding), and every method of Container works on
// them. Only the image, its environment and the oracle connection differ.

const (
	ImageMySQL84   = "mysql:8.4"
	ImageMariaDB11 = "mariadb:11"
)

// IsMariaDB reports whether an image is MariaDB's rather than MySQL's.
func IsMariaDB(image string) bool { return strings.HasPrefix(image, "mariadb") }

// MySQLOptions configure a MySQL or MariaDB container.
type MySQLOptions struct {
	Image string // ImageMySQL84 when empty
	Tag   string // part of the name, for people reading `docker ps`
	// Files are copied in before the server starts: container path -> content.
	Files map[string][]byte
	// ServerArgs are passed to the server after the image name, such as
	// --skip-ssl.
	ServerArgs []string
	Port       int    // 0 picks a free port
	Password   string // root's; empty makes a random one
}

// StartMySQL creates and starts a MySQL or MariaDB container labelled with
// this run's id, publishing port 3306 on 127.0.0.1 only. It does not wait
// for the engine; call WaitMySQLReady.
func StartMySQL(ctx context.Context, options MySQLOptions) (*Container, error) {
	if options.Image == "" {
		options.Image = ImageMySQL84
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
	passwordVariable := "MYSQL_ROOT_PASSWORD="
	if IsMariaDB(options.Image) {
		passwordVariable = "MARIADB_ROOT_PASSWORD="
	}
	args := []string{"create", "--name", container.Name, "--label", Label, "--label", RunLabelKey + "=" + RunID,
		"-e", passwordVariable + container.Password,
		"-p", "127.0.0.1:" + strconv.Itoa(port) + ":3306", options.Image}
	args = append(args, options.ServerArgs...)
	id, err := runDocker(ctx, args...)
	if err != nil {
		return nil, err
	}
	container.id = strings.TrimSpace(id)
	rememberCreated(container.id)
	if err := container.copyFiles(ctx, options.Files); err != nil {
		container.Remove(context.Background())
		return nil, err
	}
	if _, err := runDocker(ctx, "start", container.id); err != nil {
		container.Remove(context.Background())
		return nil, err
	}
	return container, nil
}

// MySQLAdminConfig is the oracle's driver configuration: root, any
// certificate, several statements per call. It is used only against test
// containers.
func MySQLAdminConfig(addr, user, password, database string) *mysqldrv.Config {
	config := mysqldrv.NewConfig()
	config.Net = "tcp"
	config.Addr = addr
	config.User = user
	config.Passwd = password
	config.DBName = database
	config.TLS = &tls.Config{InsecureSkipVerify: true} // a test container's own certificate
	config.AllowFallbackToPlaintext = true
	config.MultiStatements = true
	config.Timeout = 5 * time.Second
	config.Logger = quietLogger{} // the driver logs every refused try while a server starts
	return config
}

type quietLogger struct{}

func (quietLogger) Print(...any) {}

// MySQLAdmin opens the root oracle connection to a MySQL or MariaDB container.
// An empty database logs in without one.
func (c *Container) MySQLAdmin(database string) (*sql.DB, error) {
	connector, err := mysqldrv.NewConnector(MySQLAdminConfig(c.Addr(), "root", c.Password, database))
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(connector), nil
}

// MySQLAs opens a connection as another account, for tests of restricted
// logins.
func (c *Container) MySQLAs(user, password, database string) (*sql.DB, error) {
	connector, err := mysqldrv.NewConnector(MySQLAdminConfig(c.Addr(), user, password, database))
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(connector), nil
}

// WaitMySQLReady waits until root can log in over TCP and run a statement.
// The images first start a server without networking to initialise the data
// directory, so a refused connection only means "not yet".
func (c *Container) WaitMySQLReady(ctx context.Context, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	pool, err := c.MySQLAdmin("")
	if err != nil {
		return err
	}
	defer pool.Close()
	var last error
	for {
		queryCtx, cancelQuery := context.WithTimeout(ctx, 5*time.Second)
		var one int
		last = pool.QueryRowContext(queryCtx, "SELECT 1").Scan(&one)
		cancelQuery()
		if last == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("container %s not ready: %v", c.Name, last)
		case <-time.After(500 * time.Millisecond):
		}
	}
}
