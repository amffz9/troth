package lsp

import (
	"net/url"
	"strings"

	"troth/internal/editor/scope"
)

// Origin says where an editor's paths come from, as the proxy found out
// (link hello). WSL with no distribution means the distribution could not be
// determined: such an editor's Linux paths get no names (X19).
type Origin struct {
	WSL          bool   `json:"wsl"`
	Distribution string `json:"distribution,omitempty"`
}

// Reasons a file or folder cannot be placed. They are shown to the user.
const (
	whyNotFile       = "Only files on disk can be bound to a database."
	whyNetwork       = "Only local folders and WSL folders can be bound; this is a network path."
	whyNoDistro      = "Troth cannot tell which WSL distribution this folder is in, so it gives no names. Start the proxy with WSL_DISTRO_NAME passed through WSLENV."
	whyUnreadablePth = "Troth cannot read this path, so it gives no names."
)

// placeOf reads a file URI as a place: a local path or a path inside one WSL
// distribution. drivePaths is set when Troth runs on Windows, where a Linux
// path can only come from WSL.
func placeOf(uri string, origin Origin, drivePaths bool) (scope.RootIdentity, string) {
	if len(uri) > 14 && strings.EqualFold(uri[:14], "file://wsl%24/") {
		uri = "file://wsl$/" + uri[14:] // Go does not accept an escape in a host name
	}
	u, err := url.Parse(uri)
	if err != nil || !strings.EqualFold(u.Scheme, "file") || u.Opaque != "" {
		return scope.RootIdentity{}, whyNotFile
	}
	p := u.Path
	if p == "" || strings.ContainsAny(p, "\x00") {
		return scope.RootIdentity{}, whyUnreadablePth
	}
	host := strings.ToLower(u.Host)
	if host != "" && host != "localhost" {
		if !drivePaths {
			return scope.RootIdentity{}, whyNetwork
		}
		id, ok := scope.FromWindowsPath("//" + u.Host + p)
		if !ok {
			return scope.RootIdentity{}, whyNetwork
		}
		return id, ""
	}
	if len(p) >= 3 && p[0] == '/' && p[2] == ':' && isLetter(p[1]) {
		if !drivePaths {
			return scope.RootIdentity{}, whyUnreadablePth
		}
		rest := p[1:]
		if len(rest) == 2 {
			rest += "/"
		}
		id, ok := scope.FromWindowsPath(rest)
		if !ok {
			return scope.RootIdentity{}, whyUnreadablePth
		}
		return id, ""
	}
	if !strings.HasPrefix(p, "/") || strings.Contains(p, `\`) {
		return scope.RootIdentity{}, whyUnreadablePth
	}
	id, ok := scope.FromWindowsPath(p) // a POSIX path, cleaned
	if !ok {
		return scope.RootIdentity{}, whyUnreadablePth
	}
	if !drivePaths {
		return id, ""
	}
	if origin.Distribution == "" {
		return scope.RootIdentity{}, whyNoDistro
	}
	id = scope.RootIdentity{Kind: scope.RootWSL, Distribution: origin.Distribution, Path: id.Path}
	if _, ok := scope.ParseRootIdentity(id.String()); !ok {
		return scope.RootIdentity{}, whyNoDistro
	}
	return id, ""
}

func isLetter(c byte) bool { return (c|0x20) >= 'a' && (c|0x20) <= 'z' }

// within returns the path of doc relative to root, if doc is inside it.
// Drive paths compare without regard to case, as Windows does.
func within(root, doc scope.RootIdentity) (string, bool) {
	if root.Kind != doc.Kind || !strings.EqualFold(root.Distribution, doc.Distribution) {
		return "", false
	}
	// The prefix is compared in place, never lowered first: lowering can
	// change a text's length (the Kelvin sign), and then the rest would be
	// cut at the wrong byte.
	prefix := strings.TrimSuffix(root.Path, "/") + "/"
	dp := doc.Path
	if len(dp) <= len(prefix) {
		return "", false
	}
	head := dp[:len(prefix)]
	if head != prefix && !(hasDrivePath(prefix) && strings.EqualFold(head, prefix)) {
		return "", false
	}
	return dp[len(prefix):], true
}

func hasDrivePath(p string) bool { return len(p) >= 2 && p[1] == ':' }

// rootLabel writes a root as a person reads it on the system it lives on.
func rootLabel(id scope.RootIdentity) string {
	switch {
	case id.Kind == scope.RootWSL:
		return `\\wsl.localhost\` + id.Distribution + strings.ReplaceAll(id.Path, "/", `\`)
	case hasDrivePath(id.Path):
		return strings.ToUpper(id.Path[:1]) + strings.ReplaceAll(id.Path[1:], "/", `\`)
	}
	return id.Path
}

// rootLabelOf reads a canonical root and labels it; an unreadable one is
// shown as it is.
func rootLabelOf(root string) string {
	if id, ok := scope.ParseRootIdentity(root); ok {
		return rootLabel(id)
	}
	return root
}
