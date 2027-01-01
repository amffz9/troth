// Package mcp lets an AI assistant read database structure that Troth already
// holds, over the Model Context Protocol, and nothing else. It is off by
// default; only databases the user approved one by one are visible; it runs no
// SQL, gives no row data, and never makes Troth connect or read. An assistant
// can suggest an SQL text, which waits in the window until the user opens it;
// only the user can run it.
//
// An assistant starts `troth mcp`, the proxy, which speaks MCP (JSON-RPC 2.0,
// one message per line) over its standard input and output and relays tool
// calls to the running desktop program over a user-only pipe or socket: the
// editor link's transport (internal/platform, ListenEditor and DialEditor)
// under its own name, "<instance>-mcp". The proxy answers initialize, ping and
// tools/list itself, so an assistant can start before Troth; until Troth runs
// every tool call answers "Troth is not running." and the proxy keeps trying
// to connect, quietly.
//
// The desktop side is the Hub: the switch, the approved databases (kept in
// mcp-permissions.json beside the editor grants), the open sessions with a
// count of their calls, the suggestions that wait for the user, and the
// answers, built from the core's held views.
// Every answer is checked again after it is built: if the switch, an
// approval, the database's identity or what is held changed meanwhile, the
// call is refused instead.
//
// Files, in reading order:
//
//	structure.go    what the hub needs of the core
//	permissions.go  mcp-permissions.json
//	hub.go          api.MCP: switch, approvals, sessions, checks around a call
//	tools.go        the tool list and their input schemas
//	answer.go       the answers, from held views, with size caps
//	several.go      one object or several in one call
//	names.go        names written as SQL writes them, and close names
//	paths.go        foreign-key paths between two tables
//	uses.go         what uses an object: foreign keys and definitions
//	mentions.go     where the text of a definition names an object
//	suggest.go      SQL texts suggested to the user, and the list of those that wait
//	jsonrpc.go      JSON-RPC lines, with a size cap
//	link.go         the hello and messages between proxy and program
//	proxy.go        `troth mcp`
//	demo.go         a made-up assistant for the demo server
package mcp
