package lsp

import (
	"testing"

	"troth/internal/fakecore"
	m "troth/internal/model"
)

// demo is the made-up core with the editor demo connection added: the real
// catalog code of fakecore, not the stub.
type demo struct {
	fake *fakecore.Fake
	demo fakecore.EditorDemo
}

func newDemo(t *testing.T) demo {
	t.Helper()
	f := fakecore.New()
	f.Delay = 0
	t.Cleanup(func() { f.Close() })
	return demo{fake: f, demo: fakecore.AddEditorDemo(f)}
}

func setIdentity(d demo, id m.DatabaseID, changed bool) {
	fakecore.SetEditorDemoIdentity(d.fake, d.demo.Profile, id, changed)
}
