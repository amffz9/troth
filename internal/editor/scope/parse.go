package scope

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// draft is a rule being read. Lines are kept so that later checks can name the
// key that is wrong.
type draft struct {
	rule  Rule
	seen  map[string]int // key -> line
	isSet map[string]bool
}

// Parse reads the rule file. It accepts only comments, blank lines, [[rule]]
// headers, and the keys path, target and also, and refuses everything else
// rather than guess what was meant. A UTF-8 byte order mark and CRLF line
// endings are accepted.
func Parse(data []byte) ([]Rule, error) {
	text := strings.TrimPrefix(string(data), "\uFEFF")
	if !utf8.ValidString(text) {
		return nil, &Error{Line: 1, Reason: "the file is not valid UTF-8"}
	}
	var rules []Rule
	var cur *draft
	finish := func() error {
		if cur == nil {
			return nil
		}
		r, err := cur.finish()
		if err != nil {
			return err
		}
		rules = append(rules, r)
		return nil
	}
	for i, raw := range strings.Split(text, "\n") {
		n := i + 1
		line := strings.TrimSpace(raw)
		switch {
		case line == "" || line[0] == '#':
		case line[0] == '[':
			if !isRuleHeader(line) {
				return nil, &Error{n, "only [[rule]] tables are allowed"}
			}
			if err := finish(); err != nil {
				return nil, err
			}
			cur = &draft{rule: Rule{Line: n}, seen: map[string]int{}, isSet: map[string]bool{}}
		default:
			if cur == nil {
				return nil, &Error{n, "a key must come after a [[rule]] header"}
			}
			if err := cur.set(n, line); err != nil {
				return nil, err
			}
		}
	}
	if err := finish(); err != nil {
		return nil, err
	}
	return rules, checkDuplicates(rules)
}

func isRuleHeader(line string) bool {
	rest, ok := strings.CutPrefix(line, "[[rule]]")
	if !ok {
		return false
	}
	rest = strings.TrimSpace(rest)
	return rest == "" || rest[0] == '#'
}

// set reads one "key = value" line.
func (d *draft) set(n int, line string) error {
	key, value, ok := strings.Cut(line, "=")
	key = strings.TrimSpace(key)
	if !ok {
		return &Error{n, "expected key = value"}
	}
	switch key {
	case "path", "target", "also":
	default:
		if key == "" || !validAlias(key) {
			return &Error{n, "this line is not a key = value pair"}
		}
		return &Error{n, fmt.Sprintf("unknown key %q (expected path, target or also)", shorten(key))}
	}
	if d.isSet[key] {
		return &Error{n, fmt.Sprintf("key %s is repeated in this rule (first on line %d)", key, d.seen[key])}
	}
	d.isSet[key] = true
	d.seen[key] = n

	value = strings.TrimLeft(value, " \t")
	var rest, reason string
	switch {
	case key == "also":
		if !strings.HasPrefix(value, "[") {
			return &Error{n, "also must be a list of strings, like also = [\"alias\"]"}
		}
		d.rule.Also, rest, reason = readStrings(value)
	case strings.HasPrefix(value, "["):
		return &Error{n, key + " must be one string, not a list"}
	default:
		var s string
		s, rest, reason = readString(value)
		if key == "path" {
			d.rule.Path = s
		} else {
			d.rule.Target = s
		}
	}
	if reason != "" {
		return &Error{n, reason}
	}
	if rest = strings.TrimSpace(rest); rest != "" && rest[0] != '#' {
		return &Error{n, "unexpected text after the value"}
	}
	return nil
}

// finish checks a complete rule.
func (d *draft) finish() (Rule, error) {
	r := d.rule
	if !d.isSet["path"] {
		return r, &Error{r.Line, "the rule has no path"}
	}
	if !d.isSet["target"] {
		return r, &Error{r.Line, "the rule has no target"}
	}
	if reason := checkRulePath(r.Path); reason != "" {
		return r, &Error{d.seen["path"], reason}
	}
	if !validAlias(r.Target) {
		return r, &Error{d.seen["target"], aliasReason("target", r.Target)}
	}
	for _, a := range r.Also {
		if !validAlias(a) {
			return r, &Error{d.seen["also"], aliasReason("also", a)}
		}
	}
	return r, nil
}

func aliasReason(key, alias string) string {
	if alias == "" {
		return key + " is empty"
	}
	return fmt.Sprintf("%s %q is not an alias: use letters, digits, - _ and . only", key, shorten(alias))
}

// checkDuplicates rejects two rules that name the same single file: which one
// should win would otherwise depend on an accident of order.
func checkDuplicates(rules []Rule) error {
	first := map[string]int{}
	for _, r := range rules {
		if r.IsGlob() {
			continue
		}
		if line, ok := first[r.Path]; ok {
			return &Error{r.Line, fmt.Sprintf("path %q repeats the exact rule on line %d", shorten(r.Path), line)}
		}
		first[r.Path] = r.Line
	}
	return nil
}

// shorten keeps an echoed value from filling a message.
func shorten(s string) string {
	if len(s) <= 60 {
		return s
	}
	return strings.ToValidUTF8(s[:60], "") + "..."
}
