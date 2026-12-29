package lsp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"time"

	"troth/internal/api"
	"troth/internal/editor/scope"
	m "troth/internal/model"
)

// Grants live in a file of their own beside state.json, never in a checkout:
// editor-grants.json, replaced atomically, with a format version. A file this
// Troth cannot read stops the editor link for the session and is left as it
// is; an unknown version, also a newer one, is refused.
//
// Version 2 adds folders and choices. A file is written as version 1 for as
// long as it has neither, so an older Troth can still read it. The version 1
// file that is replaced by the first version 2 is kept beside it.

const (
	grantsFile     = "editor-grants.json"
	grantsFileOne  = "editor-grants.v1.json"
	grantsVersion  = 2
	maxGrants      = 500
	maxGrantPaths  = 2000 // files and folders with a target of their own, per root
	maxGrantChoice = 200
)

// grant is one approved root.
type grant struct {
	root      string
	id        scope.RootIdentity
	client    string
	approved  time.Time
	target    api.EditorTarget
	aliases   map[string]api.EditorTarget
	overrides map[string]api.EditorTarget // by file
	folders   map[string]api.EditorTarget // by folder, or scope.WholeRoot
	choices   []api.EditorTarget          // approved, and not in use above
	rules     []scope.Rule                // as reviewed
	print     string                      // their fingerprint
	revision  uint64
}

type grantsDocument struct {
	Version int          `json:"version"`
	Grants  []storedSpec `json:"grants"`
}

type storedSpec struct {
	Root      string                      `json:"root"`
	Client    string                      `json:"client"`
	Approved  time.Time                   `json:"approved"`
	Target    api.EditorTarget            `json:"target"`
	Aliases   map[string]api.EditorTarget `json:"aliases"`
	Overrides map[string]api.EditorTarget `json:"overrides"`
	Folders   map[string]api.EditorTarget `json:"folders,omitempty"`
	Choices   []api.EditorTarget          `json:"choices,omitempty"`
	Rules     api.EditorRules             `json:"rules"`
}

// GrantsError says that the grants file cannot be used. It never quotes the
// file's content.
type GrantsError struct {
	File   string
	Detail string
}

func (e *GrantsError) Error() string {
	return fmt.Sprintf("the editor grants file %s could not be used: %s", e.File, e.Detail)
}

func loadGrants(dir string) (map[string]*grant, error) {
	grants := map[string]*grant{}
	if dir == "" {
		return grants, nil // kept in memory only, as in tests
	}
	path := filepath.Join(dir, grantsFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return grants, nil
	}
	fail := func(detail string) (map[string]*grant, error) {
		return nil, &GrantsError{File: path, Detail: detail}
	}
	if err != nil {
		return fail("the file could not be read")
	}
	var doc grantsDocument
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&doc); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			return fail("invalid JSON at byte " + strconv.FormatInt(syntax.Offset, 10))
		}
		return fail(fmt.Sprintf("the document is not valid (%T)", err))
	}
	if _, err := decoder.Token(); err != io.EOF {
		return fail("unexpected data after the document")
	}
	if doc.Version < 1 || doc.Version > grantsVersion {
		return fail(fmt.Sprintf("format version %d is not one this Troth knows", doc.Version))
	}
	if len(doc.Grants) > maxGrants {
		return fail("too many grants")
	}
	for i, spec := range doc.Grants {
		if doc.Version == 1 && spec.needsTwo() {
			return fail(fmt.Sprintf("grant %d: it has parts that version 1 does not know", i+1))
		}
		g, problem := grantOf(spec)
		if problem != "" {
			return fail(fmt.Sprintf("grant %d: %s", i+1, problem))
		}
		if grants[g.root] != nil {
			return fail(fmt.Sprintf("grant %d: the root is granted twice", i+1))
		}
		grants[g.root] = g
	}
	return grants, nil
}

// grantOf checks a stored grant as strictly as one made in this session.
func grantOf(spec storedSpec) (*grant, string) {
	id, ok := scope.ParseRootIdentity(spec.Root)
	if !ok {
		return nil, "the root is not in canonical form"
	}
	if problem := checkTarget(spec.Target); problem != "" {
		return nil, problem
	}
	g := &grant{root: spec.Root, id: id, client: spec.Client, approved: spec.Approved, target: cloneTarget(spec.Target),
		aliases: map[string]api.EditorTarget{}, overrides: map[string]api.EditorTarget{}, folders: map[string]api.EditorTarget{}}
	for alias, t := range spec.Aliases {
		if !validAlias(alias) {
			return nil, "an alias name is not valid"
		}
		if problem := checkTarget(t); problem != "" {
			return nil, problem
		}
		g.aliases[alias] = cloneTarget(t)
	}
	for file, t := range spec.Overrides {
		if n, ok := scope.Normalize(file); !ok || n != file {
			return nil, "an override path is not root-relative"
		}
		if problem := checkTarget(t); problem != "" {
			return nil, problem
		}
		g.overrides[file] = cloneTarget(t)
	}
	for folder, t := range spec.Folders {
		if n, ok := folderPath(folder); !ok || n != folder {
			return nil, "a folder's path is not root-relative"
		}
		if problem := checkTarget(t); problem != "" {
			return nil, problem
		}
		g.folders[folder] = cloneTarget(t)
	}
	for _, t := range spec.Choices {
		if problem := checkTarget(t); problem != "" {
			return nil, problem
		}
		g.choices = append(g.choices, cloneTarget(t))
	}
	g.rules = rulesFromAPI(spec.Rules.Rules)
	g.print = scope.Fingerprint(g.rules)
	if g.print != spec.Rules.Fingerprint {
		return nil, "the reviewed rules do not match their fingerprint"
	}
	return g, ""
}

// needsTwo reports whether a grant can be written only as version 2.
func (s storedSpec) needsTwo() bool { return len(s.Folders) > 0 || len(s.Choices) > 0 }

// folderPath is scope.Normalize for a folder, where the root is one too.
func folderPath(folder string) (string, bool) {
	if folder == scope.WholeRoot {
		return folder, true
	}
	return scope.Normalize(folder)
}

func checkTarget(t api.EditorTarget) string {
	if t.Profile == "" || t.Database == "" {
		return "a target has no connection or database"
	}
	for _, id := range t.Also {
		if id == "" || id == t.Database {
			return "a further database of a target is not valid"
		}
	}
	return ""
}

func cloneTarget(t api.EditorTarget) api.EditorTarget {
	t.Also = slices.Clone(t.Also)
	if t.Also == nil {
		t.Also = []m.DatabaseID{}
	}
	return t
}

// validAlias matches the alias names scope.toml accepts.
func validAlias(s string) bool {
	if s == "" || len(s) > 100 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
		default:
			return false
		}
	}
	return true
}

func rulesFromAPI(rules []api.EditorRule) []scope.Rule {
	out := make([]scope.Rule, 0, len(rules))
	for _, r := range rules {
		out = append(out, scope.Rule{Path: r.Path, Target: r.Target, Also: slices.Clone(r.Also), Line: r.Line})
	}
	return out
}

func rulesToAPI(rules []scope.Rule) []api.EditorRule {
	out := make([]api.EditorRule, 0, len(rules))
	for _, r := range rules {
		also := slices.Clone(r.Also)
		if also == nil {
			also = []string{}
		}
		out = append(out, api.EditorRule{Path: r.Path, Target: r.Target, Also: also, Line: r.Line})
	}
	return out
}

func (g *grant) spec() storedSpec {
	s := storedSpec{Root: g.root, Client: g.client, Approved: g.approved, Target: cloneTarget(g.target),
		Aliases: map[string]api.EditorTarget{}, Overrides: map[string]api.EditorTarget{},
		Folders: map[string]api.EditorTarget{}, Choices: []api.EditorTarget{},
		Rules: api.EditorRules{Fingerprint: g.print, Rules: rulesToAPI(g.rules)}}
	for k, v := range g.aliases {
		s.Aliases[k] = cloneTarget(v)
	}
	for k, v := range g.overrides {
		s.Overrides[k] = cloneTarget(v)
	}
	for k, v := range g.folders {
		s.Folders[k] = cloneTarget(v)
	}
	for _, t := range g.choices {
		s.Choices = append(s.Choices, cloneTarget(t))
	}
	return s
}

func (g *grant) clone() *grant {
	c := *g
	c.target = cloneTarget(g.target)
	c.aliases, c.overrides, c.folders = map[string]api.EditorTarget{}, map[string]api.EditorTarget{}, map[string]api.EditorTarget{}
	c.choices = nil
	for k, v := range g.aliases {
		c.aliases[k] = cloneTarget(v)
	}
	for k, v := range g.overrides {
		c.overrides[k] = cloneTarget(v)
	}
	for k, v := range g.folders {
		c.folders[k] = cloneTarget(v)
	}
	for _, t := range g.choices {
		c.choices = append(c.choices, cloneTarget(t))
	}
	c.rules = slices.Clone(g.rules)
	return &c
}

// saveGrants replaces the file: a temporary file in the same folder is
// written and flushed, then renamed over the old one.
func saveGrants(dir string, grants map[string]*grant) error {
	if dir == "" {
		return nil
	}
	doc := grantsDocument{Version: 1, Grants: []storedSpec{}}
	roots := make([]string, 0, len(grants))
	for root := range grants {
		roots = append(roots, root)
	}
	sort.Strings(roots)
	for _, root := range roots {
		spec := grants[root].spec()
		if spec.needsTwo() {
			doc.Version = 2
		}
		doc.Grants = append(doc.Grants, spec)
	}
	path := filepath.Join(dir, grantsFile)
	if doc.Version == 2 {
		if err := keepVersionOne(dir, path); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, data)
}

// keepVersionOne copies a version 1 file aside before a version 2 replaces it.
func keepVersionOne(dir, path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var doc struct {
		Version int `json:"version"`
	}
	if json.Unmarshal(data, &doc) != nil || doc.Version != 1 {
		return nil
	}
	return writeAtomic(filepath.Join(dir, grantsFileOne), data)
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	temporary, committed := file.Name(), false
	defer func() {
		if !committed {
			file.Close()
			os.Remove(temporary)
		}
	}()
	_ = file.Chmod(0o600) // on Windows the private folder's access list protects it
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		return err
	}
	committed = true
	if folder, err := os.Open(dir); err == nil {
		_ = folder.Sync()
		folder.Close()
	}
	return nil
}
