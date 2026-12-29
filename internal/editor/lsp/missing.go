package lsp

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"troth/internal/api"
	"troth/internal/editor/scope"
)

// checkFor is how long a disk may take to answer before the check gives up; a
// network drive that is gone can take minutes.
const checkFor = 3 * time.Second

const (
	whyNotStarted = "No editor has it open, and looking would start its WSL distribution."
	whyRootAway   = "The folder is not there now."
	whySlow       = "The disk did not answer in time."
)

// isFolder says whether a path is a folder; the error is fs.ErrNotExist when
// nothing is there.
func isFolder(name string) (bool, error) {
	info, err := os.Stat(name)
	return err == nil && info.IsDir(), err
}

// MissingEditorPaths looks which files and folders with a choice of their own
// are gone. It only looks: a choice stays until the user takes it away, as
// another branch or disk may bring the folder back.
func (s *Server) MissingEditorPaths(ctx context.Context, root string) (api.EditorMissing, error) {
	unchecked := func(why string) (api.EditorMissing, error) {
		return api.EditorMissing{Paths: []api.EditorPath{}, Unchecked: why}, nil
	}
	id, ok := scope.ParseRootIdentity(root)
	g := s.grantFor(root)
	if !ok || g == nil {
		return api.EditorMissing{}, errors.New("this folder is not approved any more")
	}
	if id.Kind == scope.RootWSL && len(s.openRoots()[root]) == 0 {
		return unchecked(whyNotStarted)
	}
	var chosen []api.EditorPath
	for p := range g.folders {
		chosen = append(chosen, api.EditorPath{Path: p, Folder: true})
	}
	for p := range g.overrides {
		chosen = append(chosen, api.EditorPath{Path: p})
	}
	slices.SortFunc(chosen, func(a, b api.EditorPath) int { return strings.Compare(a.Path, b.Path) })

	s.mu.Lock()
	look := s.look
	s.mu.Unlock()
	found := make(chan api.EditorMissing, 1) // room for an answer nobody waits for any more
	go func() { found <- missingOf(rootLabel(id), chosen, look) }()
	select {
	case missing := <-found:
		return missing, nil
	case <-time.After(checkFor):
		return unchecked(whySlow)
	case <-ctx.Done():
		return api.EditorMissing{}, ctx.Err()
	}
}

// missingOf looks for each path below a root that is there itself. A path
// that cannot be looked at is not called missing.
func missingOf(root string, chosen []api.EditorPath, look func(string) (bool, error)) api.EditorMissing {
	out := api.EditorMissing{Paths: []api.EditorPath{}}
	if there, err := look(root); err != nil || !there {
		out.Unchecked = whyRootAway
		return out
	}
	separator := "/"
	if strings.Contains(root, `\`) {
		separator = `\`
	}
	for _, p := range chosen {
		below := strings.ReplaceAll(path.Clean(p.Path), "/", separator)
		folder, err := look(strings.TrimSuffix(root, separator) + separator + below)
		if errors.Is(err, fs.ErrNotExist) || err == nil && folder != p.Folder {
			out.Paths = append(out.Paths, p)
		}
	}
	return out
}
