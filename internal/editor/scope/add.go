package scope

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// newFileComment starts a rule file that Troth's editors make.
const newFileComment = "# Which database the files of this project use, by an alias.\n" +
	"# Everyone gives the alias a database of their own in Troth.\n"

// AddRule returns the rule file with one more rule at its end: files at path,
// or all files below it when it is a folder, use the alias. Everything that
// was in the file stays as it was. The rule wins over the globs before it;
// it does not win over a rule for a single file.
func AddRule(file, path string, isFolder bool, alias string) (string, error) {
	rules, err := Parse([]byte(file))
	if err != nil {
		return "", fmt.Errorf("the rule file has a mistake, put that right first: %w", err)
	}
	if !validAlias(alias) {
		return "", errors.New("an alias is made of letters, digits, - _ and . only")
	}
	if (Rule{Path: path}).IsGlob() {
		return "", errors.New("a rule cannot name this path: *, ? and [ have a meaning of their own there")
	}
	want := Rule{Path: path, Target: alias}
	if isFolder {
		want.Path = strings.TrimPrefix(path+"/**", WholeRoot+"/")
	}
	for _, r := range rules {
		if r.Path == want.Path && (!r.IsGlob() || r.Target == alias) {
			return "", fmt.Errorf("line %d of the rule file already has a rule for this path", r.Line)
		}
	}

	added := fmt.Sprintf("[[rule]]\npath = %s\ntarget = \"%s\"\n", quote(want.Path), alias)
	if strings.TrimSpace(strings.TrimPrefix(file, "\uFEFF")) == "" {
		added = newFileComment + "\n" + added
	} else {
		added = strings.Repeat("\n", 2-trailingNewlines(file)) + added
	}
	if strings.Contains(file, "\r\n") {
		added = strings.ReplaceAll(added, "\n", "\r\n")
	}
	out := file + added

	// What was written must read back as exactly the old rules and the new one.
	after, err := Parse([]byte(out))
	if err != nil {
		return "", errors.New("a rule cannot name this path")
	}
	last := len(after) - 1
	if last != len(rules) || after[last].Path != want.Path || Fingerprint(after[:last]) != Fingerprint(rules) {
		return "", errors.New("a rule cannot name this path")
	}
	return out, nil
}

// quote writes a TOML string; quotes and backslashes are all that need it in
// a path without control characters.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// trailingNewlines counts the line ends that text ends with, up to two.
func trailingNewlines(text string) int {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	slices.Reverse(lines)
	n := 0
	for n < 2 && n < len(lines) && strings.TrimSpace(lines[n]) == "" {
		n++
	}
	return n
}
