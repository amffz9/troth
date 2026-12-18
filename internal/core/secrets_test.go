package core

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"troth/internal/api"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

func TestWindowsAuthentication(t *testing.T) {
	e := newHarness(t)
	p := m.Profile{Label: "p", Colour: "c", Glyph: "g", Host: "127.0.0.1", Port: 1500, Engine: m.EnginePostgres, WindowsAuth: true}
	if _, err := normaliseProfile(p); err == nil {
		t.Fatal("Windows auth accepted for PostgreSQL")
	}
	p.Engine = m.EngineSQLServer
	if runtime.GOOS != "windows" {
		if _, err := normaliseProfile(p); err == nil {
			t.Fatal("Windows auth accepted outside Windows")
		}
		return
	}
	server := fake.NewServer(e.clock, "s", "current", "")
	server.AddDB("Billing", "g", "c")
	e.adapter.Route(p.Host, p.Port, server)
	p.WindowsAuth, p.User = false, "sa"
	old, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: p, Password: "previous", SavePassword: true})
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.WindowsAuth = old.Profile.ID, true
	view, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: p, Password: "ignored", SavePassword: true})
	if err != nil {
		t.Fatal(err)
	}
	if view.Profile.User != "" || view.NeedsPassword {
		t.Fatal("SQL credentials still active")
	}
	if _, found, _ := e.creds.Get(p.ID); found {
		t.Fatal("retained SQL password")
	}
	if got := e.connect(p.ID); got.Transport != api.Connected {
		t.Fatal(got.Message)
	}
}

func TestPasswordNotStoredInConfig(t *testing.T) {
	e := newHarness(t)
	server := fake.NewServer(e.clock, "s", "sa", "Planted-Secret-77")
	server.AddDB("Billing", "g", "c")
	e.adapter.Route("127.0.0.1", 1500, server)
	view, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: m.Profile{Label: "p", Colour: "c", Glyph: "g", Host: "127.0.0.1", Port: 1500, User: "sa"},
		Password: "Planted-Secret-77", SavePassword: false})
	if err != nil {
		t.Fatal(err)
	}
	if connection := e.connect(view.Profile.ID); connection.Transport != api.Connected {
		t.Fatalf("session password used: %+v", connection)
	}
	if _, found, _ := e.creds.Get(view.Profile.ID); found {
		t.Fatal("not saved means not in the credential store")
	}
	assertNoSecretInDir(t, e.configDir, "Planted-Secret-77")
	// Wrong password: login refused, with no invented cause.
	secondServer := fake.NewServer(e.clock, "s2", "sa", "right")
	e.adapter.Route("127.0.0.1", 1501, secondServer)
	reopened, _ := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: m.Profile{Label: "q", Colour: "d", Glyph: "g", Host: "127.0.0.1", Port: 1501, User: "sa"}, Password: "wrong", SavePassword: true})
	connection := e.connect(reopened.Profile.ID)
	if connection.Transport != api.LoginRefused || !connection.NeedsPassword || !strings.HasPrefix(connection.Message, "login refused") {
		t.Fatalf("F7: %+v", connection)
	}
}

func assertNoSecretInDir(t *testing.T, dir, secret string) {
	t.Helper()
	filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if info == nil || info.IsDir() {
			return nil
		}
		encoded, _ := os.ReadFile(path)
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("%s contains the password", path)
		}
		return nil
	})
}

// slowCredentials answers only when told to, like a store that waits for the
// user to unlock it.
type slowCredentials struct {
	*memoryCredentials
	asked  chan struct{}
	answer chan struct{}
}

func (c slowCredentials) Set(profileID m.ProfileID, password string) error {
	c.asked <- struct{}{}
	<-c.answer
	return c.memoryCredentials.Set(profileID, password)
}

func TestSlowCredentialStoreHoldsNothingElseUp(t *testing.T) {
	f := newFixture(t, writable)
	f.loadNames(f.profileID, f.billingID)
	store := slowCredentials{f.creds, make(chan struct{}), make(chan struct{})}
	f.core.creds = store
	profile := f.connectionView(f.profileID).Profile
	saving := inBackground(func() error {
		_, err := f.core.SaveConnection(f.ctx, api.ProfileInput{Profile: profile, Password: "pw", SavePassword: true})
		return err
	})
	<-store.asked

	// All of these would wait for ever if the store held the core up.
	done := inBackground(func() bool {
		f.core.Connections(f.ctx)
		f.core.Search(f.ctx, "Orders", 10)
		f.openObject(f.profileID, f.billingKey("Orders"))
		return true
	})
	receive(t, done)

	close(store.answer)
	if err := receive(t, saving); err != nil {
		t.Fatal(err)
	}
}

// A profile edited while a password is on its way: the password stays away from
// the new host.
func TestPasswordIsNotSentToAnAccountEditedMeanwhile(t *testing.T) {
	f := newFixture(t, writable)
	f.core.mu.Lock()
	profile := f.core.profiles[f.profileID]
	before := accountOf(profile.settings)
	profile.settings.User = "someone-else"
	f.core.mu.Unlock()

	if _, _, err := f.core.storedPassword(f.profileID, before); err != errAccountChanged {
		t.Errorf("the stored password was given out: %v", err)
	}
	if _, _, err := f.core.openSession(f.ctx, profile, before, "pw"); err != errAccountChanged {
		t.Errorf("a connection was opened with it: %v", err)
	}
}

func TestSavedPasswordIndicatorAndRemoval(t *testing.T) {
	e := newHarness(t)
	p := m.Profile{Label: "dev", Colour: "d", Glyph: "g", Host: "127.0.0.1", Port: 1501, User: "sa"}
	view, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: p, Password: "example", SavePassword: true})
	if err != nil || !view.StoredPassword {
		t.Fatalf("save: %v, stored %v", err, view.StoredPassword)
	}
	p = view.Profile
	p.Label = "renamed"
	view, err = e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: p})
	if err != nil || !view.StoredPassword {
		t.Fatalf("rename: %v, stored %v", err, view.StoredPassword)
	}
	view, err = e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: p, RemoveStoredPassword: true})
	if err != nil || view.StoredPassword || !view.NeedsPassword {
		t.Fatalf("removal: %v, stored %v, needs password %v", err, view.StoredPassword, view.NeedsPassword)
	}
	if _, found, err := e.creds.Get(p.ID); found || err != nil {
		t.Fatalf("credential still present or inaccessible: %v", err)
	}
}
