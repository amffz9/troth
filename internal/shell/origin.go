package shell

import (
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
)

// The window's page calls the core with requests to /wails/ that Wails hands
// to the program. Wails 3.1.0 accepts such a request from any page the web
// view shows (checkRuntimeRequest in its transport_http_notserver.go returns
// true for all of them), and it offers no way to stop the web view from going
// to another page. So the program guards itself in two ways:
//
//   - ownPagesOnly refuses every /wails/ request another page makes. This is
//     the boundary: a foreign page can be shown but cannot reach the core.
//   - pageWatch notices that another page was loaded, so the window can return
//     to its own at once.
//
// Frames are covered by the content security policy: the page may not contain
// any, and may not be put in one.

// windowsHost is the host under which Wails serves the page on Windows.
const windowsHost = "wails.localhost"

// callPath is where the page calls the core. The page always sends a POST
// there. Wails itself would also take a GET with the call in the address,
// which a foreign page can send without an Origin, as the source of a picture
// for example; so anything but a POST is refused before Wails sees it.
const callPath = "/wails/runtime"

// ownPagesOnly refuses requests to the program that other pages make. goos is
// the platform, a parameter so every platform's rule can be tested on any.
func ownPagesOnly(goos string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/wails/") && !fromOwnPage(goos, r) {
			http.Error(w, "This page may not call the program.", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// fromOwnPage reports whether the program's own page made the request. A web
// view sets the Origin header itself; no page can change or remove it.
func fromOwnPage(goos string, r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if r.URL.Path == callPath && r.Method != http.MethodPost {
		return false
	}
	if goos == "windows" {
		// Wails also serves hosts that only begin with wails.localhost, so the
		// host is compared whole. A script file or other read from the page
		// itself has no Origin; only a POST can call the core, and that has one.
		// The call is in the body of that POST, never in the address: only
		// WebKitGTK is known to move it there.
		if r.Host != windowsHost || (r.URL.Path == callPath && r.URL.RawQuery != "") {
			return false
		}
		if origin == "" {
			return r.Method == http.MethodGet || r.Method == http.MethodHead
		}
		return origin == "http://"+windowsHost
	}
	// macOS and Linux serve the page under the wails: scheme, which no web page
	// can have. WebKit names the origin of every cross-origin request; whether
	// it also names the page's own was not checked on those systems, so a
	// request without an Origin is accepted there.
	return origin == "" || strings.HasPrefix(origin, "wails://")
}

// pageWatch tells the program's own page from any other the web view loads.
// Loading the program's page always asks the program for it, because the page
// is served with no-store; loading another page does not.
type pageWatch struct {
	asked atomic.Bool
}

// watch notes every request for the program's own page.
func (p *pageWatch) watch(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			p.asked.Store(true)
		}
		next.ServeHTTP(w, r)
	})
}

// foreignPageLoaded reports, after a page finished loading, whether it was
// some other page than the program's own.
func (p *pageWatch) foreignPageLoaded() bool { return !p.asked.Swap(false) }

// guard wraps everything the web view may request, on this platform.
func (p *pageWatch) guard(next http.Handler) http.Handler {
	return ownPagesOnly(runtime.GOOS, p.watch(next))
}
