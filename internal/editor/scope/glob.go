package scope

import (
	"path"
	"strings"
)

// matches reports whether the glob matches a normalized file path. Matching is
// case-sensitive on every platform: a rule that works on Windows and fails on
// Linux would be worse than one that is strict everywhere.
//
// Within a segment, * matches any run of characters, ? one character, and
// [a-z] a class (^ negates). A segment that is exactly ** matches one or more
// whole segments at the end of a glob, and zero or more elsewhere.
func matches(glob, file string) bool {
	return matchSegments(strings.Split(glob, "/"), strings.Split(file, "/"))
}

func matchSegments(pat, name []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			for len(pat) > 1 && pat[1] == "**" {
				pat = pat[1:]
			}
			if len(pat) == 1 {
				return len(name) > 0
			}
			for i := 0; i <= len(name); i++ {
				if matchSegments(pat[1:], name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		// Rule paths hold no backslash, so path.Match's escape never applies,
		// and it never lets * cross a slash.
		if ok, err := path.Match(pat[0], name[0]); err != nil || !ok {
			return false
		}
		pat, name = pat[1:], name[1:]
	}
	return len(name) == 0
}
