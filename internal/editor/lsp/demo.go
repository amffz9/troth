package lsp

import (
	"context"
	"io/fs"
	"strings"

	"troth/internal/api"
	m "troth/internal/model"
)

// SeedDemo gives the demo's editor link something to show without an editor:
// a folder approved for shop-dev's Billing, with an alias, a file and a
// folder with a database of their own, and a rule file that changed since it was reviewed; a folder that waits for
// approval; and one file that asks for a database of its own. ids are the
// demo's connection and its Billing and Archive databases (fakecore
// EditorDemo). Nothing here can reach a real database: the demo core has none.
func (s *Server) SeedDemo(profile m.ProfileID, billing, archive m.DatabaseID) error {
	const site = "local:c:/work/billing-site"
	ctx := context.Background()
	billingTarget := api.EditorTarget{Profile: profile, Database: billing, Also: []m.DatabaseID{archive}}
	archiveTarget := api.EditorTarget{Profile: profile, Database: archive}
	reviewed := "[[rule]]\npath = \"src/**/*.php\"\ntarget = \"billing\"\n"
	changed := reviewed + "\n[[rule]]\npath = \"archive/**\"\ntarget = \"archive\"\n"
	if s.grantFor(site) == nil {
		s.sawRules(site, readRules(&reviewed))
		id, err := s.Ask(site, "Visual Studio Code")
		if err != nil {
			return err
		}
		if _, err := s.ApproveEditorRequest(ctx, id, billingTarget, nil); err != nil {
			return err
		}
		if _, err := s.SetEditorAlias(ctx, site, "billing", &billingTarget); err != nil {
			return err
		}
		if _, err := s.SetEditorPaths(ctx, site, []api.EditorPath{{Path: "reports/old-orders.sql"}, {Path: "tools/archive", Folder: true}}, &archiveTarget); err != nil {
			return err
		}
	}
	s.sawRules(site, readRules(&changed))
	s.mu.Lock()
	s.look = demoLook
	s.mu.Unlock()
	if _, err := s.Ask("local:c:/work/shop", "PhpStorm"); err != nil {
		return err
	}
	_, err := s.Ask("local:c:/work/reports", "Visual Studio Code", api.EditorPath{Path: "monthly/totals.sql"})
	return err
}

// demoLook makes up the demo's approved folder, in which tools/archive is
// gone. Folders that a real editor asked for are looked at as they are.
func demoLook(name string) (bool, error) {
	below, isDemo := strings.CutPrefix(name, `C:\work\billing-site`)
	switch {
	case !isDemo:
		return isFolder(name)
	case below == `\tools\archive`:
		return false, fs.ErrNotExist
	}
	return !strings.HasSuffix(below, ".sql"), nil
}
