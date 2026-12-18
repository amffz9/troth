package scope

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
)

// Fingerprint is a stable SHA-256 (hex) over what the rules mean: each path,
// target and the set of also aliases, in file order. Comments, whitespace,
// quoting style and line numbers do not change it; changing or reordering a
// rule does, since the last matching glob wins.
func Fingerprint(rules []Rule) string {
	h := sha256.New()
	h.Write([]byte("troth scope rules v1\n"))
	for _, r := range rules {
		h.Write([]byte(ruleKey(r)))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ruleKey is an unambiguous text form of a rule's meaning. Every part is
// length-prefixed so no value can imitate a separator.
func ruleKey(r Rule) string {
	var b strings.Builder
	for _, s := range append([]string{r.Path, r.Target}, sortedAliases(r.Also)...) {
		b.WriteString(strconv.Itoa(len(s)))
		b.WriteByte(':')
		b.WriteString(s)
	}
	return b.String()
}

func sortedAliases(also []string) []string {
	out := slices.Clone(also)
	slices.Sort(out)
	return slices.Compact(out)
}

// Change lists what a rule edit touches.
type Change struct {
	Aliases []string // sorted, without repeats
	Paths   []string // sorted, without repeats
}

// Empty reports whether nothing is affected.
func (c Change) Empty() bool {
	return len(c.Aliases) == 0 && len(c.Paths) == 0
}

// Diff lists the aliases and paths affected by going from oldRules to newRules, so
// that only grants that depend on them need review. A rule that was added,
// removed or edited affects its old and new paths and aliases. If the rules that
// stayed the same were reordered, they all count as affected, because the last
// matching glob wins and a new order can move any file between them.
func Diff(oldRules, newRules []Rule) Change {
	oldCount, newCount := map[string]int{}, map[string]int{}
	for _, r := range oldRules {
		oldCount[ruleKey(r)]++
	}
	for _, r := range newRules {
		newCount[ruleKey(r)]++
	}
	aliases, paths := map[string]bool{}, map[string]bool{}
	touch := func(r Rule) {
		paths[r.Path] = true
		aliases[r.Target] = true
		for _, a := range r.Also {
			aliases[a] = true
		}
	}
	// keep takes the rules of rs that also exist in the other list, in order,
	// and reports the rest as changed.
	keep := func(rs []Rule, other map[string]int) []Rule {
		left := map[string]int{}
		for k, v := range other {
			left[k] = v
		}
		var common []Rule
		for _, r := range rs {
			if k := ruleKey(r); left[k] > 0 {
				left[k]--
				common = append(common, r)
			} else {
				touch(r)
			}
		}
		return common
	}
	keptOld := keep(oldRules, newCount)
	keptNew := keep(newRules, oldCount)
	if !slices.EqualFunc(keptOld, keptNew, func(a, b Rule) bool { return ruleKey(a) == ruleKey(b) }) {
		for _, r := range keptNew {
			touch(r)
		}
	}
	return Change{Aliases: sortedKeys(aliases), Paths: sortedKeys(paths)}
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
