package scope

import (
	"fmt"
	"sort"
	"strings"
)

// WholeRoot is the folder choice that stands for the root itself.
const WholeRoot = "."

// Local holds the settings that live outside the checkout.
type Local struct {
	FolderDefault string            // alias for the whole folder; may be empty
	FileOverrides map[string]string // root-relative file path -> alias
	// FolderChoices bind everything below a folder, by its root-relative path.
	// WholeRoot stands in for the folder default, and so loses to the rules.
	FolderChoices map[string]string
}

// Binding says what an alias means on this machine.
type Binding struct {
	Profile  string   // profile id
	Database string   // opaque database id
	Also     []string // opaque ids of further databases for qualified names
}

func (b Binding) usable() bool {
	return b.Profile != "" && b.Database != ""
}

// Source is where a candidate came from.
type Source int

const (
	SourceLocalOverride Source = iota // a local override for this file
	SourceLocalFolder                 // a local choice for a folder above it
	SourceSharedExact                 // a shared rule naming this file
	SourceSharedGlob                  // a shared rule with wildcards
	SourceLocalRoot                   // a local choice for the whole root
	SourceFolderDefault               // the local folder default
)

func (s Source) String() string {
	switch s {
	case SourceLocalOverride:
		return "local file override"
	case SourceLocalFolder:
		return "local folder choice"
	case SourceSharedExact:
		return "shared file rule"
	case SourceSharedGlob:
		return "shared glob rule"
	case SourceLocalRoot:
		return "local choice for the whole folder"
	case SourceFolderDefault:
		return "local folder default"
	}
	return "unknown source"
}

// Candidate is one thing that matched the file.
type Candidate struct {
	Source  Source
	Alias   string
	Pattern string // the rule's path, for shared rules; the folder, for a local folder choice
	Line    int    // the rule's line, for shared rules
	Won     bool
	Reason  string // why it won, or "overridden by ..." when it lost
}

// Status is the kind of answer.
type Status int

const (
	StatusBound        Status = iota // a target and its binding were found
	StatusUnbound                    // nothing matched
	StatusUnboundAlias               // the winning alias has no binding
	StatusOutsideRoot                // the file is not inside the root
)

func (s Status) String() string {
	switch s {
	case StatusBound:
		return "bound"
	case StatusUnbound:
		return "unbound"
	case StatusUnboundAlias:
		return "unbound alias"
	case StatusOutsideRoot:
		return "outside the root"
	}
	return "unknown status"
}

// Result is the winner and the whole explanation.
type Result struct {
	Status     Status
	File       string      // the normalized path, when inside the root
	Alias      string      // the winning alias, when there is one
	Binding    Binding     // set only when Status is StatusBound
	NeedsAlias string      // set only when Status is StatusUnboundAlias
	Candidates []Candidate // everything that matched, winner first
	Reason     string      // one sentence for the user
}

// Resolve decides which alias applies to file. Precedence, highest first: a
// local override for the file, the local choice for the nearest folder above
// it, an exact shared rule, the last matching shared glob, the local choice
// for the whole root, the local folder default. Only the first of those that
// matches is used; if its alias has no binding, nothing lower is tried.
func Resolve(file string, rules []Rule, local Local, bindings map[string]Binding) Result {
	name, ok := Normalize(file)
	if !ok {
		return Result{
			Status: StatusOutsideRoot,
			Reason: "the file is outside the workspace root, so it inherits no binding",
		}
	}
	res := Result{File: name}

	override, reason := localOverride(name, local.FileOverrides)
	if reason != "" {
		res.Status, res.Reason = StatusUnbound, reason
		return res
	}
	var cands []Candidate
	if override != "" {
		cands = append(cands, Candidate{Source: SourceLocalOverride, Alias: override})
	}
	for folder := parent(name); folder != ""; folder = parent(folder) {
		if alias := local.FolderChoices[folder]; alias != "" {
			cands = append(cands, Candidate{Source: SourceLocalFolder, Alias: alias, Pattern: folder})
		}
	}
	// Within one source a later rule beats an earlier one, so walk backwards to
	// list candidates in precedence order.
	for _, wantGlob := range []bool{false, true} {
		for i := len(rules) - 1; i >= 0; i-- {
			r := rules[i]
			if r.IsGlob() != wantGlob || !ruleMatches(r, name) {
				continue
			}
			src := SourceSharedExact
			if wantGlob {
				src = SourceSharedGlob
			}
			cands = append(cands, Candidate{Source: src, Alias: r.Target, Pattern: r.Path, Line: r.Line})
		}
	}
	if alias := local.FolderChoices[WholeRoot]; alias != "" {
		cands = append(cands, Candidate{Source: SourceLocalRoot, Alias: alias})
	}
	if local.FolderDefault != "" {
		cands = append(cands, Candidate{Source: SourceFolderDefault, Alias: local.FolderDefault})
	}

	if len(cands) == 0 {
		res.Status = StatusUnbound
		res.Reason = "no local override, shared rule or folder default matches this file"
		return res
	}
	winner := describe(cands[0])
	for i := range cands {
		if i == 0 {
			cands[i].Won = true
			cands[i].Reason = "highest precedence: " + winner
			continue
		}
		cands[i].Reason = "overridden by " + winner
	}
	res.Candidates = cands
	res.Alias = cands[0].Alias

	b, bound := bindings[res.Alias]
	if !bound || !b.usable() {
		res.Status = StatusUnboundAlias
		res.NeedsAlias = res.Alias
		res.Reason = fmt.Sprintf("alias %q (%s) has no binding on this machine; lower-precedence matches are not used instead", res.Alias, winner)
		return res
	}
	res.Status = StatusBound
	res.Binding = b
	res.Reason = fmt.Sprintf("alias %q from %s", res.Alias, winner)
	return res
}

// parent is the folder that holds a normalized path, or "" at the root.
func parent(name string) string {
	return name[:max(strings.LastIndexByte(name, '/'), 0)]
}

func ruleMatches(r Rule, name string) bool {
	if r.IsGlob() {
		return matches(r.Path, name)
	}
	return r.Path == name
}

// localOverride finds the override for one file. Keys are normalized, so two
// spellings of one file may both be present; if they disagree there is no
// honest answer and the caller is told so.
func localOverride(name string, overrides map[string]string) (alias, reason string) {
	keys := make([]string, 0, len(overrides))
	for k := range overrides {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if n, ok := Normalize(k); !ok || n != name || overrides[k] == "" {
			continue
		}
		if alias != "" && alias != overrides[k] {
			return "", "two local overrides name this file with different aliases"
		}
		alias = overrides[k]
	}
	return alias, ""
}

func describe(c Candidate) string {
	switch c.Source {
	case SourceSharedExact, SourceSharedGlob:
		return fmt.Sprintf("%s at line %d", c.Source, c.Line)
	case SourceLocalFolder:
		return fmt.Sprintf("%s %s", c.Source, c.Pattern)
	}
	return c.Source.String()
}
