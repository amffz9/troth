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

const (
	grantsFile    = "editor-grants.json"
	grantsVersion = 1
	maxGrants     = 500
)

// grant is one approved root.
type grant struct {
	root      string
	id        scope.RootIdentity
	client    string
	approved  time.Time
	target    api.EditorTarget
	aliases   map[string]api.EditorTarget
	overrides map[string]api.EditorTarget
	rules     []scope.Rule // as reviewed
	print     string       // their fingerprint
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
	if doc.Version != grantsVersion {
		return fail(fmt.Sprintf("format version %d is not one this Troth knows", doc.Version))
	}
	if len(doc.Grants) > maxGrants {
		return fail("too many grants")
	}
	for i, spec := range doc.Grants {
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
		aliases: map[string]api.EditorTarget{}, overrides: map[string]api.EditorTarget{}}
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
	g.rules = rulesFromAPI(spec.Rules.Rules)
	g.print = scope.Fingerprint(g.rules)
	if g.print != spec.Rules.Fingerprint {
		return nil, "the reviewed rules do not match their fingerprint"
	}
	return g, ""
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
		Rules: api.EditorRules{Fingerprint: g.print, Rules: rulesToAPI(g.rules)}}
	for k, v := range g.aliases {
		s.Aliases[k] = cloneTarget(v)
	}
	for k, v := range g.overrides {
		s.Overrides[k] = cloneTarget(v)
	}
	return s
}

func (g *grant) clone() *grant {
	c := *g
	c.target = cloneTarget(g.target)
	c.aliases, c.overrides = map[string]api.EditorTarget{}, map[string]api.EditorTarget{}
	for k, v := range g.aliases {
		c.aliases[k] = cloneTarget(v)
	}
	for k, v := range g.overrides {
		c.overrides[k] = cloneTarget(v)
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
	doc := grantsDocument{Version: grantsVersion, Grants: []storedSpec{}}
	roots := make([]string, 0, len(grants))
	for root := range grants {
		roots = append(roots, root)
	}
	sort.Strings(roots)
	for _, root := range roots {
		doc.Grants = append(doc.Grants, grants[root].spec())
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(dir, grantsFile), data)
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
