package scope

import (
	"path"
	"strings"
)

// checkRulePath says why a rule path cannot be used, or returns "". Rule paths
// are strict: they must already be in the form they will be compared in, so
// that two spellings of one file cannot slip past the duplicate check.
func checkRulePath(p string) string {
	switch {
	case p == "":
		return "path is empty"
	case hasControl(p):
		return "path has a control character"
	case strings.Contains(p, `\`):
		return "path must use forward slashes, not backslashes"
	case strings.HasPrefix(p, "/"):
		return "path must be relative to the workspace root, not absolute"
	case hasDrive(p):
		return "path must not start with a drive letter"
	case strings.Contains(p, ":"):
		return "path must not contain a colon"
	}
	for _, seg := range strings.Split(p, "/") {
		switch seg {
		case "..":
			return "path must not contain .. segments"
		case "", ".":
			return "path must not contain empty or . segments, or end with a slash"
		}
		if _, err := path.Match(seg, ""); err != nil {
			return "path has a malformed character class"
		}
	}
	return ""
}

// Normalize turns a file path into the root-relative, forward-slash form that
// rules are matched against. It reports false for a path that is empty, is
// absolute, or climbs out of the root; such a file inherits no binding.
func Normalize(file string) (string, bool) {
	s := strings.ReplaceAll(file, `\`, "/")
	if s == "" || hasControl(s) || strings.HasPrefix(s, "/") || hasDrive(s) {
		return "", false
	}
	var out []string
	for _, seg := range strings.Split(s, "/") {
		switch seg {
		case "", ".":
		case "..":
			if len(out) == 0 {
				return "", false
			}
			out = out[:len(out)-1]
		default:
			out = append(out, seg)
		}
	}
	if len(out) == 0 {
		return "", false
	}
	return strings.Join(out, "/"), true
}

func hasDrive(s string) bool {
	if len(s) < 2 || s[1] != ':' {
		return false
	}
	c := s[0] | 0x20
	return c >= 'a' && c <= 'z'
}
