package scope

import (
	"net/url"
	"path"
	"strings"
)

// RootKind says where a workspace root lives.
type RootKind string

const (
	RootLocal RootKind = "local"
	RootWSL   RootKind = "wsl"
)

// RootIdentity names a workspace root. A WSL root carries its distribution:
// two distributions can hold the same path and are different roots.
type RootIdentity struct {
	Kind         RootKind
	Distribution string // WSL only
	Path         string // forward slashes; local: "c:/dir" or "/dir"; WSL: POSIX
}

// String is the canonical form: "local:c:/dev/app" or "wsl://Ubuntu/home/me/app".
// A distribution name is escaped, so it cannot swallow the path.
func (r RootIdentity) String() string {
	if r.Kind == RootWSL {
		return "wsl://" + url.QueryEscape(r.Distribution) + r.Path
	}
	return "local:" + r.Path
}

// ParseRootIdentity reads the canonical form. It accepts nothing else, not even
// a spelling that would mean the same root, so equal roots have equal strings.
func ParseRootIdentity(s string) (RootIdentity, bool) {
	var id RootIdentity
	switch {
	case strings.HasPrefix(s, "local:"):
		id = RootIdentity{Kind: RootLocal, Path: s[len("local:"):]}
	case strings.HasPrefix(s, "wsl://"):
		rest := s[len("wsl://"):]
		slash := strings.IndexByte(rest, '/')
		if slash <= 0 {
			return RootIdentity{}, false
		}
		distro, err := url.QueryUnescape(rest[:slash])
		if err != nil || distro == "" {
			return RootIdentity{}, false
		}
		id = RootIdentity{Kind: RootWSL, Distribution: distro, Path: rest[slash:]}
	default:
		return RootIdentity{}, false
	}
	if !id.valid() || id.String() != s {
		return RootIdentity{}, false
	}
	return id, true
}

func (r RootIdentity) valid() bool {
	p := r.Path
	if hasControl(p) || strings.Contains(p, `\`) {
		return false
	}
	switch r.Kind {
	case RootWSL:
		if r.Distribution == "" {
			return false
		}
	case RootLocal:
		if r.Distribution != "" {
			return false
		}
		if len(p) >= 2 && p[1] == ':' {
			if p[0] < 'a' || p[0] > 'z' {
				return false
			}
			p = p[2:]
		}
	default:
		return false
	}
	return strings.HasPrefix(p, "/") && path.Clean(p) == p
}

// FromWindowsPath reads a root path as Windows tools report it. \\wsl$\distro\...
// and \\wsl.localhost\distro\... become a WSL root with a POSIX path. A drive
// path (C:\dir) or a POSIX absolute path becomes a local root, with the drive
// letter in lower case. Anything else, such as a relative path, another UNC
// share, or a path that climbs above its root, returns false: it is better to
// ask than to bind the wrong folder.
func FromWindowsPath(p string) (RootIdentity, bool) {
	s := strings.ReplaceAll(p, `\`, "/")
	if hasControl(s) {
		return RootIdentity{}, false
	}
	if strings.HasPrefix(s, "//") {
		parts := strings.SplitN(s[2:], "/", 3)
		host := strings.ToLower(parts[0])
		if (host != "wsl$" && host != "wsl.localhost") || len(parts) < 2 || parts[1] == "" {
			return RootIdentity{}, false
		}
		rest := ""
		if len(parts) == 3 {
			rest = parts[2]
		}
		posix, ok := cleanAbsolute("/" + rest)
		if !ok {
			return RootIdentity{}, false
		}
		return RootIdentity{Kind: RootWSL, Distribution: parts[1], Path: posix}, true
	}
	if hasDrive(s) {
		if len(s) < 3 || s[2] != '/' {
			return RootIdentity{}, false
		}
		posix, ok := cleanAbsolute(s[2:])
		if !ok {
			return RootIdentity{}, false
		}
		return RootIdentity{Kind: RootLocal, Path: strings.ToLower(s[:1]) + ":" + posix}, true
	}
	if strings.HasPrefix(p, "/") { // a lone backslash is drive-relative on Windows: ambiguous
		posix, ok := cleanAbsolute(s)
		return RootIdentity{Kind: RootLocal, Path: posix}, ok
	}
	return RootIdentity{}, false
}

// cleanAbsolute removes empty and . segments and resolves .. , refusing a path
// that would go above its own root.
func cleanAbsolute(p string) (string, bool) {
	var out []string
	for _, seg := range strings.Split(p, "/") {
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
	return "/" + strings.Join(out, "/"), true
}
