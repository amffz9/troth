package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"troth/internal/api"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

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
	e.approve(view.Profile.ID, m.EnvDev)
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
