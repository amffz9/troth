// Package lsp is the language server that runs inside the desktop program, one
// session per connected editor (design/editor-plugins.md, §10.4). It completes
// SQL in SQL files and in ordinary PHP strings from the catalog Troth already
// holds, and nothing it does sends anything to a database server.
//
// A workspace root gives no names until the user approves it in Troth; a
// grant binds the root to a target, aliases of .troth/scope.toml, file
// overrides and the fingerprint of the reviewed rule file. Grants are kept in
// editor-grants.json beside state.json and the Server offers them to the
// window as api.Editors.
//
// Every answer is worked out from a snapshot taken when the request arrived
// and is checked before it is sent: if the document, the editor's folders or
// rules, any grant, or the generation of any database it used changed
// meanwhile, an empty answer goes out instead. Document text stays in memory
// and is dropped on close or disconnect; it is never logged.
//
// Files, in reading order:
//
//	server.go      Server: grants, pending requests, sessions; api.Editors
//	session.go     one editor: messages, documents, snapshots
//	resolve.go     which target a document is bound to, or why none
//	extract.go     the SQL at the cursor and how far it can be trusted
//	completion.go  completion items with escaped, verified edits
//	codeaction.go  writing a * out as column names, as an editor's action
//	lookup.go      hover, definition, troth://object text, open in Troth
//	highlight.go   the colours of SQL, from the text alone
//	tokens.go      the colours as LSP semantic tokens
//	custom.go      troth/status, explainTarget, requestBinding, disconnectFolder,
//	               previewStatement
//	demo.go        what the demo's editor link shows without an editor
//	grants.go      editor-grants.json
//	uri.go         file URIs, WSL roots and labels
//	text.go        positions in UTF-8, UTF-16 or UTF-32, and edits
//	protocol.go    the LSP types used
//	jsonrpc.go     framing and messages
package lsp
