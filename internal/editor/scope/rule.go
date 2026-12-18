package scope

import (
	"fmt"
	"strings"
)

// Rule is one [[rule]] table of the shared file.
type Rule struct {
	Path   string   // glob or exact root-relative path, forward slashes
	Target string   // logical alias
	Also   []string // further aliases whose databases may be named in queries
	Line   int      // 1-based line of the [[rule]] header
}

// IsGlob reports whether the path has wildcard characters. A rule without them
// names exactly one file.
func (r Rule) IsGlob() bool {
	return strings.ContainsAny(r.Path, "*?[")
}

// Error is a problem in the rule file, tied to the line that caused it. The
// reason never quotes more of the file than the value of the offending key.
type Error struct {
	Line   int
	Reason string
}

func (e *Error) Error() string {
	return fmt.Sprintf("scope.toml line %d: %s", e.Line, e.Reason)
}

// validAlias reports whether s is made of ASCII letters, digits, '-', '_' and
// '.' only, and is not empty.
func validAlias(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '-', c == '_', c == '.':
		default:
			return false
		}
	}
	return true
}
