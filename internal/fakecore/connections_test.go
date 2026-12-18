package fakecore

import (
	"context"
	"strings"
	"testing"

	"troth/internal/api"
	m "troth/internal/model"
)

// A file-based connection is saved with its whole path and nothing of a
// server, needs no password, and says why it cannot open in the demo.
func TestDemoFileConnection(t *testing.T) {
	ctx := context.Background()
	fake := newFake()
	profile := m.Profile{Label: "shop.db", Colour: "teal", Glyph: "S", Engine: m.EngineSQLite, Host: "127.0.0.1", Port: 1433, User: "sa"}
	for _, file := range []string{"", "shop.db"} {
		profile.File = file
		if _, err := fake.SaveConnection(ctx, api.ProfileInput{Profile: profile}); err == nil || !strings.Contains(err.Error(), "file") {
			t.Errorf("file %q: %v", file, err)
		}
	}
	profile.File = `C:\data\shop.db`
	view, err := fake.SaveConnection(ctx, api.ProfileInput{Profile: profile})
	if err != nil {
		t.Fatal(err)
	}
	if view.NeedsPassword || view.Profile.Host != "" || view.Profile.Port != 0 || view.Profile.User != "" || !view.Engine.FileBased {
		t.Errorf("saved %+v", view)
	}
	view, err = fake.Connect(ctx, view.Profile.ID, "")
	if err != nil || !strings.Contains(view.Message, "no files") {
		t.Errorf("connect: %v %+v", err, view)
	}
	if engines := fake.Engines(ctx); len(engines) != len(m.Engines()) {
		t.Errorf("engines: %+v", engines)
	}
}

// An idle time is kept as chosen, within a day.
func TestDemoIdleMinutes(t *testing.T) {
	ctx := context.Background()
	fake := newFake()
	profile := m.Profile{Label: "x", Colour: "teal", Glyph: "X", Host: "127.0.0.1", Port: 1433, User: "sa", IdleMinutes: m.MaxIdleMinutes + 1}
	if _, err := fake.SaveConnection(ctx, api.ProfileInput{Profile: profile}); err == nil {
		t.Error("an idle time over a day was kept")
	}
	profile.IdleMinutes = 15
	if view, err := fake.SaveConnection(ctx, api.ProfileInput{Profile: profile}); err != nil || view.Profile.IdleMinutes != 15 {
		t.Errorf("%v %+v", err, view.Profile)
	}
}
