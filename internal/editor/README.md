# Editor link: protocol notes

For plugin authors. Troth gives editors names from the database a folder is
bound to: completion, hover, go to definition, and a statement preview. It
never runs anything for an editor and never sends anything to a database
server because of an editor. Packages: `link` (pipe, hello, proxy), `lsp`
(language server, grants). The design is `design/editor-plugins.md`.

## Starting the proxy

The editor starts `troth-editor`, which the plugin carries, or `troth editor`
(add `--demo` to either for `troth --demo`) and speaks LSP 3.17 over its
standard input and output. Both are the same proxy (`link.RunEditor`);
`troth-editor` is 4 MB, has no window and no database drivers, and is built
for every system by `editors/helper/build.go` into
`<folder>/<system>-<processor>/`. The proxy writes nothing else to
standard output. It opens no window and creates no files.

`troth --demo` has the connection shop-dev, whose Billing and Archive both
have a `dbo.Orders` with other columns, and keeps its approvals apart from
the real ones, in `demo/editor-grants.json` of the settings folder. It also
shows a folder that waits for approval and one with changed rules.

Find the executable from, in order:

1. a user-level editor setting (for example `troth.path`), never a workspace
   or folder setting, and never a path found in the checkout; it may name a
   `troth-editor` or Troth itself;
2. the plugin's own `troth-editor` for the system (in WSL, after an installed
   Windows Troth: the Linux `troth-editor` cannot reach a Troth on Windows);
3. the default install locations: `%LOCALAPPDATA%\Programs\Troth\troth.exe`
   and `%ProgramFiles%\Troth\troth.exe` on Windows,
   `/Applications/Troth.app/Contents/MacOS/troth` on macOS, and `troth` on
   the user's `PATH` on Linux.

The plugin need not know where Troth is. Troth writes the path it runs from
into `program-path` of its settings folder each time it starts. The request
`troth/startProgram` (no parameters), which the proxy answers itself, starts
Troth from, in order: the proxy's own program if that is Troth, that recorded
path, the default install locations, `PATH`. It answers
`{"started": true}`, or `{"started": false, "reason": "<a sentence for the
user>"}`, with `"notInstalled": true` when there is no
Troth to start: offer to open the releases page. A proxy of Troth 0.5.1 or earlier answers an error; start the program the
proxy is, if it is Troth.

From WSL, start the Windows executable (`/mnt/c/.../troth.exe editor`) through
interop, and add `WSL_DISTRO_NAME` to `WSLENV` (`WSLENV=WSL_DISTRO_NAME/u`) so
the proxy learns the distribution. The proxy also reads it from its working
folder (`\\wsl.localhost\<name>\...`). If the two disagree or neither is known,
the editor gets no names for Linux paths (state `unmapped`).

The proxy may start before Troth. Until Troth runs it answers `initialize`
itself with the capabilities Troth has and `troth.state = "not-running"`, and
answers from the text alone: `textDocument/semanticTokens/full` (see
Colouring), completion with keywords, data types and functions (see Words
without a database), hover and definition with `null`, `textDocument/codeAction` with an empty list, `troth/status` and
`troth/explainTarget` with state `not-running` and the chosen dialect, and other `troth/` requests with error -32901. It tries
to reach Troth every second, quietly. When Troth comes it hands over the
editor's initialize, open documents, rule files and options, and sends
`troth/statusChanged` with `state: "running"`; nothing is registered later
and no editor has to restart the server. When Troth goes away the proxy
answers what was pending as above and sends `state: "not-running"`.

An editor can have Troth started (`troth/startProgram`). The proxy also does so
once by itself, when the editor opens and Troth is not there, if the user has a
connection that connects by itself: Troth then keeps the empty file
`start-with-editor` in its settings folder. It never does so after Troth has
been there, because the user has then quit it. Either way it sets
`TROTH_FOR_EDITOR`, by which Troth opens without a window if something connects
by itself, and leaves a Troth that runs already as it is. Nothing of this can
come from a project.

## Words without a database

A file that no database gives names to still gets completion: the keywords,
data types and built-in functions of the engine its text looks written for
(the guess of Colouring), by where the cursor stands, and never a name.
Troth answers so for a folder that is not approved, and the proxy does while
Troth is not running (`lsp.CompletionWithoutNames`). Functions are offered
where a value stands, from their first letter on. In a program only marked SQL
gets them, as it is with keywords when a database is bound.

## Colouring

`textDocument/semanticTokens/full` colours the SQL of a document: all of a
`.sql` file, and in a program the strings that are marked as SQL or read as a whole
statement. The token types are `keyword`, `string`, `number`, `comment`,
`operator`, `variable`, `function` and `type`, and with a database `class`
and `property`; there are no modifiers. A token never crosses a line end.

These colours come from the text alone. They need no approved folder, no
database and no running Troth: the proxy gives the same answer while Troth is
away. The engine is guessed from the text (backticks: MySQL; `::` or `$$`:
PostgreSQL; else SQL Server).

A file that a database is approved for gets its names coloured on top: a
table, view or synonym the database has is a `class`, with its schema and
database where they are written, and a column of a table the statement reads
is a `property`. A name the database does not have keeps no colour.

## Warnings

`textDocument/diagnostic` (LSP 3.17, pull) answers `{"kind": "full", "items":
[...]}` with the names of a document that its database does not have, each a
warning with source `Troth`: a table or view after FROM, JOIN, INTO or
UPDATE, and a column written behind the name or alias of a table whose
columns are known. A file without an approved database, and every file
while Troth is not running, has none.

Troth warns only where it is certain (`complete.Uses`): everything of the
database was read and is current, the login sees all of it, no `USE` stands
above, and the text does not create the name itself. A bare name that fits
no column is left alone, since it can be an alias, a variable or a function,
and so are a table variable, a temporary table and what `WITH` defines. A
string in which an expression may stand for a table or a clause, or whose text
other code may add to (`hostsql.Fragment.Partial`), gets no warnings.

When an approval, a database or a rule file changes, and when Troth comes
or goes, the proxy sends `workspace/semanticTokens/refresh` and
`workspace/diagnostic/refresh` to an editor whose capabilities say it asks
again (`workspace.semanticTokens.refreshSupport`,
`workspace.diagnostics.refreshSupport`). Other editors ask again on
`troth/statusChanged`.

## The link and the hello

The running program listens on a named pipe `\\.\pipe\troth-editor-<user SID>`
(Windows) or a socket `troth-editor.sock` in the private config folder (macOS,
Linux; folder mode 0700, socket 0600). Only the current user can open either;
the proxy checks the pipe's owner and DACL, or the socket's owner, mode and
peer uid, before it sends anything. There is no TCP.

After connecting, each side sends one line of JSON ending in `\n`; LSP framing
(`Content-Length`) follows.

```json
{"troth":"editor-link","versions":[1],"capabilities":["lsp"],"origin":{"wsl":true,"distribution":"Ubuntu"},"client":"troth-proxy 0.1.1"}
{"troth":"editor-link","version":1,"capabilities":["lsp"],"server":"troth 0.1.1"}
{"troth":"editor-link","error":"this Troth speaks link version 1; update the plugin or Troth"}
```

Troth picks the highest common version; an error answer closes the link. A
peer that sends no hello within 3 seconds is dropped. Plugins talk to the
proxy, not to the pipe.

## LSP

`initialize`: Troth answers with the first position encoding the client
offers among `utf-8`, `utf-16`, `utf-32` (default `utf-16`); incremental sync;
completion triggered by `.` (and space only if `spaceTrigger` is set) with
`resolveProvider`; hover; definition; workspace folders. The result carries
`"troth": {"state": "running" | "not-running", "message": "..."}`.

`initializationOptions` (also `troth/configure`, a request; its answer is `{}`):

```json
{"builders":[{"method":"where","argument":0,"kind":"condition"}],"spaceTrigger":false,"fullNames":false,
 "dialects":[{"uri":"file:///c:/work/shop/reports","dialect":"postgres"}]}
```

`kind` is `table`, `columns`, `condition` or `raw`. No method is assumed to
take SQL unless listed. `spaceTrigger` is read at initialize only.
`dialects` say how to read the SQL of a file, or of all files in a folder,
without a database: `sqlserver`, `postgres`, `mysql` or `sqlite`. The nearest
folder wins, and a database's own dialect wins over all. The proxy uses them too.

Languages: `sql` (and `tsql`, `mssql`, any `.sql` file) is SQL throughout;
the languages of `hostsql/language.go` (PHP, Java, Kotlin, C#, JavaScript, TypeScript, Python and Go,
by languageId or file extension) give names only inside SQL strings; PHP as
in the design's PHP table. Text is held in memory for the open document only,
never logged, and dropped on `didClose` or disconnect.

Every answer is checked before it is sent against the document version, the
grant revision and the catalog generation of every database used. A late
completion is an empty list with `isIncomplete: true`; a late `troth/status`,
`troth/explainTarget`, `troth/objectText` or `troth/openInTroth` is error
-32801 (ask again).

Limits per editor: 8 requests answered at a time (more are refused with
-32803 at once; MCP has the same), one request per id at a time (-32600),
512 open documents and 64 MiB of their text together (a document beyond
either, also by growing, is forgotten and gets no answers until it is opened
again), 32 MiB per message and header lines of 1 KiB. A request that fails
inside Troth is answered with -32603 and logged.

`troth/objectText` names the other end of a foreign key only when it is in
the same database; an end in another database, which the folder may not be
approved for, is "a table in another database".

`completionItem`: `detail` is `type · origin · freshness`, for example
`datetime2 · Billing.dbo.Orders`; freshness is omitted when current.
`data.origin`, `data.freshness` (`current|stale|partial|not-read`),
`data.type`. Edits in a program's strings are escaped for the string's form and
withheld when they would change anything but the intended part of one
literal.

## `troth/` methods

Server to client, notification:

- `troth/statusChanged` `{"reason":"grants"|"catalog"|"rules"|"link", "state"?: "running"|"not-running", "message"?: "..."}`. Ask `troth/status` again. The proxy looks for Troth every second and says when it comes and goes; nothing is restarted. The proxy of Troth 0.5.1 or older could also say `restart-needed`, which the plugins still answer by restarting it.

Client to server, notification:

- `troth/rules` `{"rootUri":"file:///...","text":"<contents of .troth/scope.toml>"|null}`. Send for each workspace folder after `initialized` and whenever the saved file changes; `null` when there is none. No names are given for a folder until this arrives (state `rules-unknown`). At most 256 KiB.

Client to server, requests (`textDocument` is `{"uri": "..."}`):

- `textDocument/codeAction` `{"textDocument","range","context":{"only"?:[]}}` →
  a list with nothing, or with one action of kind `refactor.rewrite`, "Write *
  out as column names", where the range holds or touches a `*` that stands
  for columns (`SELECT *`, `o.*`):
  `[{"title","kind","edit":{"documentChanges":[{"textDocument":{"uri","version"},"edits":[{"range","newText"}]}]}}]`.
  The edit replaces the `*`, or all of `alias.*`; its text is ready for the
  string literal it stands in. `version` is the document's when the edit was
  made: compare it with the document just before applying, and drop the edit
  if they differ. Nothing is offered for a `*` that multiplies or counts, over
  NATURAL or USING joins, where a column is not known, where the names may be
  old, or in a folder that is not approved. It never connects and asks for no
  approval.
- `troth/status` `{"textDocument"}` or `{"rootUri"}` (the folder as a whole,
  without the rules and choices for single files) →
  `{"state","reason","action","root","rootLabel","file","language","target":{"profile","database","connection","databaseName","readOnly","also":[]},"catalog":{"freshness","notes":[]},"request","dialect":{"name","from"}}`.
  `dialect` is set where no database gives names and the user chose one of the
  `dialects`: `{"name":"PostgreSQL","from":"the folder reports"}`. The proxy says it too.
- `troth/explainTarget` `{"textDocument"}` or `{"rootUri"}` → status fields plus
  `"candidates":[{"source","alias","pattern","line","won","reason","target"}]`
  and `"rules":{"fingerprint","reviewed","missing","problem","aliases":[],"paths":[]}`.
  In a folder that is not approved yet the candidates are the rules of the
  rule file that match, without targets, and `rules.reviewed` is false.
- `troth/requestBinding` `{"rootUri"}` → `{"state","reason","request","root"}`.
  Asks Troth to approve the folder. Creates a pending request that only the
  user can answer, in Troth's Settings under Editors (a strip at the top of
  the window says that one waits). An approved folder answers `bound`.
  It is what the user asks for by hand (Connect Folder): Troth's window comes
  forward at Settings, Editors, where the request is approved. A plugin starts
  Troth first if it is not running (`troth/startProgram`) and waits for
  `troth/statusChanged` with `state: "running"`. The request that completion
  in an unapproved folder files by itself brings nothing forward.
- `troth/requestBinding` `{"textDocument"}` or
  `{"paths":[{"uri":"file:///...","folder":bool}]}` → the same, for that one
  file, or for those files and folders of one root: the request names them,
  and approving it gives them a database of their own. In a folder that is
  not approved yet, approving also approves the folder with the same
  database. One request per root and paths; at most 16 in all; each expires
  after 15 minutes. Completion in a folder that is not approved asks for the
  folder by itself.
- `troth/choices` `{"paths":[{"uri","folder"}]}` →
  `{"state","reason","action","root","rootLabel","choices":[...],"paths":[...]}`.
  The databases the user has approved for the root, for a menu on files and
  folders. The files need not be open. A choice is
  `{"id","connection","database","also":[],"readOnly","default","aliases":[],"problem"}`
  and is a whole approved target: a further database is named in `also` and
  is never a choice of its own. A path is
  `{"path","folder","own","applies","from","without","withoutFrom"}`: the id
  of its own choice, what applies and where that comes from, and what would
  apply without its own choice. State `bound` means there is a list; any
  other has a reason and no choices, as for names. All paths must be in one
  root (at most 500).
- `troth/choose` `{"paths":[...],"choice":"<id>"|""}` → as `troth/choices`,
  after the change. Gives the paths one of the approved databases, or with
  `""` takes their own choice away; all or none. It needs no answer in Troth,
  since it gives no name that was not approved. Error -32803 with a sentence
  if it is refused. A Troth before 0.7.0 knows neither method (-32601).
- `troth/shareRule` `{"path":{"uri","folder"},"alias","text":"..."|null}` →
  `{"text"}`. `text` is `.troth/scope.toml` as it is saved, null when there is
  none; the answer is the same file with one more rule at its end. Nothing is
  written: the editor shows the difference and writes it when the user agrees
  and the file is still the one it sent. Error -32803 with a sentence if the
  file has a mistake, the path cannot stand in a rule, or it has one already.
- `troth/disconnectFolder` `{"rootUri"}` or `{"textDocument"}` →
  `{"state":"unbound","reason","root"}`. Ends the folder's approval at once,
  with its aliases and file overrides, and drops its waiting requests. Taking
  access away needs no approval, so the editor may do it; it can name only
  one of its own workspace folders (`state: "no-root"` otherwise).
- `troth/objectText` `{"uri":"troth://object/..."}` →
  `{"uri","languageId":"plaintext","text"}`. Error -32902 if the object is not
  in a database granted to one of this editor's folders.
- `troth/openInTroth` `{"uri"}` or `{"textDocument","position"}` →
  `{"delivered":bool}`. Brings Troth's window forward and opens the object
  in a tab that stays. `delivered` is false while no window listens. With
  `{"rootUri"}` it only brings the window forward, at Settings, Editors.
- `troth/previewStatement` `{"textDocument","range"?|"position"?,"show"?:bool}` →
  `{"text","uri","range","file","target","rule","complete","runnable":false,"reasons":[],"shown"}`.
  The exact selection, or the one statement at the position; never the whole
  file. Nothing is run.

## `troth:` URIs

Definition returns `troth://object/<profile>/<database>/<schema>/<name>`,
each segment percent-encoded. Fetch its text with `troth/objectText` and show
it read-only; do not try to open it as a file.

## What the editor does per state

| state | action | editor does |
|---|---|---|
| `bound` | `none` | nothing; show target and freshness |
| `not-running` | `start-troth` | offer to start Troth |
| `unsupported`, `no-root` | `none` | nothing |
| `unmapped` | `connect-workspace` | explain: the path or WSL distribution is unknown |
| `unbound`, `no-target` | `bind-folder` | offer `troth/requestBinding` for the folder or the file |
| `pending` | `wait` | say "approve this folder in Troth" |
| `rules-unknown` | `send-rules` | send `troth/rules` |
| `rules-invalid` | `fix-rules` | show `reason` at the rule file |
| `suspended` | `review-in-troth` | say the rule file changed and must be reviewed in Troth |
| `unbound-alias` | `bind-alias-in-troth` | say the rule's alias needs a target in Troth |
| `unavailable` | `open-troth` | show `reason` (not connected, another database under the name) |

## Experiment gates

The gates are about real editors; Go tests cover the server side only.

| Gate | Server-side evidence | Go tests |
|---|---|---|
| S1–S2 | initialize, didOpen/didChange (incremental), proxy hand-over | `lsp.TestSQLFileConversation`, `link.TestProxyBeforeDesktop`, `link.TestProxyAsksForRestart` |
| S3–S6 | dot completion in SQL and all four PHP forms; silence on prose | `lsp.TestPHPFormsEscaping`, `lsp.TestPHPExtractionTable`, `lsp.TestRegressionTwoOrdersDemo` |
| S7–S9 | escaped edits, filtering after typing, stale state, hover | `lsp.TestPHPFormsEscaping`, `lsp.TestCRLFAndEmojiOffsets`, `lsp.TestConcatenationBoundaries`, `lsp.TestHoverDefinitionAndObjectText`, `lsp.TestIdentityChangeClearsNames`. No diagnostics are produced. |
| S10–S11 | WSL routing, two distributions apart | `lsp.TestWSLDistributionsKeptApart`, `lsp.TestPlaceOf`, `platform.TestWSLOrigin` |
| S12 | VS Code's own integration test, against `troth --demo` with the shop-dev Billing/Archive data | `editors/vscode`: `npm run test:integration` |
| Real project | rule change, revoke, late answers, disconnect, recreation | `lsp.TestRuleFileChangeSuspends`, `lsp.TestRevokeWhileRequestPending`, `lsp.TestLateAnswerDroppedAfterChange`, `lsp.TestDisconnectDropsSession`, `core.TestEditorCatalog` |
| Approvals | a file's own request, disconnect from the editor, explain before approval, the window's calls | `lsp.TestRequestBindingForOneFile`, `lsp.TestDisconnectFolderFromEditor`, `lsp.TestExplainTargetForUnboundFolder`, `shell.TestEditorCallsWithoutTheLink`, `shell.TestEditorEventsReachTheWindow`, `frontend/tests/editors.test.mjs` |
| Limits and late answers | other databases in object text, rechecks before sending, requests, documents, headers, ids, panics, folder matching, pipe instances and clients | `lsp.TestObjectTextNamesNoOtherDatabase`, `lsp.TestAnswersCheckedAgainBeforeSending`, `lsp.TestRequestsInFlightAreBounded`, `lsp.TestOpenDocumentsAreBounded`, `lsp.TestHeaderReadIsBounded`, `lsp.TestDuplicateRequestIDRefused`, `lsp.TestHandlerPanicAnswered`, `lsp.TestWithinKeepsByteOffsets`, `platform.TestEditorPipeClientOfAnotherAccountRefused`, `platform.TestEditorPipeJoinsNoForeignPipe` |

Link security: `platform.TestEditorPipeOnlyForUser`,
`platform.TestEditorPipeForeignRefused` (Windows),
`platform.TestEditorSocketOnlyForUser` (macOS, Linux).
