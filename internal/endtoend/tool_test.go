package endtoend

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"troth/internal/adapter/mssql"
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
	troth.core, err = core.New(mssql.New(mssql.Options{}), troth.credentials, store, core.SystemClock, core.Limits{})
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
			Host: "127.0.0.1", Port: port, TLSPolicy: model.TLSPinFirstUse, User: user,
		},
		Password: password, SavePassword: true,
	})
	if err != nil {
		troth.t.Fatalf("save %s: %v", label, err)
	}
	return view.Profile.ID
}

// connect fails the test unless the server answered.
func (troth *tool) connect(profile model.ProfileID) api.ConnectionView {
	troth.t.Helper()
	view, err := troth.core.Connect(testContext(troth.t), profile, "")
	if err != nil {
		troth.t.Fatalf("connect: %v", err)
	}
	if view.Transport != api.Connected {
		troth.t.Fatalf("connect: transport %s (%s)", view.Transport, view.Message)
	}
	return view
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
	view, err := troth.core.RefreshServer(testContext(troth.t), profile)
	if err != nil {
		troth.t.Fatalf("refresh server: %v", err)
	}
	return view
}

// approvalRows returns the approval panel's rows, keyed "group/database".
func (troth *tool) approvalRows(profile model.ProfileID) map[string]api.ApprovalRow {
	troth.t.Helper()
	view, err := troth.core.Approval(testContext(troth.t), profile)
	if err != nil {
		troth.t.Fatalf("approval: %v", err)
	}
	rows := map[string]api.ApprovalRow{}
	for _, row := range view.Rows {
		evidence := row.Observed
		if evidence == nil {
			evidence = row.Approved
		}
		rows[fmt.Sprintf("%s/%s", row.Group, evidence.Name)] = row
	}
	return rows
}

// approve approves the named databases as dev, in one action.
func (troth *tool) approve(profile model.ProfileID, names ...string) {
	troth.t.Helper()
	ctx := testContext(troth.t)
	view, err := troth.core.Approval(ctx, profile)
	if err != nil {
		troth.t.Fatalf("approval: %v", err)
	}
	var items []api.ApproveItem
	for _, name := range names {
		offered := false
		for _, row := range view.Rows {
			if row.Observed != nil && row.Observed.Name == name && row.CanApprove {
				items = append(items, api.ApproveItem{ID: row.ID, EvidenceToken: row.EvidenceToken, Environment: model.EnvDev})
				offered = true
			}
		}
		if !offered {
			troth.t.Fatalf("%s is not offered for approval: %+v", name, view.Rows)
		}
	}
	if _, err := troth.core.Approve(ctx, profile, items); err != nil {
		troth.t.Fatalf("approve: %v", err)
	}
}

// database returns the one database shown with this name.
func (troth *tool) database(profile model.ProfileID, name string) api.DatabaseView {
	troth.t.Helper()
	var found []api.DatabaseView
	for _, connection := range troth.core.Connections(testContext(troth.t)) {
		if connection.Profile.ID != profile {
			continue
		}
		for _, database := range connection.Databases {
			if database.Name == name {
				found = append(found, database)
			}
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

func keysOf(rows map[string]api.ApprovalRow) []string {
	var keys []string
	for key := range rows {
		keys = append(keys, key)
	}
	return keys
}
