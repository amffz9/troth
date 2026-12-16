package testkit

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "github.com/microsoft/go-mssqldb" // registers "sqlserver" for the admin oracle
)

const (
	// Label marks every container this package creates.
	Label = "troth.test=1"
	// RunLabelKey carries the id of the test process that created a
	// container, so that one run never removes another run's containers.
	RunLabelKey = "troth.test.run"
	NamePrefix  = "troth-test-"

	// StaleAfter is the age past which a labelled container left by another
	// run counts as left over from a run that crashed. A full live run takes
	// well under an hour.
	StaleAfter = 3 * time.Hour

	Image2022 = "mcr.microsoft.com/mssql/server:2022-latest"
	Image2019 = "mcr.microsoft.com/mssql/server:2019-latest"
)

// RunID identifies this test process. Every container it starts carries it.
var RunID = randomTag() + randomTag()

// LiveEnabled reports whether live tests may use Docker.
func LiveEnabled() bool { return os.Getenv("TROTH_LIVE") == "1" }

// Container is one SQL Server test container started by this run.
type Container struct {
	Name     string // for people reading `docker ps`; methods use the id
	Image    string
	Port     int
	Password string // sa password, generated

	id string // docker's id, captured at creation
}

// Addr is the host:port the container publishes on 127.0.0.1.
func (c *Container) Addr() string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(c.Port)) }

// createdByThisRun holds the ids of containers this process created. A
// method refuses any handle whose id is not here, so a hand-made or altered
// Container can never reach someone else's container.
var createdByThisRun = struct {
	sync.Mutex
	ids map[string]bool
}{ids: map[string]bool{}}

func rememberCreated(id string) {
	createdByThisRun.Lock()
	defer createdByThisRun.Unlock()
	createdByThisRun.ids[id] = true
}

func forgetCreated(id string) {
	createdByThisRun.Lock()
	defer createdByThisRun.Unlock()
	delete(createdByThisRun.ids, id)
}

// target returns the container's id, or an error when this run did not
// create it.
func (c *Container) target() (string, error) {
	createdByThisRun.Lock()
	defer createdByThisRun.Unlock()
	if c == nil || c.id == "" || !createdByThisRun.ids[c.id] {
		return "", fmt.Errorf("refused: this container handle was not created by this test run")
	}
	return c.id, nil
}

// runDocker runs the docker command line. Unit tests replace it.
var runDocker = docker

func docker(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if err != nil {
		// Never echo the arguments: they can hold a password.
		return out.String(), fmt.Errorf("docker %s: %v: %s", args[0], err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// Host ports for containers come from this range, below the ones Windows,
// Linux and macOS use for outgoing connections. A port from that upper range
// can collide with a connection some other program, or the test itself, has
// just closed ("only one usage of each socket address").
const (
	lowestPort  = 20000
	highestPort = 32000
)

// FreePort returns a 127.0.0.1 port in that range that nothing listens on.
func FreePort() (int, error) {
	var last error
	for attempt := 0; attempt < 50; attempt++ {
		offset, err := rand.Int(rand.Reader, big.NewInt(highestPort-lowestPort))
		if err != nil {
			return 0, err
		}
		port := lowestPort + int(offset.Int64())
		listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			last = err // in use, or reserved by the system
			continue
		}
		return port, listener.Close()
	}
	return 0, fmt.Errorf("no free port between %d and %d: %w", lowestPort, highestPort, last)
}

// Password generates a password that meets SQL Server's complexity rules.
func Password() string {
	const (
		upper = "ABCDEFGHJKLMNPQRSTUVWXYZ"
		lower = "abcdefghijkmnopqrstuvwxyz"
		digit = "23456789"
		sym   = "!#%*+-=_."
	)
	all := upper + lower + digit + sym
	pick := func(set string) byte {
		index, _ := rand.Int(rand.Reader, big.NewInt(int64(len(set))))
		return set[index.Int64()]
	}
	password := []byte{pick(upper), pick(lower), pick(digit), pick(sym)}
	for len(password) < 24 {
		password = append(password, pick(all))
	}
	return string(password)
}

func randomTag() string {
	suffix, _ := rand.Int(rand.Reader, big.NewInt(1<<40))
	return strconv.FormatInt(suffix.Int64(), 36)
}

// StartOptions configure a container.
type StartOptions struct {
	Image string
	Tag   string            // part of the name, for people reading `docker ps`
	Files map[string][]byte // container path -> content, copied in before start
	Env   []string
	Port  int // 0 picks a free port
	// Password is sa's; empty makes a random one. Give two servers the same
	// one when a stored login must work on both (rows F4, M3).
	Password string
}

// Start creates and starts a container labelled with this run's id. It does
// not wait for the engine; call WaitReady.
func Start(ctx context.Context, options StartOptions) (*Container, error) {
	if options.Image == "" {
		options.Image = Image2022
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
		"-e", "ACCEPT_EULA=Y", "-e", "MSSQL_SA_PASSWORD=" + container.Password, "-e", "MSSQL_PID=Developer",
		"-p", "127.0.0.1:" + strconv.Itoa(port) + ":1433"}
	for _, variable := range options.Env {
		args = append(args, "-e", variable)
	}
	args = append(args, options.Image)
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

func (c *Container) copyFiles(ctx context.Context, files map[string][]byte) error {
	if len(files) == 0 {
		return nil
	}
	dir, err := os.MkdirTemp("", "troth-test-files-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	for destination, content := range files {
		source := dir + string(os.PathSeparator) + strings.ReplaceAll(strings.Trim(destination, "/"), "/", "_")
		if err := os.WriteFile(source, content, 0o644); err != nil {
			return err
		}
		if err := c.CopyIn(ctx, source, destination); err != nil {
			return err
		}
	}
	return nil
}

// Replace removes old and starts a new server published on the same host
// port, so that a client sees a different server behind an unchanged
// address (rows F4, M3). options.Port is ignored.
func Replace(ctx context.Context, old *Container, options StartOptions) (*Container, error) {
	if _, err := old.target(); err != nil {
		return nil, err
	}
	if err := old.Remove(ctx); err != nil {
		return nil, err
	}
	options.Port = old.Port
	return Start(ctx, options)
}

// run applies one docker command to this container, refusing a handle that
// this run did not create.
func (c *Container) run(ctx context.Context, command ...string) (string, error) {
	id, err := c.target()
	if err != nil {
		return "", err
	}
	args := make([]string, 0, len(command)+1)
	for _, part := range command {
		args = append(args, strings.ReplaceAll(part, "{id}", id))
	}
	return runDocker(ctx, args...)
}

// CopyIn copies a host file into the container.
func (c *Container) CopyIn(ctx context.Context, source, destination string) error {
	_, err := c.run(ctx, "cp", source, "{id}:"+destination)
	return err
}

func (c *Container) Stop(ctx context.Context) error {
	_, err := c.run(ctx, "stop", "-t", "5", "{id}")
	return err
}

func (c *Container) StartAgain(ctx context.Context) error {
	_, err := c.run(ctx, "start", "{id}")
	return err
}

// Restart stops and starts the same container; its data survives (row F5).
func (c *Container) Restart(ctx context.Context) error {
	_, err := c.run(ctx, "restart", "-t", "5", "{id}")
	return err
}

func (c *Container) Pause(ctx context.Context) error {
	_, err := c.run(ctx, "pause", "{id}")
	return err
}

func (c *Container) Unpause(ctx context.Context) error {
	_, err := c.run(ctx, "unpause", "{id}")
	return err
}

// Remove deletes the container and its anonymous volumes.
func (c *Container) Remove(ctx context.Context) error {
	id, err := c.target()
	if err != nil {
		return err
	}
	if _, err := runDocker(ctx, "rm", "-f", "-v", id); err != nil {
		return err
	}
	forgetCreated(id)
	return nil
}

// Exec runs a command inside the container.
func (c *Container) Exec(ctx context.Context, args ...string) (string, error) {
	return c.run(ctx, append([]string{"exec", "{id}"}, args...)...)
}

// listedContainer is one line of `docker ps` for labelled containers.
type listedContainer struct {
	id, name, run string
	created       time.Time
}

const listFormat = `{{.ID}}\t{{.Names}}\t{{.Label "` + RunLabelKey + `"}}\t{{.CreatedAt}}`

// listLabelled lists every container with the troth test label and name
// prefix. Docker prints CreatedAt as "2006-01-02 15:04:05 -0700 MST".
func listLabelled(ctx context.Context) ([]listedContainer, error) {
	out, err := runDocker(ctx, "ps", "-a", "--filter", "label="+Label, "--format", listFormat)
	if err != nil {
		return nil, err
	}
	var listed []listedContainer
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Split(strings.TrimSpace(line), "\t")
		if len(fields) != 4 || !strings.HasPrefix(fields[1], NamePrefix) {
			continue
		}
		created, err := time.Parse("2006-01-02 15:04:05 -0700 MST", fields[3])
		if err != nil {
			continue // an unreadable date is never treated as old
		}
		listed = append(listed, listedContainer{id: fields[0], name: fields[1], run: fields[2], created: created})
	}
	return listed, nil
}

// RemoveRun removes every container this run created and returns their
// names. Containers of other runs are never touched.
func RemoveRun(ctx context.Context) ([]string, error) {
	listed, err := listLabelled(ctx)
	if err != nil {
		return nil, err
	}
	var removed []string
	for _, container := range listed {
		if container.run != RunID {
			continue
		}
		if _, err := runDocker(ctx, "rm", "-f", "-v", container.id); err != nil {
			return removed, err
		}
		forgetCreated(container.id)
		removed = append(removed, container.name)
	}
	return removed, nil
}

// RemoveStale removes labelled containers of other runs created more than
// olderThan ago: leftovers of runs that crashed. Call it explicitly, with
// StaleAfter unless a test needs otherwise; it never removes a container of
// this run or a younger one.
func RemoveStale(ctx context.Context, olderThan time.Duration) ([]string, error) {
	listed, err := listLabelled(ctx)
	if err != nil {
		return nil, err
	}
	var removed []string
	for _, container := range listed {
		if container.run == RunID || time.Since(container.created) < olderThan {
			continue
		}
		if _, err := runDocker(ctx, "rm", "-f", "-v", container.id); err != nil {
			return removed, err
		}
		removed = append(removed, container.name)
	}
	return removed, nil
}

// ListRun returns the names of this run's containers still present.
func ListRun(ctx context.Context) ([]string, error) {
	listed, err := listLabelled(ctx)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, container := range listed {
		if container.run == RunID {
			names = append(names, container.name)
		}
	}
	return names, nil
}

// AdminDSN is a connection URL for the oracle. It trusts the container's
// self-signed certificate; it is used only against test containers.
func AdminDSN(addr, user, password, database string) string {
	address := url.URL{Scheme: "sqlserver", User: url.UserPassword(user, password), Host: addr}
	settings := url.Values{}
	settings.Set("database", database)
	settings.Set("encrypt", "true")
	settings.Set("trustservercertificate", "true")
	settings.Set("app name", "troth-test-oracle")
	settings.Set("dial timeout", "5")
	address.RawQuery = settings.Encode()
	return address.String()
}

// Admin opens the sa oracle connection to a database in the container.
func (c *Container) Admin(database string) (*sql.DB, error) {
	return sql.Open("sqlserver", AdminDSN(c.Addr(), "sa", c.Password, database))
}

// WaitReady waits until sa can log in and run a statement.
func (c *Container) WaitReady(ctx context.Context, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	pool, err := c.Admin("master")
	if err != nil {
		return err
	}
	defer pool.Close()
	var last error
	for {
		qctx, cancelQuery := context.WithTimeout(ctx, 5*time.Second)
		var one int
		last = pool.QueryRowContext(qctx, "SELECT 1").Scan(&one)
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
