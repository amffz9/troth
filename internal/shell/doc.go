// Package shell connects api.Core to the window. Troth is two processes: the
// program, which owns the core and shows an icon, and the window, which it
// starts and which holds only the page. The page calls Invoke with a method
// name and JSON arguments; the window passes that on to the program over its
// own standard input and output. Events reach the page through a long-poll on
// Events. Nothing here decides anything: views are passed through as the core
// returns them, and the window shows them as given (design §7).
//
// On Windows the window's files are served through WebView2 inside the
// window's process, so no network port is opened (row X1).
//
// Reading order:
//
//   - background.go: the program: its icon, and when it ends.
//   - desktop.go: the program's side of the window: starting its process,
//     answering it, and cleaning up however it ended.
//   - link.go: how the two processes ask each other.
//   - window.go: the window's process and the service it binds.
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
