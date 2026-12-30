// Package shell connects api.Core to the window. The window calls Invoke with
// a method name and JSON arguments, in process; events reach it through a
// long-poll on Events. Nothing here decides anything: views are passed through
// as the core returns them, and the window shows them as given (design §7).
//
// On Windows the window's files are served through WebView2 inside the
// process, so no network port is opened (row X1).
//
// Reading order:
//
//   - window.go: the desktop window and the service it binds.
//   - activation.go: a second copy's request to bring the window forward.
//   - origin.go: keeping pages other than the program's own away from the core.
//   - bridge.go: method dispatch, argument checking and the event queue.
//   - closing.go: asking before the window closes on an open transaction.
//   - bridge_background.go: whether Troth goes on without its window, and
//     whether it starts when the user signs in.
//   - services.go: the editor link and MCP beside the core, and their events;
//     bridge_mcp.go holds the window's calls for AI assistants.
//   - savedialog.go: the system's dialog for where an exported result goes;
//     without a desktop window there is none, and the window copies instead.
//   - assets.go: serving the embedded files with a strict content security
//     policy.
//   - devserver.go: development only (build tag devserver); the same calls
//     over HTTP on a loopback address, for browser tests.
//   - demoserver/: development only; serves the window with the fake core.
//   - bridge_test.go: dispatch, refusals, hostile values (X2), events and
//     asset headers; recorder_test.go is the core it checks calls with.
//   - origin_test.go and window_windows_test.go: which pages may call the
//     core, as a rule and in a real window.
package shell
