// Package link joins an editor to the running desktop program. The program
// listens on a named pipe (Windows) or a Unix socket in the private config
// folder (macOS, Linux) that only the current user can open; there is no TCP.
// An editor starts `troth editor`, the proxy, which relays LSP between the
// editor's standard input and output and that pipe, after a one-line hello
// each way that settles the protocol version and capabilities and says where
// the editor lives (a WSL distribution, or local).
//
// Files, in reading order:
//
//	hello.go  the hello, both sides
//	serve.go  the desktop side: accept editors, run each through lsp.Server
//	proxy.go  `troth editor`: relay, answer while Troth is away, hand over
//	          the editor's state when it comes
//
// The pipe and socket themselves are in internal/platform (editorlink*.go).
// The protocol as plugin authors see it is in internal/editor/README.md.
package link
