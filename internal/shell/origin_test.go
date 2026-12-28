package shell

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Only the program's own page may call the core. Each row is one request the
// web view could pass on; the rest of the program must never see a refused one.
func TestOnlyTheOwnPageReachesTheCore(t *testing.T) {
	const runtimePath = "/wails/runtime"
	cases := []struct {
		why, goos, method, host, path, origin string
		allowed                               bool
	}{
		{"the own page", "windows", "POST", "wails.localhost", runtimePath, "http://wails.localhost", true},
		{"a foreign page", "windows", "POST", "wails.localhost", runtimePath, "http://127.0.0.1:8080", false},
		{"a local file or a sandboxed frame", "windows", "POST", "wails.localhost", runtimePath, "null", false},
		{"a POST without an origin", "windows", "POST", "wails.localhost", runtimePath, "", false},
		{"a host that only begins like ours", "windows", "POST", "wails.localhost.example.com", runtimePath, "http://wails.localhost.example.com", false},
		{"another port of our host", "windows", "POST", "wails.localhost", runtimePath, "http://wails.localhost:99", false},
		{"a foreign read of parked event data", "windows", "GET", "wails.localhost", "/wails/events/1", "https://example.com", false},
		{"a call in the address, as a picture's source would send it", "windows", "GET", "wails.localhost", runtimePath + "?object=0&method=0&args=%7B%7D", "", false},
		{"a GET to where the core is called", "windows", "GET", "wails.localhost", runtimePath, "", false},
		{"a HEAD to where the core is called", "windows", "HEAD", "wails.localhost", runtimePath, "", false},
		{"the own page with the call in the address", "windows", "POST", "wails.localhost", runtimePath + "?object=0", "http://wails.localhost", false},
		{"a call in the address on macOS", "darwin", "GET", "wails", runtimePath + "?object=0&method=0", "", false},
		{"a call in the address on Linux", "linux", "GET", "", runtimePath + "?object=0&method=0", "", false},
		{"a POST with the call in the address on Linux", "linux", "POST", "", runtimePath + "?object=0&method=0", "", true},
		{"the page's own script file", "windows", "GET", "wails.localhost", "/wails/runtime.js", "", true},
		{"the window's files need no origin", "windows", "GET", "wails.localhost", "/", "", true},
		{"the own page on macOS", "darwin", "POST", "wails", runtimePath, "wails://wails", true},
		{"a foreign page on macOS", "darwin", "POST", "wails", runtimePath, "https://example.com", false},
		{"a foreign page on Linux", "linux", "POST", "", runtimePath, "null", false},
	}
	for _, c := range cases {
		reached := false
		handler := ownPagesOnly(c.goos, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
		request := httptest.NewRequest(c.method, c.path, nil)
		request.Host = c.host
		if c.origin != "" {
			request.Header.Set("Origin", c.origin)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if reached != c.allowed {
			t.Errorf("%s: reached the program = %v, want %v", c.why, reached, c.allowed)
		}
		if !c.allowed && recorder.Code != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", c.why, recorder.Code)
		}
	}
}
