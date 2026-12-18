package platform

import (
	"errors"
	"net"
	"strings"
)

// The local editor link (design §8.1): the desktop program listens on a named
// pipe (Windows) or a Unix socket in the private config folder (macOS, Linux)
// that only the current user can open. There is no TCP listener. An editor's
// proxy dials it and checks that the other end belongs to the same user before
// it sends anything.
//
// Files: editorlink.go (this), editorlink_windows.go (the pipe, its access
// list, and where a WSL caller came from), editorlink_unix.go and
// editorlink_peer_*.go (the socket and the peer's user id).

// ErrEditorLinkAbsent means nothing listens: the desktop program is not running.
var ErrEditorLinkAbsent = errors.New("troth is not running")

// ErrEditorLinkForeign means something listens under the link's name but does
// not belong to the current user, or its folder can be opened by others. The
// proxy never talks to it.
var ErrEditorLinkForeign = errors.New("the editor link is not owned by the current user")

// ListenEditor opens the editor link called name. dir is the private config
// folder; it is used on systems with Unix sockets and ignored on Windows.
// Every connection it accepts comes from a process of the current user.
func ListenEditor(name, dir string) (net.Listener, error) {
	if !instanceName.MatchString(name) {
		return nil, errors.New("invalid editor link name")
	}
	return listenEditor(name, dir)
}

// DialEditor connects to the editor link called name. It returns
// ErrEditorLinkAbsent when nothing listens and ErrEditorLinkForeign when the
// listener is not the current user's.
func DialEditor(name, dir string) (net.Conn, error) {
	if !instanceName.MatchString(name) {
		return nil, errors.New("invalid editor link name")
	}
	return dialEditor(name, dir)
}

// EditorOrigin says where the editor that started this process lives, as far
// as this process can tell. It matters only for the Windows program started
// from inside WSL: the editor's paths are then Linux paths of one
// distribution.
type EditorOrigin struct {
	WSL bool `json:"wsl"`
	// Distribution is empty when the process was started from WSL but the
	// distribution could not be determined, or two signs disagree. Paths from
	// such an editor are then given no names.
	Distribution string `json:"distribution,omitempty"`
}

// DetectEditorOrigin reads the signs that this process was started from WSL:
// the variable WSL_DISTRO_NAME (passed to Windows programs only when WSLENV
// names it) and a working folder under \\wsl.localhost\ or \\wsl$\. On other
// systems it reports a local editor.
func DetectEditorOrigin() EditorOrigin { return detectEditorOrigin() }

// UsesDrivePaths reports whether local paths on this system start with a drive
// letter. On such a system a bare Linux path can only come from WSL.
func UsesDrivePaths() bool { return drivePaths }

// wslOrigin combines the two signs. Either alone names the distribution; if
// both are present they must agree, or the origin is WSL with no name.
func wslOrigin(env, cwd string) EditorOrigin {
	fromCwd, cwdIsWSL := wslDistributionOfPath(cwd)
	env = strings.TrimSpace(env)
	switch {
	case env == "" && !cwdIsWSL:
		return EditorOrigin{}
	case env != "" && cwdIsWSL && !strings.EqualFold(env, fromCwd):
		return EditorOrigin{WSL: true}
	case env != "":
		if !validDistribution(env) {
			return EditorOrigin{WSL: true}
		}
		return EditorOrigin{WSL: true, Distribution: env}
	}
	if !validDistribution(fromCwd) {
		return EditorOrigin{WSL: true}
	}
	return EditorOrigin{WSL: true, Distribution: fromCwd}
}

// wslDistributionOfPath reads \\wsl.localhost\Name\... or \\wsl$\Name\...
func wslDistributionOfPath(p string) (string, bool) {
	s := strings.ReplaceAll(p, `\`, "/")
	if !strings.HasPrefix(s, "//") {
		return "", false
	}
	parts := strings.SplitN(s[2:], "/", 3)
	host := strings.ToLower(parts[0])
	if host != "wsl$" && host != "wsl.localhost" {
		return "", false
	}
	if len(parts) < 2 {
		return "", true
	}
	return parts[1], true
}

// validDistribution accepts the names WSL itself accepts: letters, digits,
// '.', '_' and '-'.
func validDistribution(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

type editorAddr string

func (a editorAddr) Network() string { return "editor-link" }
func (a editorAddr) String() string  { return string(a) }

var errNoDeadlines = errors.New("the editor link has no deadlines; close the connection instead")
