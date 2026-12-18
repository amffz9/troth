package endtoend

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"troth/internal/adapter/engines"
	"troth/internal/adapter/mssql"
	"troth/internal/adapter/mysql"
	"troth/internal/adapter/postgres"
	"troth/internal/adapter/sqlite"
	"troth/internal/api"
	"troth/internal/config"
	"troth/internal/core"
	"troth/internal/model"
)

// memoryCredentials stands in for the system credential store, so these tests
// never touch the real one. Like the real one, it outlives a restart of the tool.
type memoryCredentials struct {
	mu        sync.Mutex
	passwords map[model.ProfileID]string
}

func (c *memoryCredentials) Get(id model.ProfileID) (string, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	password, found := c.passwords[id]
	return password, found, nil
}

func (c *memoryCredentials) Set(id model.ProfileID, password string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.passwords[id] = password
	return nil
}

func (c *memoryCredentials) Delete(id model.ProfileID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.passwords, id)
	return nil
}

// tool is one running copy of Troth without its window, plus the folder and
// the credentials that outlive it.
type tool struct {
	t           *testing.T
	core        *core.Core
	configDir   string
	credentials *memoryCredentials
}

func startTool(t *testing.T) *tool {
	t.Helper()
	troth := &tool{t: t, configDir: t.TempDir(), credentials: &memoryCredentials{passwords: map[model.ProfileID]string{}}}
	troth.open()
	t.Cleanup(func() { troth.core.Close() })
	return troth
}

func (troth *tool) open() {
	troth.t.Helper()
	store, err := config.Open(troth.configDir)
	if err != nil {
		troth.t.Fatal(err)
	}
	// Every engine, as the program has them (cmd/troth/core.go).
	adapter := engines.New(map[string]model.Adapter{
		model.EngineSQLServer: mssql.New(mssql.Options{}),
		model.EnginePostgres:  postgres.New(postgres.Options{}),
		model.EngineMySQL:     mysql.New(mysql.Options{}),
		model.EngineSQLite:    sqlite.New(sqlite.Options{}),
	})
	troth.core, err = core.New(adapter, troth.credentials, store, core.SystemClock, core.Limits{})
	if err != nil {
		troth.t.Fatal(err)
	}
}

func (troth *tool) close() {
	troth.t.Helper()
	if err := troth.core.Close(); err != nil {
		troth.t.Fatalf("close: %v", err)
	}
}

// restart closes the tool and opens it again on the same files.
func (troth *tool) restart() {
	troth.t.Helper()
	troth.close()
	troth.open()
}

// testContext is long enough for any call: the limits under test are the core's own.
func testContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// addConnection saves a connection to 127.0.0.1:port and returns its id.
func (troth *tool) addConnection(label string, port int, user, password string) model.ProfileID {
	troth.t.Helper()
	view, err := troth.core.SaveConnection(testContext(troth.t), api.ProfileInput{
		Profile: model.Profile{
			Label: label, Colour: "teal", Glyph: label, Engine: "sqlserver",
			Host: "127.0.0.1", Port: port, AllowChanges: true, TLSPolicy: model.TLSPinFirstUse, User: user,
		},
		Password: password, SavePassword: true,
	})
	if err != nil {
		troth.t.Fatalf("save %s: %v", label, err)
	}
	return view.Profile.ID
}

// connect fails the test unless the server answered, and returns when every
// database was checked and its names were read.
func (troth *tool) connect(profile model.ProfileID) api.ConnectionView {
	troth.t.Helper()
	view, err := troth.core.Connect(testContext(troth.t), profile, "")
	if err != nil {
		troth.t.Fatalf("connect: %v", err)
	}
	if view.Transport != api.Connected {
		troth.t.Fatalf("connect: transport %s (%s)", view.Transport, view.Message)
	}
	return troth.waitOpened(profile)
}

// waitOpened waits until no database is being checked or read for the first time.
func (troth *tool) waitOpened(profile model.ProfileID) api.ConnectionView {
	troth.t.Helper()
	for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(20 * time.Millisecond) {
		connection := troth.connection(profile)
		waiting := false
		for _, database := range connection.Databases {
			waiting = waiting || database.Opening
		}
		if !waiting {
			return connection
		}
		if time.Now().After(deadline) {
			troth.t.Fatalf("the databases are still being opened: %+v", connection.Databases)
		}
	}
}

func (troth *tool) connection(profile model.ProfileID) api.ConnectionView {
	troth.t.Helper()
	for _, connection := range troth.core.Connections(testContext(troth.t)) {
		if connection.Profile.ID == profile {
			return connection
		}
	}
	troth.t.Fatalf("no connection %s", profile)
	return api.ConnectionView{}
}

// reconnect connects to a server that was restarted or replaced. SQL Server
// made a new certificate when it started, so the first attempt must be refused
// until the certificate is accepted, as the user would.
func (troth *tool) reconnect(profile model.ProfileID) api.ConnectionView {
	troth.t.Helper()
	ctx := testContext(troth.t)
	refused, err := troth.core.Connect(ctx, profile, "")
	if err != nil {
		troth.t.Fatalf("reconnect: %v", err)
	}
	if refused.Transport != api.CertificateRefused || refused.CertificateChange == nil {
		troth.t.Fatalf("a new certificate was not reported: %s (%s)", refused.Transport, refused.Message)
	}
	if _, err := troth.core.AcceptCertificate(ctx, profile, refused.CertificateChange.Presented); err != nil {
		troth.t.Fatalf("accept the certificate: %v", err)
	}
	return troth.connect(profile)
}

func (troth *tool) refresh(profile model.ProfileID) api.ConnectionView {
	troth.t.Helper()
	if _, err := troth.core.RefreshServer(testContext(troth.t), profile); err != nil {
		troth.t.Fatalf("refresh server: %v", err)
	}
	return troth.waitOpened(profile)
}

// accept accepts the databases that now answer under these names, in one action.
func (troth *tool) accept(profile model.ProfileID, names ...string) {
	troth.t.Helper()
	var items []api.AcceptItem
	for _, name := range names {
		database := troth.database(profile, name)
		if database.Difference == nil {
			troth.t.Fatalf("%s cannot be accepted: identity %s", name, database.Identity)
		}
		items = append(items, api.AcceptItem{ID: database.ID, Token: database.Difference.Token})
	}
	if _, err := troth.core.AcceptDatabases(testContext(troth.t), profile, items); err != nil {
		troth.t.Fatalf("accept: %v", err)
	}
	troth.waitOpened(profile)
}

// database returns the one database shown with this name.
func (troth *tool) database(profile model.ProfileID, name string) api.DatabaseView {
	troth.t.Helper()
	var found []api.DatabaseView
	for _, database := range troth.connection(profile).Databases {
		if database.Name == name {
			found = append(found, database)
		}
	}
	if len(found) != 1 {
		troth.t.Fatalf("%d databases named %s, want 1: %+v", len(found), name, found)
	}
	return found[0]
}

// readNames loads names and fails the test unless they were read cleanly.
func (troth *tool) readNames(profile model.ProfileID, database string) api.NamesView {
	troth.t.Helper()
	view, err := troth.core.LoadNames(testContext(troth.t), profile, troth.database(profile, database).ID)
	if err != nil {
		troth.t.Fatalf("names of %s: %v", database, err)
	}
	names := view.Database.Names
	if names.State != api.UnitRead || view.History {
		troth.t.Fatalf("names of %s: state %s, history %v, error %q, read %+v", database, names.State, view.History, names.Error, view.Database.Read)
	}
	return view
}

// readObject opens an object and fails the test unless it was read cleanly.
func (troth *tool) readObject(profile model.ProfileID, names api.NamesView, qualified string) api.ObjectView {
	troth.t.Helper()
	view, err := troth.core.OpenObject(testContext(troth.t), profile, objectIn(troth.t, names, qualified).Object.Key)
	if err != nil {
		troth.t.Fatalf("open %s: %v", qualified, err)
	}
	if view.Unit.State != api.UnitRead || view.Detail == nil {
		troth.t.Fatalf("open %s: state %s, error %q", qualified, view.Unit.State, view.Unit.Error)
	}
	return view
}

// requireNotShown fails the test if anything of the database is shown as
// current. key names an object opened before; nil when there was none.
func (troth *tool) requireNotShown(profile model.ProfileID, name string, key *model.ObjectKey) {
	troth.t.Helper()
	ctx := testContext(troth.t)
	database := troth.database(profile, name)
	if database.Show.Allow || database.Read.Allow {
		troth.t.Errorf("%s: show %+v, read %+v; want both refused", name, database.Show, database.Read)
	}
	if database.Show.Reason == "" {
		troth.t.Errorf("%s: refused without a reason", name)
	}
	if names, err := troth.core.Names(ctx, profile, database.ID); err == nil && len(names.Objects) > 0 && !names.History {
		troth.t.Errorf("%s: %d objects are shown without the history label", name, len(names.Objects))
	}
	if key == nil {
		return
	}
	if object, err := troth.core.Object(ctx, profile, *key); err == nil && object.Detail != nil && !object.History {
		troth.t.Errorf("%s: an object is shown without the history label", name)
	}
}

// fileText returns one of the tool's own files.
func (troth *tool) fileText(name string) string {
	troth.t.Helper()
	content, err := os.ReadFile(filepath.Join(troth.configDir, name))
	if err != nil {
		troth.t.Fatal(err)
	}
	return string(content)
}

// objectIn finds the one object listed as schema.name.
func objectIn(t *testing.T, names api.NamesView, qualified string) api.ObjectRow {
	t.Helper()
	var found []api.ObjectRow
	for _, row := range names.Objects {
		if row.Object.Schema+"."+row.Object.Name == qualified {
			found = append(found, row)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d objects named %s, want 1", len(found), qualified)
	}
	return found[0]
}

// columns gives a table's columns as "Id int, Total money".
func columns(view api.ObjectView) string {
	var list []string
	for _, column := range view.Detail.Columns {
		list = append(list, column.Name+" "+column.Type)
	}
	return strings.Join(list, ", ")
}
